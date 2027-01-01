package present

/*
#cgo pkg-config: sdl3 libplacebo vulkan wayland-client libdrm libinput libseat libudev
#include "native.h"
#include <SDL3/SDL_keycode.h>
#include <stdlib.h>
*/
import "C"

import (
	"beamplay/internal/gpu"
	"errors"
	"image"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"
)

// NativeOptions requires an explicit output and calibrated HDR luminance.
// There is no implicit primary-monitor choice and no SDR fallback.
type NativeOptions struct {
	GPUPriority   string
	Output        string
	Width, Height int
	Fullscreen    bool
	// Queue is the number of frames in flight (1-6; 0 means 3).
	Queue                   int
	ReferenceNits, PeakNits float64
	// KMS opens the output directly (VK_KHR_display): no window and no
	// compositor, so it only works from a text VT. Always fullscreen at the
	// output's largest mode; RefreshHz picks its refresh (0 = the fastest).
	Pointer   bool
	KMS       bool
	RefreshHz float64
}

func (o NativeOptions) Validate() error {
	if _, err := gpu.ParsePriority(o.GPUPriority); err != nil {
		return err
	}
	if o.Queue < 0 || o.Queue > C.BP_MAX_REQUESTS {
		return errors.New("present: queue must be 1-6, or 0 for the default")
	}
	if strings.TrimSpace(o.Output) == "" || strings.ContainsRune(o.Output, 0) {
		return errors.New("present: exact beam output name required")
	}
	if !o.KMS && (o.Width < 1 || o.Height < 1 || o.Width > 16384 || o.Height > 16384) {
		return errors.New("present: invalid window pixel size")
	}
	if !(o.ReferenceNits > 0) || !(o.PeakNits > 0) || math.IsNaN(o.ReferenceNits) || math.IsNaN(o.PeakNits) || math.IsInf(o.ReferenceNits, 0) || math.IsInf(o.PeakNits, 0) {
		return errors.New("present: measured reference and peak luminance required")
	}
	return nil
}

// NativeDisplay must be owned by the main OS thread with LockOSThread. Its
// constructor creates a hidden window and surface, so it must NEVER run in
// automated tests. No init function invokes it. Input stays on the main thread;
// Begin/Submit belong to the separately locked render thread.
type NativeDisplay struct {
	handle         *C.bp_display
	sequence       *sequenceProbe
	sequenceReason string
	fullscreen     bool // opened fullscreen
	kms            bool // direct display: feedback carries a sampled kernel refresh sequence
	windowed       bool // left fullscreen (SetFullscreen); input thread only
	away           bool // the C windowed flag at the last poll (setAway)
	Clock          nativeClock
	// Reused by the input owner; quiet polls allocate no event buffers.
	windowChanges   [C.BP_WINDOW_EVENTS]C.bp_window_event
	windowLost      C.uint64_t
	inputBuffer     [C.BP_INPUT_RING]C.bp_key_event
	keyBuffer       [C.BP_INPUT_RING]KeyEvent
	forwardedBuffer [C.BP_INPUT_RING]C.bp_input_event
	// Only oversized input bursts grow these; later polls reuse their capacity.
	extraInput []C.bp_key_event
	extraKeys  []KeyEvent
}

type nativeClock interface {
	PresentClock
	Missed() uint64
	TimingReason() string
}

func OpenNative(o NativeOptions) (*NativeDisplay, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if o.Queue == 0 {
		o.Queue = 3
	}
	name := C.CString(o.Output)
	defer C.free(unsafe.Pointer(name))
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	priority, _ := gpu.ParsePriority(o.GPUPriority)
	var h *C.bp_display
	if o.KMS {
		h = C.bp_display_open_kms(name, C.double(o.RefreshHz), C.int(o.Queue), C.double(o.ReferenceNits), C.double(o.PeakNits), C.int(priority))
	} else {
		h = C.bp_display_open(name, C.int(o.Width), C.int(o.Height), cbool(o.Fullscreen), C.int(o.Queue), C.double(o.ReferenceNits), C.double(o.PeakNits), C.int(priority))
	}
	if h == nil {
		return nil, nativeError()
	}
	clock, err := NewVblankClock(1e9 / float64(C.bp_display_nominal_hz(h)))
	if err != nil {
		C.bp_display_close(h)
		return nil, err
	}
	var probe *sequenceProbe
	reason := "DRM matching disabled; using hardware presentation timestamps"
	// Matching is preferred; a missing/unreadable DRM fd leaves the timestamp
	// source available. This override exercises that fallback without system changes.
	if o.KMS {
		// The kernel sequence is sampled after present completion; it is
		// hardware timed but may be attributed late (see kmsFeedback).
		reason = "direct display: sampled kernel refresh sequence per present"
	} else if os.Getenv("BEAMPLAY_DRM_SEQUENCE_DIAGNOSTICS") != "0" {
		probe = startSequenceProbe(h)
		reason = C.GoString(C.bp_display_drm_reason(h))
	}
	if o.Pointer && o.KMS {
		// libseat normally probes several providers, including a built-in
		// daemon. Use the existing login service unless the caller chose one.
		if _, chosen := os.LookupEnv("LIBSEAT_BACKEND"); !chosen {
			if err := os.Setenv("LIBSEAT_BACKEND", "logind"); err != nil {
				C.bp_display_close(h)
				return nil, err
			}
			defer os.Unsetenv("LIBSEAT_BACKEND")
		}
		if C.bp_display_enable_pointer(h) == 0 {
			err := nativeError()
			C.bp_display_close(h)
			return nil, err
		}
	}
	return &NativeDisplay{handle: h, Clock: clock, sequence: probe, sequenceReason: reason, fullscreen: o.Fullscreen || o.KMS, kms: o.KMS}, nil
}
func nativeError() error { return errors.New("present: " + C.GoString(C.bp_display_error())) }

// Capacity is a transient wait for real feedback, never a substitute clock.
func Retry(err error) bool {
	return err != nil && strings.Contains(err.Error(), "presentation feedbacks remain in flight")
}
func (d *NativeDisplay) Close() {
	d.sequence.close()
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	if d.handle != nil {
		C.bp_display_close(d.handle)
		d.handle = nil
	}
}

// RestoreInput restores KMS terminal settings even if GPU retirement is unsafe.
// It keeps the VT hold until Close or process exit; input thread only.
func (d *NativeDisplay) RestoreInput() {
	if d.kms && d.handle != nil {
		C.bp_display_restore_input(d.handle)
	}
}

func (d *NativeDisplay) Show() error {
	if d.handle == nil {
		return errors.New("present: closed display")
	}
	if C.bp_display_show(d.handle) == 0 {
		return nativeError()
	}
	return nil
}
func (d *NativeDisplay) Hide() {
	if d.handle != nil {
		C.bp_display_hide(d.handle)
	}
}
func (d *NativeDisplay) NominalHz() float64 { return float64(C.bp_display_nominal_hz(d.handle)) }

// Called only by the SDL/input owner while it continues polling Esc/events.
func (d *NativeDisplay) StartupReady() bool {
	return d.handle != nil && C.bp_display_startup_ready(d.handle) != 0
}

// Raw SDL keycodes used by the plain player. Letters/digits use their ASCII
// codes. These identify keys without assigning a player action.
const (
	KeyF1     = C.SDLK_F1
	KeyEscape = C.SDLK_ESCAPE
	KeyUp     = C.SDLK_UP
	KeyDown   = C.SDLK_DOWN
	KeyLeft   = C.SDLK_LEFT
	KeyRight  = C.SDLK_RIGHT
	KeyKP0    = C.SDLK_KP_0
	KeyKP1    = C.SDLK_KP_1
	KeyKP2    = C.SDLK_KP_2
	KeyKP3    = C.SDLK_KP_3
	KeyKP4    = C.SDLK_KP_4
	KeyKP5    = C.SDLK_KP_5
	KeyKP6    = C.SDLK_KP_6
	KeyKP7    = C.SDLK_KP_7
	KeyKP8    = C.SDLK_KP_8
	KeyKP9    = C.SDLK_KP_9
)

// KeyEvent is a raw key-down. Keys returned by PollEvents borrow input-owner
// storage until the next poll. Forwarding clients also consume DrainInput.
type KeyEvent struct {
	Key    int32
	Mods   uint8
	Repeat bool
}

// Events is consumed by the SDL/input owner; feedback also feeds the clock.
type Events struct {
	Keys []KeyEvent
	// Escape survives input-ring overflow. The player decides what it means.
	Escape bool
	// WindowClose identifies SDL quit/window close separately from Esc.
	WindowClose                                               bool
	TimingReady, PropertiesChanged, FeedbackFailed, Presented bool
	Feedback                                                  Feedback
	Feedbacks                                                 [64]Feedback // Matches BP_FEEDBACK_RING in native.c.
	FeedbackCount                                             int
	MeasuredHz                                                float64
	TargetMSC, Missed                                         uint64
	AudioDevices                                              AudioDeviceEvents
	TimingReason                                              string
	PropertiesReason                                          string
	PhaseSource                                               string
	Discontinuities                                           uint64
	WindowChanges                                             [16]WindowChange
	WindowChangeCount                                         int
	WindowChangesDropped                                      uint64
}

// AudioDeviceEvents records raw SDL event kinds, without reopening policy.
type AudioDeviceEvents uint8

const (
	AudioPlaybackAdded AudioDeviceEvents = 1 << iota
	AudioPlaybackRemoved
	AudioPlaybackFormatChanged
	AudioRecordingAdded
	AudioRecordingRemoved
	AudioRecordingFormatChanged
)

// WindowChange is observed on the SDL owner, in CLOCK_MONOTONIC time.
// It is diagnostic only: focus does not pause playback or change the beam.
type WindowChange struct {
	Fullscreen  bool // false identifies focus; true identifies fullscreen
	On          bool
	TimestampNS int64
}

// Expected timing unavailability is a beam qualification result, not a
// window/backend failure. Drain every feedback and retain raw diagnostics.
func (d *NativeDisplay) observeFeedback(out *Events, f Feedback) {
	if d.away {
		// Out of fullscreen the window may be on another monitor at another
		// rate: the clock would latch WRONGOUTPUT for good. The beam
		// is off; the present ids still count (leaving waits on them).
		out.Feedback = f
		out.Presented = true
		out.retainFeedback(f)
		return
	}
	if err := d.Clock.Observe(f); err != nil {
		out.FeedbackFailed = true
		out.TimingReason = err.Error()
		if c, ok := d.Clock.(*VblankClock); ok && c.WrongOutput() {
			out.PropertiesChanged = true
			out.TimingReason = c.TimingReason()
			out.PropertiesReason = c.TimingReason()
		}
	}
	if c, ok := d.Clock.(*VblankClock); ok {
		f = c.Annotate(f)
	}
	out.Feedback = f
	out.Presented = true
	out.retainFeedback(f)
}

// retainFeedback preserves a full native ring. If feedback arrives while the
// ring is being drained, overflow is an explicit gap, never false steady timing.
func (out *Events) retainFeedback(f Feedback) {
	if out.FeedbackCount < len(out.Feedbacks) {
		out.Feedbacks[out.FeedbackCount] = f
		out.FeedbackCount++
		return
	}
	f.Discontinuity = true
	out.Feedbacks[len(out.Feedbacks)-1] = f
}

// setAway follows the window out of fullscreen and back (the C windowed
// flag, which clears only once a return settled on the beam output at its
// fullscreen pixels). Away, feedback bypasses the clock; back, the clock
// starts a fresh segment and must requalify (TimingReady false until then),
// so the beam returns only through the normal gate. Input thread only.
func (d *NativeDisplay) setAway(away bool) {
	if d.away && !away {
		if c, ok := d.Clock.(*VblankClock); ok {
			c.Requalify("back on the beam output; requalifying")
		}
	}
	d.away = away
}

func (d *NativeDisplay) feedbackStatus(out *Events, backendTimingReady bool) {
	out.MeasuredHz, out.TimingReady = d.Clock.RefreshHz()
	out.TimingReady = out.TimingReady && backendTimingReady && !out.PropertiesChanged && !out.FeedbackFailed
	out.TargetMSC, out.Missed = d.Clock.TargetMSC(), d.Clock.Missed()
	if d.away {
		// No beam phase while the clock is not fed: the renderer integrates
		// media time from the wall clock, as before timing qualifies.
		out.TargetMSC = 0
	}
	if c, ok := d.Clock.(*VblankClock); ok {
		out.PhaseSource, out.Discontinuities = c.PhaseSource(), c.Discontinuities()
	}
	if !out.TimingReady && out.TimingReason == "" {
		out.TimingReason = d.Clock.TimingReason()
	}
}

func (d *NativeDisplay) PollEvents() (Events, error) {
	var out Events
	if d.handle == nil {
		return out, errors.New("present: closed display")
	}
	keys := int(C.bp_display_poll(d.handle))
	changes := &d.windowChanges
	out.WindowChangeCount = int(C.bp_display_window_events(d.handle, &changes[0], C.int(len(changes)), &d.windowLost))
	out.WindowChangesDropped = uint64(d.windowLost)
	for i := 0; i < out.WindowChangeCount; i++ {
		out.WindowChanges[i] = WindowChange{Fullscreen: changes[i].kind == C.BP_WINDOW_FULLSCREEN, On: changes[i].on != 0, TimestampNS: int64(changes[i].ns)}
	}
	out.Escape = keys&1 != 0
	out.WindowClose = keys&(1<<26) != 0
	out.AudioDevices = AudioDeviceEvents((keys >> 9) & 63)
	if keys&32 != 0 {
		buf, raw := d.inputBuffer[:], d.keyBuffer[:]
		if keys&64 != 0 {
			n := int(C.bp_display_keys(d.handle, nil, 0))
			if cap(d.extraInput) < n {
				capacity := max(n, 2*cap(d.extraInput))
				d.extraInput = make([]C.bp_key_event, capacity)
				d.extraKeys = make([]KeyEvent, capacity)
			}
			buf, raw = d.extraInput[:n], d.extraKeys[:n]
		}
		n := int(C.bp_display_keys(d.handle, &buf[0], C.int(len(buf))))
		for i := range n {
			e := &buf[i]
			raw[i] = KeyEvent{Key: int32(e.key), Mods: uint8(e.mods)}
		}
		out.Keys = raw[:n]
	}
	out.FeedbackFailed = keys&8 != 0
	out.PropertiesChanged = keys&16 != 0
	if out.PropertiesChanged {
		out.PropertiesReason = C.GoString(C.bp_display_properties_reason(d.handle))
	}
	d.setAway(C.bp_display_windowed(d.handle) != 0)
	if d.sequence != nil {
		if period, ready := d.sequence.matcher.PeriodNS(); ready {
			if c, ok := d.Clock.(*VblankClock); ok {
				c.SetExpectedPeriodNS(period)
			}
		}
	}
	var f C.bp_feedback
	for C.bp_display_feedback(d.handle, &f) != 0 {
		feedback := Feedback{MSC: uint64(f.msc), TimestampNS: int64(f.ns), RefreshNS: uint32(f.refresh), HardwareClock: f.hardware != 0, VSync: f.vsync != 0, Discarded: f.discarded != 0, PresentID: uint64(f.present_id), SubmitNS: int64(f.submit_ns), SubmitReturnNS: int64(f.submit_return_ns), PresentCallNS: int64(f.present_call_ns), OutputIdentityReason: C.GoString(&f.output_reason[0]), OutputVerified: f.output_verified != 0, OutputGeneration: uint32(f.output_generation)}
		feedback.WakeScanoutNS, feedback.WakeDispatchNS, feedback.RenderBeginNS = int64(f.wake_scanout_ns), int64(f.wake_dispatch_ns), int64(f.begin_ns)
		feedback.PresentReturnNS, feedback.SwapReturnNS = int64(f.present_return_ns), int64(f.swap_return_ns)
		feedback.WakePresentID, feedback.SnapshotPresentID, feedback.WakeByRender = uint64(f.wake_present_id), uint64(f.snapshot_present_id), f.wake_by_render != 0
		feedback.SequenceStatus = d.sequenceReason
		if d.sequence != nil {
			feedback = d.sequence.matcher.Associate(feedback, uint32(C.bp_display_output_generation(d.handle)))
		}
		if d.kms {
			feedback = kmsFeedback(feedback)
		}
		d.observeFeedback(&out, feedback)
	}
	d.feedbackStatus(&out, C.bp_display_timing_ready(d.handle) != 0)
	return out, nil
}

// InputKind identifies a raw key or pointer event.
type InputKind uint8

const (
	InputKey InputKind = iota + 1
	InputMove
	InputDown
	InputUp
	InputWheel
	InputLeave
)

// Input modifier bits.
const (
	ModShift = 1 << iota
	ModCtrl
	ModAlt
	ModGUI
)

// InputEvent is one forwarded key-down or mouse event; X/Y are window
// logical pixels. Name is SDL_GetKeyName of the keycode. Button TimestampNS
// is SDL's capture time in nanoseconds (SDL_GetTicksNS).
type InputEvent struct {
	Kind         InputKind
	Key          int32
	Name         string
	Mods         uint8
	Repeat       bool
	Button       int
	X, Y, DX, DY float32
	TimestampNS  uint64
}

// InputCapacity is the most forwarded events one poll can queue for DrainInput.
const InputCapacity = C.BP_INPUT_RING

// SetInputForward starts or stops queueing key/mouse events for DrainInput.
// Input (SDL main) thread only, like PollEvents; off queues nothing for forwarding.
func (d *NativeDisplay) SetInputForward(on bool) {
	if d.handle != nil {
		C.bp_display_set_forward(d.handle, cbool(on))
	}
}

// DrainInput copies the events queued by the last PollEvents into out.
// Input thread only.
func (d *NativeDisplay) DrainInput(out []InputEvent) int {
	if d.handle == nil || len(out) == 0 {
		return 0
	}
	buf := &d.forwardedBuffer
	n := int(C.bp_display_input(d.handle, &buf[0], C.int(min(len(out), len(buf)))))
	for i := range n {
		out[i] = inputEvent(&buf[i])
	}
	return n
}

func inputEvent(e *C.bp_input_event) InputEvent {
	v := InputEvent{Kind: InputKind(e.kind), Key: int32(e.key), Mods: uint8(e.mods), Repeat: e.repeat != 0, Button: int(e.button), X: float32(e.x), Y: float32(e.y), DX: float32(e.dx), DY: float32(e.dy), TimestampNS: uint64(e.timestamp_ns)}
	if v.Kind == InputKey {
		v.Name = C.GoString(&e.name[0])
	}
	return v
}

// SetCursorVisible shows or hides the mouse cursor. Input thread only.
func (d *NativeDisplay) SetCursorVisible(visible bool) {
	if d.handle != nil {
		C.bp_display_cursor(d.handle, cbool(visible))
	}
}

// LogicalSize gives the coordinate space of SDL pointer events. Input thread only.
func (d *NativeDisplay) LogicalSize() image.Point {
	var w, h C.int
	C.bp_display_logical_size(d.handle, &w, &h)
	return image.Pt(int(w), int(h))
}

// DefaultCursorVisible is the cursor state for the current window mode.
func (d *NativeDisplay) DefaultCursorVisible() bool { return !d.fullscreen || d.windowed }

// StartedFullscreen reports whether the window opened fullscreen; only then
// can it leave fullscreen and come back (SetFullscreen).
func (d *NativeDisplay) StartedFullscreen() bool { return d.fullscreen }

// SetFullscreen leaves borderless fullscreen into a resizable width x height
// window on the beam output (off), or returns to fullscreen (on). Input
// (SDL main) thread only, like PollEvents. The pixel-size changes it causes
// do not count as an output change, and the render thread's swapchain
// follows the window; any other size change still does.
func (d *NativeDisplay) SetFullscreen(on bool, width, height int) error {
	if d.handle == nil {
		return errors.New("present: closed display")
	}
	if !d.fullscreen {
		return errors.New("present: window opened windowed")
	}
	if C.bp_display_set_fullscreen(d.handle, cbool(on), C.int(width), C.int(height)) == 0 {
		return nativeError()
	}
	d.windowed = !on
	return nil
}

// FullscreenSettled reports that the window is fullscreen at its original
// pixels again and has held them (the beam may return). Input thread only.
func (d *NativeDisplay) FullscreenSettled() bool {
	return d.handle != nil && C.bp_display_fullscreen_settled(d.handle) != 0
}

// kmsFeedback uses the kernel refresh sampled after present completion as
// the clock identity. Scheduling delay can invent or hide misses; this is
// not the recorded flip sequence. Only hardware-timed feedback has one.
func kmsFeedback(f Feedback) Feedback {
	if f.HardwareClock && !f.Discarded && f.MSC > 0 {
		f.RecoveredMSC = f.MSC
		f.SequenceSource = "kms-sampled"
	}
	return f
}

// KMS reports a direct display (no window, no compositor).
func (d *NativeDisplay) KMS() bool { return d.kms }

func testTTYKeys() bool { return C.bp_test_tty_keys() != 0 }

// ttyTestDecoder exercises the real decoder and SDL input names without opening
// a terminal, window or GPU. Its parser state belongs to one test only.
type ttyTestDecoder struct{ parser unsafe.Pointer }

func newTTYTestDecoder() *ttyTestDecoder { return &ttyTestDecoder{C.bp_test_tty_parser_new()} }
func (d *ttyTestDecoder) close()         { C.free(d.parser) }
func (d *ttyTestDecoder) decode(b []byte, now int64) ([]InputEvent, bool) {
	var bytes *C.uchar
	if len(b) != 0 {
		bytes = (*C.uchar)(unsafe.Pointer(&b[0]))
	}
	var out [C.BP_INPUT_RING]C.bp_input_event
	var quit C.int
	n := int(C.bp_test_tty_decode(d.parser, bytes, C.int(len(b)), C.int64_t(now), &out[0], &quit))
	events := make([]InputEvent, n)
	for i := range events {
		events[i] = inputEvent(&out[i])
	}
	return events, quit != 0
}

func testKMSFeedback() bool { return C.bp_test_kms_feedback() != 0 }
func testKMSTerminal() bool { return C.bp_test_kms_terminal() != 0 }

func testModeSwitch() bool { return C.bp_test_mode_switch() != 0 }

// testWindowSwitch runs the window-switch fixture; calls is the window calls the
// return to fullscreen made, in order.
func testWindowSwitch() (calls string, ok bool) {
	var buf [256]C.char
	ok = C.bp_test_window_switch(&buf[0], C.int(len(buf))) != 0
	return C.GoString(&buf[0]), ok
}

func testInputRing() bool { return C.bp_test_input_ring() != 0 }

// testOnlyTouches takes x, y, w, h, pixel width and height of each display.
func testOnlyTouches(home, other [6]int, width, height int) bool {
	var a, b [6]C.int
	for i := range a {
		a[i], b[i] = C.int(home[i]), C.int(other[i])
	}
	return C.bp_test_only_touches(&a[0], &b[0], C.int(width), C.int(height)) != 0
}

// testHookedDevice draws through the queue hooks on a real device without a
// window: 1 worked, 0 a hook refused the work, -1 no Vulkan.
func testHookedDevice() int { return int(C.bp_test_hooked_device()) }

func testNativeSubmitHooks() (Feedback, bool) {
	var f C.bp_feedback
	ok := C.bp_test_submit_hooks(&f) != 0
	return Feedback{MSC: uint64(f.msc), TimestampNS: int64(f.ns), RefreshNS: uint32(f.refresh), HardwareClock: f.hardware != 0, PresentID: uint64(f.present_id), SubmitNS: int64(f.submit_ns), SubmitReturnNS: int64(f.submit_return_ns), PresentCallNS: int64(f.present_call_ns)}, ok
}

type NativeFrame struct {
	Texture       unsafe.Pointer
	Width, Height int
	Flipped       bool
}

// Begin may block in libplacebo acquisition; the integration must keep SDL
// input pumping on the main thread to satisfy immediate Esc while loading.
func (d *NativeDisplay) Begin() (NativeFrame, error) { return d.BeginAt(MonotonicNS(), 0) }

// testClosingDisplay owns no resources and must not be closed.
func testClosingDisplay() *NativeDisplay {
	return &NativeDisplay{handle: C.bp_test_closing_display()}
}

// BeginAt is Begin with the render loop's own begin time (MonotonicNS) and
// the snapshot feedback ID it targets from, both logged with the present.
func (d *NativeDisplay) BeginAt(beginNS int64, snapshotPresentID uint64) (NativeFrame, error) {
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	if d.handle == nil {
		return NativeFrame{}, errors.New("present: display closed")
	}
	frame := C.bp_display_acquire(d.handle, C.int64_t(beginNS), C.uint64_t(snapshotPresentID))
	if frame.ok == 0 {
		return NativeFrame{}, nativeError()
	}
	return NativeFrame{frame.texture, int(frame.width), int(frame.height), frame.flipped != 0}, nil
}

// MonotonicNS is CLOCK_MONOTONIC, the presentation-feedback clock.
func MonotonicNS() int64 { return int64(C.bp_monotonic_ns()) }

// FeedbackWait is the bound on one WaitFeedback call: about one 240 Hz
// refresh, so the render loop re-checks cancellation and stalled feedback.
const FeedbackWait = 5 * time.Millisecond

// WaitFeedback blocks the calling (render) thread on the Wayland socket until
// a presentation-feedback slot is free or timeout passes, dispatching the
// feedback queue itself (the input thread's poll dispatches it too, under the
// same feedback mutex). Never holds the native-object lock: it only touches
// the feedback queue and slots.
func (d *NativeDisplay) WaitFeedback(timeout time.Duration) (bool, error) {
	if d.handle == nil {
		return false, errors.New("present: closed display")
	}
	switch C.bp_display_wait_feedback(d.handle, C.int(timeout/time.Microsecond)) {
	case 1:
		return true, nil
	case 0:
		return false, nil
	}
	return false, errors.New("present: Wayland feedback read failed")
}

func (d *NativeDisplay) Submit() error {
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	if d.handle == nil {
		return errors.New("present: closed display")
	}
	if C.bp_display_submit(d.handle) == 0 {
		return nativeError()
	}
	return nil
}
func (d *NativeDisplay) AbortFrame() error {
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	if C.bp_display_abort(d.handle) == 0 {
		return nativeError()
	}
	return nil
}
func (d *NativeDisplay) EndRenderThread() { C.bp_display_end_render() }

func (d *NativeDisplay) Overlay(frame NativeFrame, glyphs *[192]uint32, code float32) error {
	gpu.LockNativeObjects()
	defer gpu.UnlockNativeObjects()
	if C.bp_display_overlay(d.handle, frame.Texture, (*C.uint32_t)(unsafe.Pointer(&glyphs[0])), C.float(code)) == 0 {
		return errors.New("present: safety OSD dispatch failed")
	}
	return nil
}
func (d *NativeDisplay) GPUHandle() unsafe.Pointer {
	if d.handle == nil {
		return nil
	}
	return C.bp_display_gpu(d.handle)
}

func testPixelGeometry() bool   { return C.bp_test_pixel_geometry() != 0 }
func testStartupGeometry() bool { return C.bp_test_startup_geometry() != 0 }

func testPhysicalModePixels() bool { return C.bp_test_physical_mode_pixels() != 0 }

func testFeedbackRing(pushes int) bool { return C.bp_test_feedback_ring(C.int(pushes)) != 0 }

func testFeedbackOutputIdentity() bool { return C.bp_test_feedback_output_identity() != 0 }

func cbool(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

// ThreadPriority sets the calling OS thread's scheduling priority (the
// goroutine must be locked to its thread): 0 normal, 1 high, 2 real-time.
// It reports the resulting policy for logging; failure is not fatal.
func ThreadPriority(level int) (string, bool) {
	var b [256]C.char
	ok := C.bp_thread_priority(C.int(level), &b[0], 256) != 0
	if level > 0 {
		if ok {
			priorityGiven.Store(true)
		} else {
			priorityRefused.Store(true)
		}
	}
	return C.GoString(&b[0]), ok
}

func testWindowEvents() bool { return C.bp_test_window_events() != 0 }

// No OpenNative: this fixture owns only an SDL event queue and a dummy backend.
func newPollTestDisplay() *NativeDisplay {
	h := C.bp_test_poll_open()
	if h == nil {
		return nil
	}
	clock, _ := NewVblankClock(1e9 / 240)
	return &NativeDisplay{handle: h, kms: true, Clock: clock}
}
func (d *NativeDisplay) closePollTestDisplay() { C.bp_test_poll_close(d.handle) }
func testPollKey(key int32, mods uint8, repeat bool) bool {
	return C.bp_test_poll_key(C.int(key), C.int(mods), cbool(repeat)) != 0
}
func testPollAudio(kind int, recording bool) bool {
	return C.bp_test_poll_audio(C.int(kind), cbool(recording)) != 0
}

// PriorityStatus is the immutable startup negotiation; reading it never submits
// GPU work or queries the driver during playback.
func (d *NativeDisplay) PriorityStatus() gpu.PriorityStatus {
	r := C.bp_display_priority(d.handle)
	names := [...]string{"default", "high", "realtime"}
	return gpu.PriorityStatus{Requested: names[int(r.requested)], Granted: names[int(r.granted)],
		Reason: C.GoString(r.reason), Attempted: r.attempted != 0, Strict: r.strict != 0,
		CapSysNice: r.cap_sys_nice != 0, VulkanResult: int(r.result)}
}

var priorityGiven, priorityRefused atomic.Bool

// PriorityResult reports whether the system gave this process's timing threads
// the priority they asked for, and whether it refused any. Both false: nothing
// has asked yet.
func PriorityResult() (given, refused bool) { return priorityGiven.Load(), priorityRefused.Load() }
