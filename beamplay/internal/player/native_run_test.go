package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/budget"
	"beamplay/internal/gpu"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/panel"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// fakeDisplay replaces only the output. Run still borrows a real offscreen
// GPU, decodes the fixture, runs the picture worker and renders every refresh.
// Its input owner feeds the real VblankClock, including zero-MSC Wayland and
// sampled-sequence KMS records. Native window/VT input and the OSD shader are
// not emulated. mu protects feedback, scripts and observations across threads.
type fakeDisplay struct {
	// Performance harness skips readbacks and uses a real panel size.
	profile           bool
	width, height     int
	mu                sync.Mutex
	d                 *gpu.Device
	target            *gpu.Texture
	clock             *present.VblankClock
	kms               bool
	hz                float64
	queue             int
	pending           []present.Feedback
	script            []fakeFeedback
	submitted, raster uint64
	input             []present.InputEvent
	keys              []present.KeyEvent
	stalled, changed  bool
	hidden, ended     bool
	snapshot          Snapshot
	peak              float32
	lit               bool
	capturePixels     bool
	pixels            []float32 // most recent submitted readback; immutable after Submit
	waits, retries    int
	paced             bool
	epoch             time.Time
	slowAcquire       map[uint64]time.Duration
	slowBeam          bool
	slowCount         int
	skipRasters       map[uint64]uint64
	slack             *fakeSlackTiming
}
type fakeFeedback struct {
	skip              uint64
	discard, software bool
}

var _ present.Display = (*fakeDisplay)(nil)
var errFakeCapacity = errors.New("presentation feedbacks remain in flight")

func newFakeDisplay(t *testing.T, kms bool, panelHz ...float64) *fakeDisplay {
	testenv.RequireGPU(t)
	t.Helper()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	target, err := d.NewTexture(160, 120, 16)
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	hz := 239.998 // The reference panel's measured rate, rather than nominal 240.
	if len(panelHz) > 0 {
		hz = panelHz[0]
	}
	c, err := present.NewVblankClock(1e9 / hz)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeDisplay{d: d, target: target, clock: c, kms: kms, hz: hz}
}
func (f *fakeDisplay) Close()                    { f.target.Close(); f.d.Close() }
func (f *fakeDisplay) GPUHandle() unsafe.Pointer { return f.d.NativeHandle() }
func (f *fakeDisplay) NominalHz() float64        { return f.hz }
func (*fakeDisplay) Show() error                 { return nil }
func (f *fakeDisplay) Hide()                     { f.mu.Lock(); defer f.mu.Unlock(); f.hidden = true }
func (*fakeDisplay) StartupReady() bool          { return true }
func (*fakeDisplay) RestoreInput()               {}
func (f *fakeDisplay) KMS() bool                 { return f.kms }
func (*fakeDisplay) SetInputForward(bool)        {}
func (*fakeDisplay) LogicalSize() image.Point    { return image.Pt(160, 120) }
func (f *fakeDisplay) DrainInput(dst []present.InputEvent) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := copy(dst, f.input)
	f.input = f.input[n:]
	return n
}
func (*fakeDisplay) SetCursorVisible(bool)                                    {}
func (*fakeDisplay) DefaultCursorVisible() bool                               { return false }
func (*fakeDisplay) StartedFullscreen() bool                                  { return true }
func (*fakeDisplay) SetFullscreen(bool, int, int) error                       { return nil }
func (*fakeDisplay) FullscreenSettled() bool                                  { return true }
func (f *fakeDisplay) EndRenderThread()                                       { f.mu.Lock(); defer f.mu.Unlock(); f.ended = true }
func (*fakeDisplay) AbortFrame() error                                        { return nil }
func (*fakeDisplay) Overlay(present.NativeFrame, *[192]uint32, float32) error { return nil }
func (f *fakeDisplay) capacity() int {
	if f.queue == 0 {
		return 3
	}
	return f.queue
}
func (f *fakeDisplay) Begin() (present.NativeFrame, error) { return f.BeginAt(0, 0) }
func (f *fakeDisplay) BeginAt(int64, uint64) (present.NativeFrame, error) {
	f.mu.Lock()
	delay := f.slowAcquire[f.submitted]
	delete(f.slowAcquire, f.submitted)
	if delay > 0 {
		f.slowBeam = f.slowBeam || f.snapshot.Beam
		f.slowCount++
		f.mu.Unlock()
		time.Sleep(delay)
		f.mu.Lock()
		f.slowBeam = f.slowBeam || f.snapshot.Beam
	}
	defer f.mu.Unlock()
	if len(f.pending) >= f.capacity() {
		f.retries++
		return present.NativeFrame{}, errFakeCapacity
	}
	w, h := f.width, f.height
	if w == 0 {
		w, h = 160, 120
	}
	return present.NativeFrame{Texture: f.target.NativeHandle(), Width: w, Height: h}, nil
}
func (f *fakeDisplay) Submit() error {
	// Observe the real shader output and ceiling through the complete Run path.
	var px []float32
	if !f.profile && f.slack == nil {
		var err error
		px, err = f.target.Readback()
		if err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.capturePixels {
		f.pixels = px
	}
	for i, v := range px {
		if i%4 != 3 {
			f.peak = max(f.peak, v)
			f.lit = f.lit || v > .1
		}
	}
	f.submitted++
	if f.slack != nil {
		f.pending = append(f.pending, f.slack.submit(f))
		return nil
	}
	step := fakeFeedback{}
	if len(f.script) > 0 {
		step, f.script = f.script[0], f.script[1:]
	}
	step.skip += f.skipRasters[f.submitted]
	delete(f.skipRasters, f.submitted)
	if f.paced {
		if f.epoch.IsZero() {
			f.epoch = time.Now()
		}
		// The monitor keeps scanning while acquisition stalls. Schedule a
		// new frame no earlier than the next real wall-clock refresh, so
		// stalls create genuine missed rasters instead of slowing the sink.
		raster := uint64(time.Since(f.epoch).Seconds()*f.hz) + 1
		f.raster = max(f.raster+1, raster) + step.skip
	} else {
		f.raster += 1 + step.skip
	}
	fb := present.Feedback{PresentID: f.submitted, TimestampNS: 1e9 + int64(math.Round(float64(f.raster)*1e9/f.hz)), RefreshNS: uint32(math.Round(1e9 / f.hz)), HardwareClock: !step.software, VSync: true, Discarded: step.discard, OutputVerified: true}
	if step.discard {
		fb.TimestampNS = 0
	}
	if f.kms {
		fb.MSC, fb.RecoveredMSC, fb.SequenceSource = f.raster, f.raster, "kms-sampled"
	}
	f.pending = append(f.pending, fb)
	return nil
}
func (f *fakeDisplay) WaitFeedback(timeout time.Duration) (bool, error) {
	time.Sleep(min(timeout, time.Millisecond))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waits++
	return len(f.pending) < f.capacity(), nil
}
func (f *fakeDisplay) PollEvents() (present.Events, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := present.Events{Keys: f.keys, PropertiesChanged: f.changed, PropertiesReason: "scripted output change"}
	f.keys = nil
	// The sweep's virtual clock advances only when all feedback slots are
	// queued. Rendering speed on the test machine cannot change the lead.
	if !f.stalled && len(f.pending) > 0 && (f.slack == nil || len(f.pending) == f.capacity()) &&
		(!f.paced || !time.Now().Before(f.epoch.Add(time.Duration(f.pending[0].TimestampNS-1e9)))) {
		fb := f.pending[0]
		f.pending = f.pending[1:]
		if err := f.clock.Observe(fb); err != nil {
			e.FeedbackFailed = true
		}
		e.Feedback = f.clock.Annotate(fb)
		e.Feedbacks[0], e.FeedbackCount, e.Presented = e.Feedback, 1, true
		if f.slack != nil {
			f.slack.observe(fb, &e, f.snapshot.TimingReady)
		}
	}
	e.MeasuredHz, e.TimingReady = f.clock.RefreshHz()
	e.TargetMSC, e.Missed = f.clock.TargetMSC(), f.clock.Missed()
	if f.slack != nil {
		e.Missed += f.slack.extraMissed
	}
	e.TimingReason, e.PhaseSource = f.clock.TimingReason(), f.clock.PhaseSource()
	return e, nil
}
func (f *fakeDisplay) StateChanged(s Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot = s
	if f.slack != nil {
		f.slack.snapshot(s)
	}
}

// Observe statuses from the real renderer; no render or picture step is
// replaced. Embedded methods keep its normal control capabilities.
type runRecorder struct {
	*NativeRenderer
	mu     sync.Mutex
	latest Status
}

func (r *runRecorder) Run(ctx context.Context, snaps *atomic.Pointer[Snapshot], status chan<- Status) {
	ch := make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.NativeRenderer.Run(ctx, snaps, ch) }()
	for {
		select {
		case s := <-ch:
			r.mu.Lock()
			r.latest = s
			r.mu.Unlock()
			offer(status, s)
		case <-done:
			return
		}
	}
}
func (r *runRecorder) ready(gen uint64, pts float64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.latest.Ready && r.latest.Generation == gen && r.latest.MediaPTS >= pts
}

// skipPacedUnderRace: the wall-clock-paced fake display reads back every
// picture, which takes about 5 ms under the race detector, longer than one
// 240 Hz refresh. It then really misses refreshes, and the start-up gate
// (one steady second) rightly never opens. The plain test run covers these.
func skipPacedUnderRace(t *testing.T) {
	t.Helper()
	if raceOn {
		t.Skip("paced fake display cannot hold a steady second under -race; covered by the plain run")
	}
}

type fakeRun struct {
	t      *testing.T
	f      *fakeDisplay
	r      *runRecorder
	result chan error
}

func startFakeRun(t *testing.T, path string, kms bool, panelHz ...float64) *fakeRun {
	t.Helper()
	return startFakeRunAudio(t, path, kms, nil, panelHz...)
}

func startFakeRunAudio(t *testing.T, path string, kms bool, factory func(string) (Audio, error), panelHz ...float64) *fakeRun {
	t.Helper()
	return startFakeRunAudioConfig(t, path, kms, factory, false, panelHz...)
}

func startFakeRunAudioConfig(t *testing.T, path string, kms bool, factory func(string) (Audio, error), autoBeam bool, panelHz ...float64) *fakeRun {
	t.Helper()
	return startConfiguredFakeRun(t, path, kms, factory, autoBeam, nil, panelHz...)
}

func startConfiguredFakeRun(t *testing.T, path string, kms bool, factory func(string) (Audio, error), autoBeam bool, setup func(*fakeDisplay, *NativeRenderer), panelHz ...float64) *fakeRun {
	t.Helper()
	return startFakeRunWith(t, path, kms, factory, autoBeam, fakeRunOptions{setup: setup}, panelHz...)
}

func startFakeRunWithBar(t *testing.T, path string, kms bool, factory func(string) (Audio, error), autoBeam, panel, bar bool, panelHz ...float64) *fakeRun {
	t.Helper()
	return startFakeRunWith(t, path, kms, factory, autoBeam, fakeRunOptions{panel: panel, bar: bar}, panelHz...)
}

type fakeRunOptions struct {
	setup      func(*fakeDisplay, *NativeRenderer)
	list       *Playlist
	panel, bar bool
}

func startFakeRunWith(t *testing.T, path string, kms bool, factory func(string) (Audio, error), autoBeam bool, opts fakeRunOptions, panelHz ...float64) *fakeRun {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	f := newFakeDisplay(t, kms, panelHz...)
	f.paced = factory != nil
	cfg := loadTestConfig()
	cfg.NominalHz = f.NominalHz()
	cfg.Mask, cfg.Scanlines, cfg.Halation = false, false, 0
	cfg.Diag.RenderPriority = 0
	cfg.Diag.AutoBeam = autoBeam
	cfg.WhiteNits = 10000 // over budget deliberately: output must still clamp
	r := &runRecorder{NativeRenderer: &NativeRenderer{Display: f, Config: cfg, Path: path, AudioFactory: factory}}
	if opts.setup != nil {
		opts.setup(f, r.NativeRenderer)
	}
	cfg = r.Config
	f.queue = cfg.PresentQueue
	ctx, cancel := context.WithCancel(context.Background())
	h := &fakeRun{t: t, f: f, r: r, result: make(chan error, 1)}
	// Match the native command's explicit services; the fake display observes
	// snapshots instead of presentLog. It has no look-log observer.
	caps := Capabilities{
		Playlist: opts.list,
		AB:       r, Compare: r, Decay: r, Tune: r, LookOrigin: r, SourceOrigin: r, Start: r,
		Critical: r, Audio: r, Control: r, Loader: r, Look: r, Tracks: r, Redraw: r,
		DebandFailure: r.DebandFailure, Diagnostics: r.Diagnostics,
		RefreshTiming: r.TakeRefreshTiming, Plan: r.Plan, TimingFacts: r.TimingFacts, MediaFile: r.MediaFile,
		Startup: f, StateObserver: f, ControlWindow: f, Fullscreen: f,
		DefaultCursorVisible: f.DefaultCursorVisible,
		SlackSweep:           r.SlackSweep,
	}
	if opts.panel {
		f.capturePixels = true
		r.Looks = true
		caps.Panel = r
		if opts.bar {
			caps.PanelPointer = f
			caps.PlaybackBar = &PlaybackBarOptions{Direct: kms}
		}

	}
	go func() { done, err := Run(ctx, f, r, caps, cfg, nil); <-done; h.result <- err }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.result:
		case <-time.After(10 * time.Second):
			t.Error("Run did not retire after cancellation")
			return
		}
		if !r.SafeToClose() {
			t.Error("Run did not retire borrowed GPU")
			return
		}
		f.Close()
	})
	return h
}
func (h *fakeRun) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out: %s; critical=%+v", what, h.r.CriticalStatus())
		}
		time.Sleep(time.Millisecond)
	}
}
func (h *fakeRun) state(cond func(*fakeDisplay) bool) bool {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return cond(h.f)
}
func (h *fakeRun) edit(fn func(*fakeDisplay)) { h.f.mu.Lock(); defer h.f.mu.Unlock(); fn(h.f) }
func (h *fakeRun) arm() {
	h.t.Helper()
	h.until("qualified timing and decoded picture", func() bool {
		return h.r.ready(0, 0) && h.state(func(f *fakeDisplay) bool { return f.snapshot.TimingReady })
	})
	if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
		h.t.Fatal("beam started on")
	}
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents('b') })
	h.until("B enables beam", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) })
}
func (h *fakeRun) quit(wantError string) {
	h.t.Helper()
	start := time.Now()
	if wantError == "" {
		h.edit(func(f *fakeDisplay) { f.keys = keyEvents(present.KeyEscape) })
	}
	select {
	case err := <-h.result:
		h.result <- err // cleanup owns GPU closure
		if (wantError == "" && err != nil) || (wantError != "" && (err == nil || !strings.Contains(err.Error(), wantError))) {
			h.t.Fatalf("Run returned %v, want %q", err, wantError)
		}
	case <-time.After(3 * time.Second):
		h.t.Fatal("quit failed to retire Run")
	}
	if time.Since(start) > time.Second {
		h.t.Error("quit took over one second")
	}
	if !h.state(func(f *fakeDisplay) bool { return f.hidden && f.ended }) {
		h.t.Error("quit did not hide output and end render thread")
	}
}

func TestNativeRunSteady(t *testing.T) {
	path := mediatest.Clip(t, "white", 160, 120, "24", 10, "white", 0)
	for _, hz := range []float64{239.998, 240, 240.002} {
		for _, kms := range []bool{false, true} {
			name := "Wayland-zero-MSC"
			if kms {
				name = "KMS-sampled"
			}
			t.Run(fmt.Sprintf("%s/%.3fHz", name, hz), func(t *testing.T) {
				h := startFakeRun(t, path, kms, hz)
				h.edit(func(f *fakeDisplay) { f.keys = keyEvents('b') }) // unqualified B
				h.until("first feedback", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.PresentID > 0 }) })
				if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
					t.Fatal("unqualified B enabled beam")
				}
				h.arm()
				h.until("steady media advance", func() bool { return h.r.ready(0, .2) })
				// The details page's numbers, from the real render loop.
				if facts := h.r.TimingFacts(); facts.Direct != kms || facts.PlannedSweeps != 4 || facts.Even == 0 || facts.Uneven > facts.Even {
					t.Errorf("details page facts %+v (direct display %t)", facts, kms)
				}
				h.quit("")
				h.f.mu.Lock()
				defer h.f.mu.Unlock()
				ceiling := float32(math.Floor(budget.PQEncode(.95*h.r.Config.PeakNits)*1023-.0001) / 1023)
				if !h.f.lit || h.f.peak > ceiling+1e-6 {
					t.Fatalf("rendered lit=%t peak=%g ceiling=%g", h.f.lit, h.f.peak, ceiling)
				}
				if h.f.clock.Missed() != 0 {
					t.Fatalf("steady feedback counted %d misses", h.f.clock.Missed())
				}
			})
		}
	}
}
func TestNativeRunFeedback(t *testing.T) {
	path := mediatest.Clip(t, "white", 160, 120, "24", 10, "white", 0)
	for _, scenario := range []string{"skip", "discard", "burst", "episode-burst", "stall", "output-change", "media-error", "unqualified"} {
		t.Run(scenario, func(t *testing.T) {
			h := startFakeRun(t, path, false)
			h.arm()
			switch scenario {
			case "skip", "discard":
				var before uint64
				h.edit(func(f *fakeDisplay) {
					before = f.submitted
					step := fakeFeedback{skip: 1}
					if scenario == "discard" {
						step = fakeFeedback{discard: true}
					}
					f.script = []fakeFeedback{step}
				})
				h.until("script drained", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.PresentID >= before+5 }) })
				h.f.mu.Lock()
				missed, beam := h.f.clock.Missed(), h.f.snapshot.Beam
				h.f.mu.Unlock()
				want := uint64(1)
				if missed != want || !beam {
					t.Fatalf("missed=%d want=%d beam=%t", missed, want, beam)
				}
			case "burst", "episode-burst":
				h.edit(func(f *fakeDisplay) {
					f.script = []fakeFeedback{{skip: 25}}
					if scenario == "episode-burst" {
						// Four separate episodes, each >100 ms apart in
						// hardware time, but all inside one second.
						f.script = make([]fakeFeedback, 79)
						for i := 0; i < len(f.script); i += 26 {
							f.script[i].skip = 1
						}
					}
				})
				h.until("miss burst withdraws beam", func() bool { return h.state(func(f *fakeDisplay) bool { return !f.snapshot.Beam }) })
				var before uint64
				h.edit(func(f *fakeDisplay) { before = f.submitted })
				h.until("playback continues without rearm", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.PresentID > before+20 }) })
				if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
					t.Fatal("beam rearmed after burst")
				}
			case "stall":
				h.edit(func(f *fakeDisplay) { f.stalled = true })
				h.until("capacity retry during stalled feedback", func() bool {
					return h.state(func(f *fakeDisplay) bool { return len(f.pending) == 3 && f.waits > 0 && f.retries > 0 })
				})
			case "output-change":
				h.edit(func(f *fakeDisplay) { f.changed = true })
				h.quit("output changed")
				return
			case "media-error":
				// The display cannot manufacture decoder failures. Inject at the real
				// media-failure boundary, then let Run withdraw the beam and report it.
				h.r.mediaFailed(nil, "scripted decode failure")
				h.until("media error withdraws beam", func() bool { return h.state(func(f *fakeDisplay) bool { return !f.snapshot.Beam }) })
				h.until("renderer refuses beam after media error", func() bool { h.r.mu.Lock(); defer h.r.mu.Unlock(); return h.r.latest.Ready && !h.r.latest.BeamAllowed })
			case "unqualified":
				h.edit(func(f *fakeDisplay) { f.script = []fakeFeedback{{software: true}} })
				h.until("invalid hardware feedback withdraws beam", func() bool {
					return h.state(func(f *fakeDisplay) bool { return !f.snapshot.TimingReady && !f.snapshot.Beam })
				})
			}
			h.quit("")
		})
	}
}
func TestNativeRunSeekAndLoad(t *testing.T) {
	a := mediatest.Clip(t, "a", 160, 120, "24", 30, "white", 0)
	b := mediatest.Clip(t, "b", 160, 120, "25", 30, "gray", 0)
	h := startFakeRun(t, a, false)
	h.arm()
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents(present.KeyRight) })
	h.until("seek reaches renderer and picture worker", func() bool { return h.r.ready(1, 10) })
	seq, err := h.r.Load(LoadRequest{Path: b, AudioTrack: -1})
	if err != nil {
		t.Fatal(err)
	}
	var opened LoadEvent
	h.until("load opened", func() bool {
		select {
		case opened = <-h.r.LoadEvents():
			return true
		default:
			return false
		}
	})
	if opened.Seq != seq || opened.Phase != LoadOpened {
		t.Fatalf("load open: %+v", opened)
	}
	// Commit the prepared file, then let the real Model publish its next seek
	// generation (as the control command's input owner does).
	h.r.CommitLoad(seq, 2)
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents(present.KeyLeft) }) // publish the committed load generation through a real backwards key seek
	h.until("new file displayed", func() bool {
		return h.r.ready(2, .1) && h.r.MediaFile() == b && h.r.Plan() != nil && h.r.Plan().Source == "25/1"
	})
	var swapped LoadEvent
	h.until("load swapped", func() bool {
		select {
		case swapped = <-h.r.LoadEvents():
			return true
		default:
			return false
		}
	})
	if swapped.Seq != seq || swapped.Phase != LoadSwapped {
		t.Fatalf("load swap: %+v", swapped)
	}
	h.quit("")
}

// A real decoder/audio owner with an ideal wall-clock sink and a paced fake
// display: qualification and B must not leave a persistent audio-clock step.
// This cannot model PipeWire startup buffering or the retained file's AAC.
func TestNativeRunBeamAudioClock(t *testing.T) {
	skipPacedUnderRace(t)
	path := mediatest.Clip(t, "beam-audio", 160, 120, "24000/1001", 10, "white", 440)
	h := startFakeRunAudio(t, path, false, func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true}, nil
			}})
	})
	get := func() audio.PlaybackStatus { return h.r.AudioEvents(AudioInput{}) }
	h.until("sound ready before B", func() bool { s := get(); return s.Ready && !s.Paused && s.Restarts == 1 })
	before := get()
	if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
		t.Fatal("beam started on")
	}
	h.arm()
	for i, beam := range []bool{true, false, true} {
		if !beam || h.state(func(f *fakeDisplay) bool { return !f.snapshot.Beam }) {
			h.edit(func(f *fakeDisplay) { f.keys = keyEvents('b') })
			h.until("B toggles beam", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam == beam }) })
		}
		start := get().VideoPTS
		delay := .25
		if i == 0 {
			delay = 2
		} // the retained run's early sample
		h.until("sample after beam transition", func() bool { return get().VideoPTS > start+delay })
		after := get()
		t.Logf("beam=%t offset before %.2f ms after %.2f ms; restarts %d -> %d", beam, before.AVOffsetSeconds*1000, after.AVOffsetSeconds*1000, before.Restarts, after.Restarts)
		if !after.Ready || after.Paused || after.Restarts != before.Restarts || after.Generation != before.Generation || math.Abs(after.AVOffsetSeconds-before.AVOffsetSeconds) > .025 {
			t.Fatalf("beam clock step: before %+v after %+v", before, after)
		}
	}
	h.quit("")
}

// Reproduce the real from-zero acquisition stalls with a sink available
// immediately. The display's raster keeps advancing during each stall.
// The late startup stall must occur beam-off, then steady feedback permits B.
func TestNativeRunStartupStallsAudioClock(t *testing.T) {
	skipPacedUnderRace(t)
	path := mediatest.Clip(t, "startup-stalls", 160, 120, "24000/1001", 10, "white", 440)
	h := startFakeRunAudioConfig(t, path, false, func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true, startupDelay: 80 * time.Millisecond}, nil
			}})
	}, true)
	h.edit(func(f *fakeDisplay) {
		f.slowAcquire = map[uint64]time.Duration{8: 58 * time.Millisecond, 11: 49 * time.Millisecond, 157: 5 * time.Millisecond}
		f.skipRasters = map[uint64]uint64{158: 1}
	})
	get := func() audio.PlaybackStatus { return h.r.AudioEvents(AudioInput{}) }
	h.until("startup sound available", func() bool { s := get(); return s.Ready && !s.Paused && s.Restarts == 1 })
	h.until("late startup acquire", func() bool { return h.state(func(f *fakeDisplay) bool { return f.submitted > 160 }) })
	if h.state(func(f *fakeDisplay) bool {
		return f.snapshot.Beam || f.snapshot.TimingReady || f.slowBeam || f.slowCount != 3
	}) {
		t.Fatal("beam qualified during startup stalls")
	}
	h.until("auto-beam after steady startup", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) })
	h.until("two seconds of video", func() bool { return get().VideoPTS >= 2 })
	s := get()
	t.Logf("two-second offset %.2f ms, restarts %d, startup stalls beam-on=%t", s.AVOffsetSeconds*1000, s.Restarts, h.state(func(f *fakeDisplay) bool { return f.slowBeam }))
	if math.Abs(s.AVOffsetSeconds) > .025 || s.Restarts != 1 {
		t.Fatalf("startup clock offset %+v", s)
	}
	h.quit("")
}

func TestNativeRunAutoBeamMissStaysOff(t *testing.T) {
	skipPacedUnderRace(t)
	path := mediatest.Clip(t, "auto-beam-misses", 160, 120, "24000/1001", 10, "white", 440)
	h := startFakeRunAudioConfig(t, path, false, func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true}, nil
			}})
	}, true)
	h.until("initial auto-beam", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) })
	h.edit(func(f *fakeDisplay) { f.script = []fakeFeedback{{skip: 25}} })
	h.until("miss withdrawal", func() bool { return h.state(func(f *fakeDisplay) bool { return !f.snapshot.Beam }) })
	get := func() audio.PlaybackStatus { return h.r.AudioEvents(AudioInput{}) }
	start := get().VideoPTS
	h.until("no re-arm after two seconds", func() bool {
		if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
			t.Fatal("CLI auto-beam re-armed after misses")
		}
		return get().VideoPTS > start+2.15
	})
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents('b') })
	h.until("viewer B re-arms", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) })
	h.quit("")
}

// The same source frame can differ by one 10-bit dither step between
// refreshes, plus the rounding of its two RGBA16F readbacks.
const panelPixelTolerance = 1.0/1023 + 1.0/2048

type panelFrameDiff struct {
	changed, topRowChanged int
	peak                   float32
	index                  int // component with the largest absolute difference
}

func comparePanelFrames(base, current []float32, width int) (d panelFrameDiff) {
	for i := 0; i < len(base); i += 4 {
		changed := false
		for c := range 3 {
			delta := float32(math.Abs(float64(current[i+c] - base[i+c])))
			if delta > d.peak {
				d.peak, d.index = delta, i+c
			}
			if delta > panelPixelTolerance {
				changed = true
			}
		}
		if changed {
			d.changed++
			if i/4 < width {
				d.topRowChanged++
			}
		}
	}
	return d
}

// Decode a uniform clip and pause on a real picture. SDR black has a
// nonzero linear level under BT.1886, so compare against that same still.
func TestNativeRunSettingsPanel(t *testing.T) {
	testenv.RequireGPU(t)
	const width, height = 160, 120
	path := mediatest.Clip(t, "panel", width, height, "24", 5, "black", 0)
	for _, kms := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", kms), func(t *testing.T) {
			h := startFakeRunWithBar(t, path, kms, nil, false, true, false)
			press := func(keys ...int32) { h.edit(func(f *fakeDisplay) { f.keys = keyEvents(keys...) }) }
			latest := func() (uint64, []float32) {
				h.f.mu.Lock()
				defer h.f.mu.Unlock()
				return h.f.submitted, h.f.pixels
			}
			h.until("decoded picture", func() bool { return h.r.ready(0, .02) })
			press(' ')
			h.until("paused", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Paused }) })
			paused, _ := latest()
			h.until("paused picture submitted", func() bool { seq, _ := latest(); return seq > paused+1 })
			last, base := latest()
			center := 4 * (height/2*width + width/2)
			t.Logf("closed baseline submit=%d center=(%d,%d) RGB=%v", last, width/2, height/2, base[center:center+3])
			waitPanel := func(stage string, visible bool) {
				t.Helper()
				var d panelFrameDiff
				px := base
				// Log the last submitted comparison on success or timeout.
				defer func() {
					j := d.index / 4
					t.Logf("%s submit=%d changed=%d/%d topRowChanged=%d maxDelta=%.7f at (%d,%d) baselineRGB=%v actualRGB=%v", stage, last, d.changed, width*height, d.topRowChanged, d.peak, j%width, j/width, base[4*j:4*j+3], px[4*j:4*j+3])
				}()
				h.until(stage, func() bool {
					seq, frame := latest()
					if seq <= last {
						return false
					}
					last, px = seq, frame
					d = comparePanelFrames(base, px, width)
					if visible {
						// On this output the opaque form covers most of the
						// image and leaves the top edge of the film exposed.
						return d.changed > width*height/4 && d.topRowChanged == 0
					}
					return d.changed == 0
				})
			}
			press('v')
			waitPanel("open on paused frame", true)
			press(present.KeyEscape)
			waitPanel("first Esc restores same paused frame", false)

			press('v', present.KeyDown, present.KeyLeft)
			h.until("gain edit adopted", func() bool {
				return h.r.ready(1, 0) && h.state(func(f *fakeDisplay) bool { return f.snapshot.Look != nil && f.snapshot.Look.cfgs[0].Gain < 1 })
			})
			waitPanel("panel after gain edit", true)
			press(present.KeyEscape)
			waitPanel("closed after gain edit", false)
			h.quit("")
		})
	}
}

// The fake presenter still renders through real Vulkan. Compare whole
// submitted frames of the same uniform playing film before input, while the
// bar shows and after its quiet timeout. Successive refreshes of one film
// differ by dither, so "unchanged" means within panelPixelTolerance, as in
// TestNativeRunSettingsPanel; a bit-exact comparison never matches on RADV.
func TestNativeRunPlaybackBar(t *testing.T) {
	testenv.RequireGPU(t)
	const width, height = 160, 120
	// Long enough that the three-second timeout falls well before the end of
	// the file, although the unpaced fake display plays faster than real time.
	path := mediatest.Clip(t, "playbackbar", width, height, "24", 30, "black", 0)
	bar := panel.BarRect(image.Pt(width, height))
	for _, kms := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", kms), func(t *testing.T) {
			h := startFakeRunWithBar(t, path, kms, nil, false, true, true)
			latest := func() (uint64, []float32) {
				h.f.mu.Lock()
				defer h.f.mu.Unlock()
				return h.f.submitted, h.f.pixels
			}
			// Pixels beyond tolerance, split by the bar's rectangle.
			type diff struct {
				inside, cursor, outside int
				peak                    float32
				at                      image.Point
			}
			pointerRect := image.Rect(1, 2, 12, 16)
			compare := func(base, px []float32) (d diff) {
				for i := 0; i < len(base); i += 4 {
					changed := false
					for c := range 3 {
						delta := float32(math.Abs(float64(px[i+c] - base[i+c])))
						if delta > d.peak {
							d.peak, d.at = delta, image.Pt(i/4%width, i/4/width)
						}
						changed = changed || delta > panelPixelTolerance
					}
					if !changed {
						continue
					}
					if image.Pt(i/4%width, i/4/width).In(bar) {
						d.inside++
					} else if kms && image.Pt(i/4%width, i/4/width).In(pointerRect) {
						d.cursor++
					} else {
						d.outside++
					}
				}
				return d
			}
			// The upload worker has taken the withdrawal (it then calls
			// SetInterface(nil), which restores the original refresh shader;
			// TestInterfaceLayerOnRefresh proves that step bit for bit).
			withdrawn := func() bool {
				p := &h.r.panel
				p.mu.Lock()
				defer p.mu.Unlock()
				return !p.visible && !p.dirty && p.pending == nil
			}
			h.until("first picture", func() bool { return h.r.ready(0, .02) })
			var last uint64
			var base []float32
			h.until("hidden pixels", func() bool { last, base = latest(); return len(base) == width*height*4 })
			if !withdrawn() {
				t.Fatal("interface image present before any input")
			}
			wait := func(stage string, cond func(diff) bool) {
				t.Helper()
				var d diff
				start := time.Now()
				defer func() {
					t.Logf("%s after %.2fs: submit=%d changed inside bar=%d/%d outside=%d maxDelta=%.6f at %v (tolerance %.6f)",
						stage, time.Since(start).Seconds(), last, d.inside, bar.Dx()*bar.Dy(), d.outside, d.peak, d.at, panelPixelTolerance)
				}()
				h.until(stage, func() bool {
					seq, px := latest()
					if seq <= last {
						return false
					}
					last = seq
					d = compare(base, px)
					return cond(d)
				})
			}
			wait("film unchanged before input", func(d diff) bool { return d.inside == 0 && d.cursor == 0 && d.outside == 0 })
			h.edit(func(f *fakeDisplay) {
				f.input = append(f.input, present.InputEvent{Kind: present.InputMove, X: 2, Y: 3})
			})
			shown := time.Now()
			// The bar's opaque backing covers nearly all of its rectangle;
			// only the direct pointer may draw elsewhere.
			wait("bar and pointer appear in their rectangles", func(d diff) bool {
				if d.outside > 0 {
					t.Fatalf("bar changed %d pixels outside %v", d.outside, bar)
				}
				return d.inside > bar.Dx()*bar.Dy()*3/4 && (!kms || d.cursor > 0)
			})
			h.until("bar withdrawn after inactivity", withdrawn)
			quiet := time.Since(shown)
			t.Logf("interface image withdrawn %.2fs after the key", quiet.Seconds())
			if quiet < 2500*time.Millisecond {
				t.Fatalf("bar withdrawn after %v, before the three-second quiet period", quiet)
			}
			if h.state(func(f *fakeDisplay) bool { return f.snapshot.Paused }) {
				t.Fatal("film paused; the timeout must be tested during playback")
			}
			// The upload worker may still be finishing the withdrawal for a
			// frame or two; then the original film stays.
			wait("original output after inactivity", func(d diff) bool { return d.inside == 0 && d.cursor == 0 && d.outside == 0 })
			for range 10 {
				wait("original output stays", func(d diff) bool {
					if d.inside > 0 || d.cursor > 0 || d.outside > 0 {
						t.Fatalf("frame after withdrawal differs: inside=%d outside=%d maxDelta=%.6f at %v", d.inside, d.outside, d.peak, d.at)
					}
					return true
				})
			}
			h.quit("")
		})
	}
}
