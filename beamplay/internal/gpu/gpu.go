// Package gpu renders pictures and beam refreshes through libplacebo and Vulkan.
// Tests own an offscreen device; playback borrows the presenter's GPU.
// It never creates a surface or owns the display swapchain.
package gpu

/*
#cgo pkg-config: libplacebo libavformat libavcodec libavutil vulkan
#include <stdlib.h>
#include <limits.h>
#include "shim.h"
*/
import "C"

import (
	"beamplay/internal/crt"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"beamplay/shaders"
	"errors"
	"math"
	"runtime"
	"time"
	"unsafe"
)

// One picture worker owns RenderAVFrame/ScanlineRect and one refresh worker owns
// Refresh/GPUTimeNS. They share a thread-safe Vulkan GPU with separate dispatch
// contexts; published field textures stay immutable. Join workers before Close.
// All libplacebo host calls are additionally serialized in C because polling
// one object may run callbacks that mutate another thread-unsafe object.
type Device struct {
	sourceGate    func(int64) error
	handle        *C.bp_gpu
	unprovenClose bool
	specialized   bool // immutable after construction; custom headers stay generic
}

// LockNativeObjects extends the shared libplacebo object guard to presentation
// objects. Pair it with UnlockNativeObjects on the same goroutine. Pinning
// here also protects constructors/teardown outside the already pinned R loop.
func LockNativeObjects() {
	runtime.LockOSThread()
	C.bp_gpu_external_object_lock()
}

func UnlockNativeObjects() {
	C.bp_gpu_external_object_unlock()
	runtime.UnlockOSThread()
}

// ClampReadbackSlots is the fixed diagnostic ring capacity in the native shim.
const ClampReadbackSlots = int(C.BP_CLAMP_READBACK_SLOTS)

// ErrDeviceLost requires stopping work. Retain active frame, decoder-pool and
// texture owners until their GPU completion is proven or the process exits.
// A lost device cannot provide trusted safety feedback or presentation output.
var ErrDeviceLost = errors.New("Vulkan GPU failed or device lost; stop rendering")
var ErrFramePending = errors.New("GPU frame mapping remains pending; retain decoder frame and pools")
var ErrGPUCompletionTimeout = errors.New("GPU picture completion timed out; resources retained, stop rendering")

// Options configure an offscreen device (probe, tests); playback borrows the
// display's GPU instead (NewBorrowed). Validation requires the installed Khronos
// layer; enable synchronization validation with VK_LAYER_VALIDATE_SYNC=1.
type Options struct {
	// Priority is default (or empty), high or realtime; startup only.
	Priority string
	// DisableTimer disables our externally collected beam timer. libplacebo
	// dispatch still creates and queries its own internal per-pass timers.
	Validation, DisableAsyncTransfer, DisableAsyncCompute, DisableTimer, DisableVideo bool
}

const (
	FrameLeaseNone = iota
	FrameLeaseMapped
	FrameLeaseFences
	FrameLeaseRetirement
	FrameLeaseRendering
	FrameLeaseMapping
	FrameLeaseUnmapping
)

type Diagnostics struct {
	ScalarBlockLayoutEnabled, ShaderInt16Enabled, StorageBuffer16BitAccessEnabled, UniformAndStorageBuffer16BitAccessEnabled bool
	StoragePushConstant16Enabled, ShaderExpectAssumeEnabled                                                                  bool
	VideoBarrierSubmissions, VideoBarrierNS, MaxVideoBarrierNS                                                               uint64
	ValidationErrors, ObjectCalls, ObjectWaitNS, MaxObjectWaitNS                                                             uint64
	QueueLocks, QueueWaitNS, MaxQueueWaitNS                                                                                  uint64
	RefreshCalls, RefreshObjectWaitNS, MaxRefreshObjectWaitNS, LastRefreshObjectWaitNS                                       uint64
	TimerCalls, TimerObjectWaitNS, MaxTimerObjectWaitNS, LastTimerObjectWaitNS                                               uint64
	ClampPollCalls, ClampPollObjectWaitNS, MaxClampPollObjectWaitNS, LastClampPollObjectWaitNS                               uint64
	GraphicsQueueFamily, GraphicsQueueCount, ComputeQueueFamily, ComputeQueueCount, TransferQueueFamily, TransferQueueCount  uint32
	AsyncComputeConfigured, AsyncComputeRequested                                                                            bool
	PendingFrame, ValidationEnabled                                                                                          bool
	FrameLeasePhase                                                                                                          int
}

// LastRefreshObjectWaitNS reads only the refresh lock wait, without a full
// diagnostic snapshot on the render thread.
func (d *Device) LastRefreshObjectWaitNS() uint64 {
	return uint64(C.bp_gpu_last_refresh_object_wait_ns(d.handle))
}

func (d *Device) Diagnostics() Diagnostics {
	r := C.bp_gpu_get_diagnostics(d.handle)
	out := Diagnostics{ScalarBlockLayoutEnabled: r.scalar_block_layout_enabled != 0, ShaderInt16Enabled: r.shader_int16_enabled != 0, StorageBuffer16BitAccessEnabled: r.storage_buffer16_bit_access_enabled != 0, UniformAndStorageBuffer16BitAccessEnabled: r.uniform_and_storage_buffer16_bit_access_enabled != 0, StoragePushConstant16Enabled: r.storage_push_constant16_enabled != 0, ShaderExpectAssumeEnabled: r.shader_expect_assume_enabled != 0, VideoBarrierSubmissions: uint64(r.video_barrier_submissions), VideoBarrierNS: uint64(r.video_barrier_ns), MaxVideoBarrierNS: uint64(r.max_video_barrier_ns), ValidationErrors: uint64(r.validation_errors), ObjectCalls: uint64(r.object_calls), ObjectWaitNS: uint64(r.object_wait_ns), MaxObjectWaitNS: uint64(r.max_object_wait_ns), QueueLocks: uint64(r.queue_locks), QueueWaitNS: uint64(r.queue_wait_ns), MaxQueueWaitNS: uint64(r.max_queue_wait_ns), RefreshCalls: uint64(r.refresh_calls), RefreshObjectWaitNS: uint64(r.refresh_object_wait_ns), MaxRefreshObjectWaitNS: uint64(r.max_refresh_object_wait_ns), LastRefreshObjectWaitNS: uint64(r.last_refresh_object_wait_ns), TimerCalls: uint64(r.timer_calls), TimerObjectWaitNS: uint64(r.timer_object_wait_ns), MaxTimerObjectWaitNS: uint64(r.max_timer_object_wait_ns), LastTimerObjectWaitNS: uint64(r.last_timer_object_wait_ns), ClampPollCalls: uint64(r.clamp_poll_calls), ClampPollObjectWaitNS: uint64(r.clamp_poll_object_wait_ns), MaxClampPollObjectWaitNS: uint64(r.max_clamp_poll_object_wait_ns), LastClampPollObjectWaitNS: uint64(r.last_clamp_poll_object_wait_ns), GraphicsQueueFamily: uint32(r.graphics_queue_family), GraphicsQueueCount: uint32(r.graphics_queue_count), ComputeQueueFamily: uint32(r.compute_queue_family), ComputeQueueCount: uint32(r.compute_queue_count), TransferQueueFamily: uint32(r.transfer_queue_family), TransferQueueCount: uint32(r.transfer_queue_count), AsyncComputeConfigured: r.async_compute_configured != 0, AsyncComputeRequested: r.async_compute_requested != 0, PendingFrame: r.pending_frame != 0, ValidationEnabled: r.validation_enabled != 0, FrameLeasePhase: int(r.frame_lease_phase)}
	return out
}

// FrameLeasePhase observes native picture progress through an atomic load.
// It neither acquires the shared GPU object mutex nor proves completion.
func (d *Device) FrameLeasePhase() int { return int(C.bp_gpu_frame_phase(d.handle)) }

// validationMessage exercises the native callback classifier without creating
// a GPU. This path is for diagnostic regression tests, outside the render loop.
func validationMessage(message string) bool {
	msg := C.CString(message)
	defer C.free(unsafe.Pointer(msg))
	return C.bp_gpu_validation_message(msg) != 0
}

// Failed latches Vulkan device loss across the picture and refresh workers.
func (d *Device) Failed() bool { return C.bp_gpu_failed(d.handle) != 0 }

// Info reports advertised physical-device capabilities without a surface or
// swapchain query. It does not claim an enabled native presentation path.
type Info struct {
	Name, DriverName, DriverInfo                                              string
	DriverVersion, APIVersion                                                 uint32
	PresentTiming, PresentID2, PresentWait2, HDRMetadata, SwapchainColorspace bool
}

func (d *Device) ProbeInfo() Info {
	info := C.bp_gpu_probe_info(d.handle)
	return Info{Name: d.Name(), DriverName: C.GoString(&info.driver_name[0]), DriverInfo: C.GoString(&info.driver_info[0]), DriverVersion: uint32(info.driver_version), APIVersion: uint32(info.api_version), PresentTiming: info.present_timing != 0, PresentID2: info.present_id2 != 0, PresentWait2: info.present_wait2 != 0, HDRMetadata: info.hdr_metadata != 0, SwapchainColorspace: info.swapchain_colorspace != 0}
}

type Texture struct {
	handle              *C.bp_texture
	device              *Device
	Width, Height, Bits int
	borrowed            bool
	subtitleTop         int // first subtitle row + 1
}

func New() (*Device, error) {
	return NewWithOptions(Options{})
}

func option(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func NewWithOptions(o Options) (*Device, error) {
	d, err := newWithHeader(o, shaders.Header())
	if err != nil {
		return nil, err
	}
	return d.specializeBeam()
}

func (d *Device) specializeBeam() (*Device, error) {
	header := C.CString(shaders.CommonBeamHeader())
	defer C.free(unsafe.Pointer(header))
	grille := C.CString(shaders.DefaultGrilleHeader())
	defer C.free(unsafe.Pointer(grille))
	if C.bp_gpu_specialize_beam(d.handle, header, grille) == 0 {
		d.Close()
		return nil, errors.New("beam specialization allocation failed")
	}
	d.specialized = true
	return d, nil
}

// newWithHeader lets tests build a device around a shader variant.
func newWithHeader(o Options, headerText string) (*Device, error) {
	priority, err := ParsePriority(o.Priority)
	if err != nil {
		return nil, err
	}
	header := C.CString(headerText)
	defer C.free(unsafe.Pointer(header))
	handle := C.bp_gpu_create_options(header, C.bp_gpu_options{validation: option(o.Validation), disable_async_transfer: option(o.DisableAsyncTransfer), disable_async_compute: option(o.DisableAsyncCompute), disable_timer: option(o.DisableTimer), disable_video: option(o.DisableVideo), priority: C.int(priority)})
	if handle == nil {
		return nil, errors.New("headless Vulkan/libplacebo creation failed")
	}
	return &Device{handle: handle}, nil
}

// NewBorrowed creates only renderer/dispatch contexts around an existing pl_gpu.
// It never creates or destroys the device, surface, or swapchain supplied by a
// separately owned display backend. Headless tests exercise this with pl_gpu.
func NewBorrowed(handle unsafe.Pointer) (*Device, error) {
	d, err := NewBorrowedWithHeader(handle, shaders.Header())
	if err != nil {
		return nil, err
	}
	return d.specializeBeam()
}

// NewBorrowedWithHeader uses a startup-only shader variant for calibration.
// Ownership and output encoding stay the same as the ordinary borrowed path.
func NewBorrowedWithHeader(handle unsafe.Pointer, headerText string) (*Device, error) {
	if handle == nil {
		return nil, errors.New("nil borrowed libplacebo GPU")
	}
	header := C.CString(headerText)
	defer C.free(unsafe.Pointer(header))
	h := C.bp_gpu_borrow(handle, header)
	if h == nil {
		return nil, errors.New("borrowed libplacebo GPU context creation failed")
	}
	return &Device{handle: h}, nil
}
func (d *Device) NativeHandle() unsafe.Pointer { return C.bp_gpu_handle(d.handle) }

// HardwareDevice borrows a cached FFmpeg AVBufferRef sharing this VkDevice.
// Decoder clones it; its final reference retains the GPU even after Device.Close.
// Nil means the exact shared-device bridge is unavailable, with reason below.
func (d *Device) HardwareDevice() unsafe.Pointer { return C.bp_gpu_hardware_device(d.handle) }
func (d *Device) HardwareReason() string         { return C.GoString(C.bp_gpu_hardware_reason(d.handle)) }
func (t *Texture) NativeHandle() unsafe.Pointer  { return C.bp_texture_handle(t.handle) }

// WrapTexture allocates one reusable handle without owning the borrowed pl_tex.
func (d *Device) WrapTexture(handle unsafe.Pointer) (*Texture, error) {
	if handle == nil {
		return nil, errors.New("nil borrowed texture")
	}
	h := C.bp_texture_wrap(d.handle, handle)
	if h == nil {
		return nil, errors.New("borrowed texture wrapper allocation failed")
	}
	t := &Texture{handle: h, device: d, borrowed: true}
	t.updateShape()
	return t, nil
}
func (t *Texture) updateShape() {
	t.Width = int(C.bp_texture_width(t.handle))
	t.Height = int(C.bp_texture_height(t.handle))
	t.Bits = int(C.bp_texture_bits(t.handle))
}

// Rebind changes the target returned by Begin without allocating each refresh.
// The previous target must no longer be referenced by an active dispatch.
func (t *Texture) Rebind(handle unsafe.Pointer) error {
	if !t.borrowed || handle == nil {
		return errors.New("rebind requires a valid borrowed texture")
	}
	shape := C.bp_texture_rebind(t.handle, handle)
	t.Width, t.Height, t.Bits = int(shape.width), int(shape.height), int(shape.bits)
	return nil
}
func (d *Device) Close() {
	if d.handle != nil {
		d.unprovenClose = C.bp_gpu_destroy_report(d.handle) == 0
		d.handle = nil
	}
}

// CloseSafely authorizes destruction of a separately owned Vulkan parent only
// after native teardown actually succeeds. On false, keep both owners alive.
// Pending frames/textures, external hardware references or failed completion
// preserve the handle; a nil Go handle alone never certifies a prior close.
func (d *Device) CloseSafely() bool {
	if d == nil {
		return true
	}
	if d.handle == nil {
		return !d.unprovenClose
	}
	if C.bp_gpu_destroy_safely(d.handle) == 0 {
		return false
	}
	d.handle = nil
	d.unprovenClose = false
	return true
}

func (d *Device) Name() string { return C.GoString(C.bp_gpu_name(d.handle)) }

// LoadGuest installs a dependency-checked hook set returned by signal.LoadGuest.
// Every render thereafter must observe hook output or fail loudly (T5).
func (d *Device) LoadGuest(text string) error {
	shader := C.CString(text)
	defer C.free(unsafe.Pointer(shader))
	if C.bp_gpu_load_guest(d.handle, shader) == 0 {
		return errors.New("guest hook parse failed")
	}
	return nil
}
func (d *Device) Finish()           { C.bp_gpu_finish(d.handle) }
func (d *Device) GPUTimeNS() uint64 { return uint64(C.bp_gpu_time(d.handle)) }

// ClampFeedback accumulates completed counted refresh jobs. While Pending > 0,
// ClampedPixels omits those jobs and Valid is false. Positive counts remain
// reportable while pending; zero does not certify the latest frame.
// ClampsSkipped records unmeasured requested jobs; saturation never prevents a
// refresh or changes the encoded shader ceiling. Any skip makes Valid false
// until the next idle reset because coverage is incomplete.
// PollClamps and ResetClamps belong to the same worker as Refresh.
type ClampFeedback struct {
	Submitted, Completed, ClampedPixels, ClampsSkipped uint64
	Pending                                            int
	Valid, Failed                                      bool
}

// PollClamps never waits for GPU completion or downloads an image.
func (d *Device) PollClamps() ClampFeedback {
	f := C.bp_gpu_poll_clamps(d.handle)
	return clampFeedback(f)
}

// clampAvailableSlot exercises the production native ring selector without a GPU.
func clampAvailableSlot(unavailable uint32) int {
	return int(C.bp_clamp_available_slot(C.uint32_t(unavailable)))
}

// clampRecordedDispatch exercises native accounting with simulated availability.
// It never creates a device or accesses mapped GPU resources.
func clampRecordedDispatch(f ClampFeedback, counter int, requested bool) ClampFeedback {
	native := C.bp_clamp_feedback{submitted: C.uint64_t(f.Submitted), completed: C.uint64_t(f.Completed), clamped_pixels: C.uint64_t(f.ClampedPixels), clamps_skipped: C.uint64_t(f.ClampsSkipped), pending: C.int(f.Pending), valid: option(f.Valid), failed: option(f.Failed)}
	return clampFeedback(C.bp_clamp_record_dispatch(native, C.int(counter), option(requested)))
}

func clampFeedback(f C.bp_clamp_feedback) ClampFeedback {
	return ClampFeedback{Submitted: uint64(f.submitted), Completed: uint64(f.completed), ClampedPixels: uint64(f.clamped_pixels), ClampsSkipped: uint64(f.clamps_skipped), Pending: int(f.pending), Valid: f.valid != 0, Failed: f.failed != 0}
}

// ResetClamps succeeds only after all counted jobs finish; it never waits.
func (d *Device) ResetClamps() bool { return C.bp_gpu_reset_clamps(d.handle) != 0 }
func (d *Device) NewTexture(width, height, bits int) (*Texture, error) {
	if width <= 0 || height <= 0 || (bits != 16 && bits != 32) {
		return nil, errors.New("invalid texture dimensions or precision")
	}
	h := C.bp_texture_create(d.handle, C.int(width), C.int(height), C.int(bits))
	if h == nil {
		return nil, errors.New("RGBA float texture creation failed")
	}
	return &Texture{handle: h, device: d, Width: width, Height: height, Bits: bits}, nil
}
func (t *Texture) Close() {
	if t.handle != nil {
		C.bp_texture_destroy(t.device.handle, t.handle)
		t.handle = nil
	}
}
func (t *Texture) Clear(r, g, b, a float32) {
	p := [4]C.float{C.float(r), C.float(g), C.float(b), C.float(a)}
	C.bp_texture_clear(t.device.handle, t.handle, &p[0])
}

// PollIdle queries physical GPU use with timeout zero. The picture worker must
// observe idle after its final scanline write before publishing the field.
// A pool must also observe idle before reclaiming an old field texture.
func (t *Texture) PollIdle() (bool, error) {
	r := C.bp_texture_idle(t.device.handle, t.handle)
	if r < 0 {
		return false, ErrDeviceLost
	}
	return r != 0, nil
}

// IdleMark flushes and fences everything submitted so far on every queue;
// IdleWait then blocks (up to timeout) until that completes, outside the
// GPU-object lock. One goroutine at a time uses the pair (the picture
// worker). A mark whose wait was given up stays in place until it completes,
// so it may not cover work submitted since: PollIdle stays the authority on
// whether a texture is free.
func (d *Device) IdleMark() error {
	if C.bp_gpu_idle_mark(d.handle) < 0 {
		return ErrDeviceLost
	}
	return nil
}

// IdleWait reports whether the last IdleMark completed within timeout.
func (d *Device) IdleWait(timeout time.Duration) (bool, error) {
	r := C.bp_gpu_idle_wait(d.handle, C.uint64_t(max(timeout, 0)))
	if r < 0 {
		return false, ErrDeviceLost
	}
	return r != 0, nil
}

func (t *Texture) UploadRGBA(p []float32) error {
	if t.Bits != 32 || len(p) != t.Width*t.Height*4 {
		return errors.New("upload requires exact RGBA32F data")
	}
	if C.bp_texture_upload(t.device.handle, t.handle, unsafe.Pointer(&p[0])) == 0 {
		return errors.New("texture upload failed")
	}
	return nil
}

// Readback is deliberately blocking and allocates; it is only an offline test/CLI operation.
func (t *Texture) Readback() ([]float32, error) {
	if t.Bits != 16 && t.Bits != 32 {
		return nil, errors.New("float readback requires RGBA16F or RGBA32F")
	}
	n := t.Width * t.Height * 4
	out := make([]float32, n)
	if t.Bits == 32 {
		if C.bp_texture_download(t.device.handle, t.handle, unsafe.Pointer(&out[0])) == 0 {
			return nil, errors.New("readback failed")
		}
		return out, nil
	}
	raw := make([]uint16, n)
	if C.bp_texture_download(t.device.handle, t.handle, unsafe.Pointer(&raw[0])) == 0 {
		return nil, errors.New("readback failed")
	}
	for i, h := range raw {
		out[i] = half(h)
	}
	return out, nil
}
func half(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp := int((h >> 10) & 31)
	mant := uint32(h & 1023)
	if exp == 0 {
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		return float32(math.Ldexp(float64(mant), -24)) * math.Float32frombits(sign|0x3f800000)
	}
	if exp == 31 {
		return math.Float32frombits(sign | 0x7f800000 | mant<<13)
	}
	return math.Float32frombits(sign | uint32(exp+112)<<23 | mant<<13)
}

// RefreshParameters are fixed-size uniforms, so dispatch allocates no Go memory.
type RefreshParameters struct {
	FPH, Phase, Gain                  float32
	Beam                              bool
	SlotNits, PeakNits, ReferenceNits float32
	AbsolutePQ                        bool
	MaskSize, MaskStrength, MaskCut   float32
	Mask, Encode, Dither              bool
	CountClamps                       bool
	TemporalSeed                      uint32
	// Match* drive the T4 match pattern through the mask uniform slots
	// (crt.MatchLevel/MatchRatio/MatchSwap) and are only accepted while Mask is off.
	MatchLevel, MatchRatio float32
	// SeamSoften (crt.SeamSoften) is the width, in refreshes, over which each
	// refresh window ramps in and out; 0 is upstream's hard-edged window.
	SeamSoften float32
	// MinFlash (crt.MinFlash) is the shortest flash, in refreshes; dimmer pixels
	// stretch to it at lower intensity. 0 is upstream's pulse.
	MinFlash float32
	// PhosphorDecay (crt.DecayTau) is the decay time constant in refreshes; BlackLift
	// (crt.BlackLift) adds steady nits after the mask. Both 0 by default.
	PhosphorDecay, BlackLift float32
	MatchSwap                bool
	// Picture (p5) is the visible picture frame in target pixels: left,
	// top, right, bottom. Black lift is added only inside it, so bars stay
	// true black. All zero = the whole target.
	Picture [4]float32
	// HaloNits (crt.HaloNits) is the halation reserve R: steady nits added after
	// the mask, at most R per channel (0 = off); HaloShape (crt.HaloShape) is the
	// shape k. Halos are the fields' low-resolution halation images (one
	// per field, aliasing like the fields; nil = black).
	HaloNits, HaloShape float32
	// HaloPeakNits (crt.HaloPeakNits) > 0 strobes the halo with the beam (halo.glsl),
	// never above it per channel (the budget's HaloPeakNits); 0 = steady.
	// HaloMask (crt.HaloMask, 0-1, halation_mask) is how much of the grille the
	// halo carries (energy-preserving; with Mask only).
	HaloPeakNits float32
	HaloMask     float32
	Halos        [3]*Texture
	// MaskType (crt.MaskType, look.Mask*) selects the mask; MaskStripe and MaskCell
	// (crt.MaskStripe/MaskCell) are the RGB family's stripe width and cell height in pixels.
	MaskType             int
	MaskStripe, MaskCell float32
	// DamperRows (crt.DamperRow0/Row1) are the damper wires' centre rows in target
	// pixels (look.DamperRows; look.DamperNone = no wire) and
	// DamperStrength (crt.DamperStrength, 0-1) the light blocked at a wire's centre,
	// 0 = off. They shadow the grille, so they draw with Mask only; the
	// width is look.DamperSigma.
	DamperRows     [2]float32
	DamperStrength float32
	// FlashBalance (crt.FlashBalance, 0-1, flash_balance) moves each channel's flash
	// toward the timing of the pixel's brightest channel: 0 = upstream's
	// per-channel flash lengths, 1 = all three channels flash together.
	FlashBalance float32
}

func flag(v bool) C.float {
	if v {
		return 1
	}
	return 0
}
func refreshParameters(target, current, previous, previous2 *Texture, p RefreshParameters) (C.bp_params, error) {
	if target == nil || current == nil || previous == nil || previous2 == nil || current.Width != previous.Width || current.Height != previous.Height || current.Width != previous2.Width || current.Height != previous2.Height || target.Width != current.Width || target.Height != current.Height {
		return C.bp_params{}, errors.New("beam requires equally sized field images and output")
	}
	if !finite(p.Gain) || p.Gain <= 0 || p.Gain > 1 || (p.Beam && (!finite(p.FPH) || p.FPH < 2 || !finite(p.Phase) || p.Phase < 0 || p.Phase >= 1)) || (p.Mask && (!finite(p.MaskSize) || p.MaskSize < 1 || !finite(p.MaskStrength) || !finite(p.MaskCut))) || (p.Encode && (!finite(p.SlotNits) || p.SlotNits < 0 || !finite(p.PeakNits) || p.PeakNits <= 0 || !finite(p.ReferenceNits) || p.ReferenceNits <= 0)) {
		return C.bp_params{}, errors.New("invalid beam/mask/output uniforms")
	}
	if p.CountClamps && (!finite(p.SlotNits) || p.SlotNits < 0 || !finite(p.PeakNits) || p.PeakNits <= 0) {
		return C.bp_params{}, errors.New("clamp counting requires physical slot and peak nits")
	}
	matching := p.MatchLevel != 0 || p.MatchRatio != 0 || p.MatchSwap
	if matching && (p.Mask || !finite(p.MatchLevel) || p.MatchLevel < 0 || p.MatchLevel > 1 || !finite(p.MatchRatio) || p.MatchRatio < 0) {
		return C.bp_params{}, errors.New("T4 match uniforms require mask off and finite level/ratio")
	}
	if !finite(p.PhosphorDecay) || p.PhosphorDecay < 0 || p.PhosphorDecay > 0.5 || !finite(p.BlackLift) || p.BlackLift < 0 || p.BlackLift > 5 {
		return C.bp_params{}, errors.New("phosphor decay must be 0-0.5 refresh and black lift 0-5 nits")
	}
	if !finite(p.FlashBalance) || p.FlashBalance < 0 || p.FlashBalance > 1 {
		return C.bp_params{}, errors.New("flash balance must be between 0 and 1")
	}
	if !finite(p.MinFlash) || p.MinFlash < 0 || p.MinFlash > 32 {
		return C.bp_params{}, errors.New("min flash must be between 0 and 32 refreshes")
	}
	if !finite(p.SeamSoften) || p.SeamSoften < 0 || p.SeamSoften > 1 {
		return C.bp_params{}, errors.New("seam soften must be between 0 and 1 refresh")
	}
	if !finite(p.HaloNits) || p.HaloNits < 0 || (p.HaloNits > 0 && (!p.Encode || p.HaloNits > p.PeakNits)) || !finite(p.HaloShape) || p.HaloShape < 0 || p.HaloShape > 1 || !finite(p.HaloPeakNits) || p.HaloPeakNits < 0 || p.HaloPeakNits > p.PeakNits {
		return C.bp_params{}, errors.New("halation needs output encoding, 0 <= reserve <= peak and shape 0-1")
	}
	if !finite(p.HaloMask) || p.HaloMask < 0 || p.HaloMask > 1 {
		return C.bp_params{}, errors.New("halation mask must be 0-1")
	}
	if p.MaskType < 0 || p.MaskType > 3 || (p.Mask && p.MaskType > 0 && (!finite(p.MaskStripe) || p.MaskStripe < 1 || p.MaskStripe > 16 || !finite(p.MaskCell) || p.MaskCell < 2 || p.MaskCell > 64)) {
		return C.bp_params{}, errors.New("invalid mask type/geometry")
	}
	if !finite(p.DamperStrength) || p.DamperStrength < 0 || p.DamperStrength > 1 || !finite(p.DamperRows[0]) || !finite(p.DamperRows[1]) {
		return C.bp_params{}, errors.New("damper strength must be 0-1 and rows finite")
	}
	halos := p.Halos[0] != nil || p.Halos[1] != nil || p.Halos[2] != nil
	if halos {
		fields := [3]*Texture{current, previous, previous2}
		for i, h := range p.Halos {
			if h == nil || h.handle == nil {
				return C.bp_params{}, errors.New("halation needs all three halo textures")
			}
			for j := range i {
				if (fields[i] == fields[j]) != (h == p.Halos[j]) {
					return C.bp_params{}, errors.New("halo textures must alias exactly like the fields")
				}
			}
		}
	}
	var params C.bp_params
	params.v[crt.BeamFPH] = C.float(p.FPH)
	params.v[crt.BeamPhase] = C.float(p.Phase)
	params.v[crt.BeamGain] = C.float(p.Gain)
	params.v[crt.BeamEnabled] = flag(p.Beam)
	params.v[crt.SlotNits] = C.float(p.SlotNits)
	params.v[crt.PeakNits] = C.float(p.PeakNits)
	params.v[crt.ReferenceNits] = C.float(p.ReferenceNits)
	params.v[crt.AbsolutePQ] = flag(p.AbsolutePQ)
	params.v[crt.MaskSize] = C.float(p.MaskSize)
	params.v[crt.MaskStrength] = C.float(p.MaskStrength)
	params.v[crt.MaskCut] = C.float(p.MaskCut)
	params.v[crt.MaskEnabled] = flag(p.Mask)
	params.v[crt.DitherEnabled] = flag(p.Dither)
	params.v[crt.DitherSeed] = C.float(p.TemporalSeed & 0xffff)
	params.v[crt.EncodeEnabled] = flag(p.Encode)
	params.v[crt.CountClamps] = flag(p.CountClamps)
	params.v[crt.SeamSoften] = C.float(p.SeamSoften)
	params.v[crt.MinFlash] = C.float(p.MinFlash)
	params.v[crt.DecayTau] = C.float(p.PhosphorDecay)
	params.v[crt.BlackLift] = C.float(p.BlackLift)
	params.v[crt.PictureLeft], params.v[crt.PictureTop], params.v[crt.PictureRight], params.v[crt.PictureBottom] = C.float(p.Picture[0]), C.float(p.Picture[1]), C.float(p.Picture[2]), C.float(p.Picture[3])
	if matching {
		params.v[crt.MatchLevel], params.v[crt.MatchRatio], params.v[crt.MatchSwap] = C.float(p.MatchLevel), C.float(p.MatchRatio), flag(p.MatchSwap)
	}
	params.v[crt.HaloNits], params.v[crt.HaloShape], params.v[crt.HaloDownsample], params.v[crt.HaloPeakNits] = C.float(p.HaloNits), C.float(p.HaloShape), C.float(look.Downsample), C.float(p.HaloPeakNits)
	params.v[crt.MaskType], params.v[crt.MaskStripe], params.v[crt.MaskCell], params.v[crt.HaloMask] = C.float(p.MaskType), C.float(p.MaskStripe), C.float(p.MaskCell), C.float(p.HaloMask)
	params.v[crt.DamperRow0], params.v[crt.DamperRow1], params.v[crt.DamperStrength], params.v[crt.DamperSigma] = C.float(look.DamperNone), C.float(look.DamperNone), 0, C.float(look.DamperSigma)
	if p.Mask && p.DamperStrength > 0 {
		params.v[crt.DamperRow0], params.v[crt.DamperRow1], params.v[crt.DamperStrength] = C.float(p.DamperRows[0]), C.float(p.DamperRows[1]), C.float(p.DamperStrength)
	}
	params.v[crt.FlashBalance] = C.float(p.FlashBalance)
	return params, nil
}

func haloHandles(p RefreshParameters) (h0, h1, h2 *C.bp_texture) {
	if p.Halos[0] == nil {
		return nil, nil, nil
	}
	return p.Halos[0].handle, p.Halos[1].handle, p.Halos[2].handle
}

func (d *Device) Refresh(target, current, previous, previous2 *Texture, p RefreshParameters) error {
	return d.refresh(target, current, previous, previous2, p, d.beamProgram(p))
}

func (d *Device) beamProgram(p RefreshParameters) int {
	if !d.specialized || !commonBeamParameters(p) {
		return 0
	}
	if p.MaskSize == 3 && p.MaskStrength == .5 && p.MaskCut == .5 {
		return 2
	}
	if p.MaskCut != p.MaskStrength || float64(p.MaskSize) != math.Trunc(float64(p.MaskSize)) {
		return 0
	}
	return 1
}

// commonBeamParameters must match shaders.CommonBeamHeader exactly. Numeric
// light, cadence and geometry remain uniforms. beamProgram also requires
// whole-pixel MG stripes and equal dark and highlight strengths.
func commonBeamParameters(p RefreshParameters) bool {
	return p.Beam && p.Mask && p.MaskType == 0 && p.Encode && p.Dither && p.AbsolutePQ &&
		p.DamperStrength == 0 && p.FlashBalance == 0 && p.MinFlash == 0 && p.SeamSoften == 0 &&
		p.PhosphorDecay > 0 && p.HaloNits > 0 && p.HaloPeakNits > 0 && p.HaloMask > 0
}

func (d *Device) refresh(target, current, previous, previous2 *Texture, p RefreshParameters, program int) error {
	params, err := refreshParameters(target, current, previous, previous2, p)
	if err != nil {
		return err
	}
	h0, h1, h2 := haloHandles(p)
	return refreshError(C.bp_dispatch_halo(d.handle, target.handle, current.handle, previous.handle, previous2.handle, h0, h1, h2, params, nil, C.int(program)))
}

// WarmRefresh compiles all three bounded beam programs for this history pattern
// and target format. Its output is scratch: call only before showing a frame.
// Live changes then select an already compiled program, never a new variant.
func (d *Device) WarmRefresh(target, current, previous, previous2 *Texture, p RefreshParameters) error {
	if err := d.refresh(target, current, previous, previous2, p, 0); err != nil || !d.specialized {
		return err
	}
	p.Beam, p.Mask, p.Encode, p.Dither, p.AbsolutePQ = true, true, true, true, true
	p.FPH, p.MaskSize, p.MaskStrength, p.MaskCut, p.MaskType = 2.5, 3, .5, .5, 0
	p.PhosphorDecay, p.HaloMask = .25, .4
	p.HaloNits, p.HaloPeakNits = min(1, p.PeakNits), min(1, p.PeakNits)
	p.DamperStrength, p.FlashBalance, p.MinFlash, p.SeamSoften = 0, 0, 0, 0
	if err := d.refresh(target, current, previous, previous2, p, 1); err != nil {
		return err
	}
	return d.refresh(target, current, previous, previous2, p, 2)
}

func refreshError(result C.int) error {
	if result == -2 {
		return ErrDeviceLost
	}
	if result <= 0 {
		return errors.New("beam dispatch failed")
	}
	return nil
}

func finite(x float32) bool { return !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0) }
func (d *Device) Scanlines(target, source *Texture, top, pitch, sigma float32) error {
	return d.ScanlineRect(target, source, 0, top, float32(target.Width), pitch, sigma)
}
func (d *Device) ScanlineRect(target, source *Texture, left, top, width, pitch, sigma float32) error {
	return d.ScanlineRectClip(target, source, left, top, width, pitch, sigma, [4]float32{})
}

// ScanlineRectClip also blacks out everything outside clip (left, top,
// right, bottom in target pixels; all zero = no clip): overscan crops the
// picture to its aspect-correct frame.
func (d *Device) ScanlineRectClip(target, source *Texture, left, top, width, pitch, sigma float32, clip [4]float32) error {
	return d.ScanlineSpot(target, source, left, top, width, pitch, sigma, sigma, 0, clip)
}

// BlurHorizontal applies the horizontal beam (a normalised Gaussian of
// sigma source texels, roadmap item 2) to the native tube-line picture;
// target has the source's height and its width or more (a narrower
// tube_samples picture is resampled up to the panel width by the same
// Gaussian, like the DAC and beam). It runs before ScanlineSpot, which then
// samples the result sharp: ~13x cheaper than blurring inside the 4K
// scanline pass.
// MaxBlurSigma is BlurHorizontal's largest sigma in texels (the shader's
// kernel reach); callers clamp to it.
const MaxBlurSigma = 16

func (d *Device) BlurHorizontal(target, source *Texture, sigma float32) error {
	return d.BlurHorizontalSpot(target, source, sigma, .32, .32)
}

// BlurHorizontalSpot is BlurHorizontal with the brightness-dependent spot
// sigma is white's width, and each texel scatters with sigma x
// SpotSigma(c, sigmaWhite, sigmaDark) / sigmaWhite (the vertical spot's
// ratio, so the spot stays round), energy-conserving. sigmaDark equal to
// sigmaWhite is BlurHorizontal exactly. CPU reference: signal.HSpotRow.
func (d *Device) BlurHorizontalSpot(target, source *Texture, sigma, sigmaWhite, sigmaDark float32) error {
	return d.BlurHorizontalSVM(target, source, sigma, sigmaWhite, sigmaDark, SVM{})
}

// SVM is scan velocity modulation in the horizontal beam pre-pass:
// Strength 0-1 (0 = off) and Width, the edge detector's reach in source
// texels (signal.SVMWidthTexels). CPU reference: signal.SVMRow, applied to
// the source line before the spot.
type SVM struct {
	Strength float32
	Width    int
}

// MaxSVMWidth is the largest SVM width in texels (svm_width 4 on a
// panel-wide tube-line image).
const MaxSVMWidth = 64

// BlurHorizontalSVM is BlurHorizontalSpot whose taps read the source after
// scan velocity modulation (svm): per source frame, no extra pass.
func (d *Device) BlurHorizontalSVM(target, source *Texture, sigma, sigmaWhite, sigmaDark float32, svm SVM) error {
	return d.BlurHorizontalAtEmitters(target, source, sigma, sigmaWhite, sigmaDark, svm, [3]float32{})
}

// BlurHorizontalAtEmitters shifts the horizontal spot for each colour. A zero
// offset uses the ordinary pass. With offsets, target spans the tube on screen.
func (d *Device) BlurHorizontalAtEmitters(target, source *Texture, sigma, sigmaWhite, sigmaDark float32, svm SVM, x [3]float32) error {
	if d.sourceGate != nil {
		if err := d.sourceGate(800_000); err != nil {
			return err
		}
	}
	if !finite(svm.Strength) || svm.Strength < 0 || svm.Strength > 1 || (svm.Strength > 0 && (svm.Width < 1 || svm.Width > MaxSVMWidth)) {
		return errors.New("invalid scan velocity modulation")
	}
	shifted := x != ([3]float32{})
	if target == nil || source == nil || target == source || target.Width < source.Width || target.Height != source.Height || !finite(sigma) || sigma <= 0 || sigma > MaxBlurSigma ||
		!finite(sigmaWhite) || sigmaWhite <= 0 || sigmaWhite > .5 || !finite(sigmaDark) || sigmaDark <= 0 || sigmaDark > sigmaWhite {
		return errors.New("invalid horizontal beam blur")
	}
	var params C.bp_params
	params.v[crt.SLTop] = 0
	params.v[crt.SLPitch] = 1
	params.v[crt.SLWhiteSigma] = C.float(sigmaWhite)
	params.v[crt.SLLines] = -1
	params.v[crt.SLWidth] = C.float(target.Width)
	params.v[crt.SLLeft] = 0
	params.v[crt.SLDarkSigma] = C.float(sigmaDark)
	params.v[crt.SLHorizontalSigma] = C.float(sigma)
	params.v[crt.SVMStrength] = C.float(svm.Strength)
	params.v[crt.SVMWidth] = C.float(svm.Width)
	if shifted {
		if !(signal.EmitterOffsets{X: x}).Valid() {
			return errors.New("invalid horizontal emitter offsets")
		}
		for c, offset := range x {
			params.v[crt.EmitterX+c] = C.float(offset)
		}
	}
	result := C.bp_dispatch_scanline(d.handle, target.handle, source.handle, params, option(shifted))
	if result == -2 {
		return ErrDeviceLost
	}
	if result == 0 {
		return errors.New("horizontal beam dispatch failed")
	}
	return nil
}

// ScanlineSpot draws scanlines with a brightness-dependent beam: sigmaWhite
// for white, narrowing to sigmaDark for black (equal = fixed beam), and a
// horizontal Gaussian of hSigma source texels (0 = sharp nearest texel).
func (d *Device) ScanlineSpot(target, source *Texture, left, top, width, pitch, sigmaWhite, sigmaDark, hSigma float32, clip [4]float32) error {
	return d.scanlineSpot(target, source, left, top, width, pitch, sigmaWhite, sigmaDark, hSigma, clip, signal.EmitterOffsets{})
}

// ScanlineAtEmitters integrates each colour over its shifted row footprint.
// X offsets may be zeroed by a caller that shifted the horizontal pass.
func (d *Device) ScanlineAtEmitters(target, source *Texture, left, top, width, pitch, sigmaWhite, sigmaDark float32, clip [4]float32, offsets signal.EmitterOffsets) error {
	return d.scanlineSpot(target, source, left, top, width, pitch, sigmaWhite, sigmaDark, 0, clip, offsets)
}

func (d *Device) scanlineSpot(target, source *Texture, left, top, width, pitch, sigmaWhite, sigmaDark, hSigma float32, clip [4]float32, offsets signal.EmitterOffsets) error {
	if d.sourceGate != nil {
		if err := d.sourceGate(800_000); err != nil {
			return err
		}
	}
	if target == nil || source == nil || target == source || !finite(left) || !finite(top) || !finite(width) || width <= 0 || !finite(pitch) || pitch <= 0 ||
		!finite(sigmaWhite) || sigmaWhite <= 0 || sigmaWhite > .5 || !finite(sigmaDark) || sigmaDark <= 0 || sigmaDark > sigmaWhite || !finite(hSigma) || hSigma < 0 || hSigma > 16 {
		return errors.New("invalid scanline geometry/profile")
	}
	var params C.bp_params
	params.v[crt.SLTop] = C.float(top)
	params.v[crt.SLPitch] = C.float(pitch)
	params.v[crt.SLWhiteSigma] = C.float(sigmaWhite)
	params.v[crt.SLLines] = C.float(source.Height)
	params.v[crt.SLWidth] = C.float(width)
	params.v[crt.SLLeft] = C.float(left)
	params.v[crt.SLDarkSigma] = C.float(sigmaDark)
	params.v[crt.SLHorizontalSigma] = C.float(hSigma)
	params.v[crt.SLClipLeft] = C.float(clip[0])
	params.v[crt.SLClipTop] = C.float(clip[1])
	params.v[crt.SLClipRight] = C.float(clip[2])
	params.v[crt.SLClipBottom] = C.float(clip[3])
	shifted := offsets != (signal.EmitterOffsets{})
	if shifted {
		if !offsets.Valid() {
			return errors.New("invalid scanline emitter offsets")
		}
		for c := range offsets.X {
			params.v[crt.EmitterX+c] = C.float(offsets.X[c])
			params.v[crt.EmitterY+c] = C.float(offsets.Y[c])
		}
	}
	result := C.bp_dispatch_scanline(d.handle, target.handle, source.handle, params, option(shifted))
	if result == -2 {
		return ErrDeviceLost
	}
	if result == 0 {
		return errors.New("scanline dispatch failed")
	}
	return nil
}

// RenderAVFrame transfers colour metadata through pl_map_avframe/pl_render_image.
// The caller retains the C-owned AVFrame until this call returns.
func (d *Device) RenderAVFrame(target *Texture, frame unsafe.Pointer, left, top, width, height int) error {
	if frame == nil {
		return errors.New("nil AVFrame")
	}
	if target.Bits != 16 {
		return errors.New("field image must be fp16")
	}
	result := C.bp_render_frame(d.handle, target.handle, frame, C.int(left), C.int(top), C.int(width), C.int(height))
	if result == -2 {
		return ErrDeviceLost
	}
	if result == -4 {
		return ErrGPUCompletionTimeout
	}
	if result == 0 {
		return errors.New("libplacebo AVFrame rendering failed")
	}
	return nil
}

// FrameLease retains the libplacebo mapping and an AVFrame clone until all GPU
// sampling completes. Poll from the picture worker; no wait occurs inside it.
// Failure keeps native references quarantined and requires stopping the run.
type FrameLease struct{ handle *C.bp_frame_lease }

func (d *Device) BeginAVFrame(target *Texture, frame unsafe.Pointer, left, top, width, height int) (*FrameLease, error) {
	return d.BeginAVFrameOverlay(target, frame, left, top, width, height, nil)
}

// BeginAVFrameOverlay is BeginAVFrame with an optional subtitle overlay
// (as RenderAVFrameOverlay); nil draws the picture alone.
func (d *Device) BeginAVFrameOverlay(target *Texture, frame unsafe.Pointer, left, top, width, height int, overlay *Overlay) (*FrameLease, error) {
	return d.BeginAVFrameDeband(target, frame, left, top, width, height, overlay, Deband{})
}

// Deband is libplacebo's deband (pl_deband_params; mpv's deband uses the
// same shader) in libplacebo's units: Threshold is mpv's deband-threshold /
// 16.384, Grain mpv's deband-grain / 8.192 (vo_gpu_next), Radius mpv's
// deband-range. Iterations 0 is off (the zero value), and the render is
// then exactly the one without it.
type Deband struct {
	Iterations               int
	Threshold, Radius, Grain float32
}

// On reports whether the deband runs.
func (b Deband) On() bool { return b.Iterations > 0 }

func (b Deband) valid() bool {
	return !b.On() || b.Iterations <= 16 && finite(b.Threshold) && b.Threshold >= 0 && finite(b.Radius) && b.Radius >= 1 && finite(b.Grain) && b.Grain >= 0
}

// BeginAVFrameDeband is BeginAVFrameOverlay with the source debanded
// inside the render (b, off when !b.On()): each source plane is debanded
// in the file's own encoding as libplacebo reads it, before scaling and
// colour conversion, with libplacebo's deband shader dispatched in row
// tiles that are submitted one by one (shim.c bp_deband_hook); the overlay
// is drawn after, never debanded. The grain is reseeded per render call,
// so per source frame. A deband that cannot run leaves the picture
// undebanded and is reported by DebandFailed until ResetDeband.
func (d *Device) BeginAVFrameDeband(target *Texture, frame unsafe.Pointer, left, top, width, height int, overlay *Overlay, b Deband) (*FrameLease, error) {
	if d.sourceGate != nil {
		if err := d.sourceGate(800_000); err != nil {
			return nil, err
		}
	}
	if !b.valid() {
		return nil, errors.New("invalid deband parameters")
	}
	if frame == nil || target == nil || target.Bits != 16 {
		return nil, errors.New("picture mapping requires an AVFrame and fp16 target")
	}
	if d.Failed() {
		return nil, ErrDeviceLost
	}
	if d.Diagnostics().PendingFrame {
		return nil, ErrFramePending
	}
	var o *C.bp_overlay
	if overlay != nil {
		o = overlay.handle
	}
	var db C.bp_deband
	if b.On() {
		db = C.bp_deband{iterations: C.int(b.Iterations), threshold: C.float(b.Threshold), radius: C.float(b.Radius), grain: C.float(b.Grain)}
	}
	h := C.bp_render_frame_begin_deband(d.handle, target.handle, frame, C.int(left), C.int(top), C.int(width), C.int(height), o, db)
	if h == nil {
		if d.Failed() {
			return nil, ErrDeviceLost
		}
		return nil, errors.New("libplacebo AVFrame mapping/rendering failed")
	}
	lease := &FrameLease{handle: h}
	if d.Failed() {
		return lease, ErrDeviceLost
	}
	return lease, nil
}

// DebandFailed says why the deband last could not run ("" = it ran, or
// none was asked for): "skipped" (libplacebo did not hand it a plane, e.g.
// no 4-component FBO format), "no-fbo" (no texture for its output) or
// "shader" (its dispatch failed). The picture is then rendered without it,
// and renders skip it until ResetDeband, so a broken deband costs nothing
// per frame.
func (d *Device) DebandFailed() string {
	switch C.bp_deband_failed(d.handle) {
	case C.BP_DEBAND_OK:
		return ""
	case C.BP_DEBAND_SKIPPED:
		return "skipped"
	case C.BP_DEBAND_NO_FBO:
		return "no-fbo"
	case C.BP_DEBAND_SHADER:
		return "shader"
	}
	return "unknown"
}

// ResetDeband clears DebandFailed (and libplacebo's record of a disabled
// deband) so the next deband render tries again; the player calls it when
// a look is applied.
func (d *Device) ResetDeband() { C.bp_deband_reset(d.handle) }

// debandProbe sets the deband's test knobs (shim.h bp_deband_probe) and
// clears its counters; debandProbeResult reads them back. debandFail
// fakes a failure (1 shader, 2 skipped by libplacebo; 0 clears it).
func (d *Device) debandProbe(tilePx int, timed, native bool) {
	C.bp_deband_probe(d.handle, C.long(tilePx), cBool(timed), cBool(native), 0)
}

func (d *Device) debandFail(mode int) { C.bp_deband_probe(d.handle, 0, 0, 0, C.int(mode)) }

func (d *Device) debandProbeResult() (tiles int, maxTile, total time.Duration) {
	var n C.uint
	var mx, tot C.uint64_t
	C.bp_deband_probe_result(d.handle, &n, &mx, &tot)
	return int(n), time.Duration(mx), time.Duration(tot)
}

func (l *FrameLease) Poll() (bool, error) {
	if l.handle == nil {
		return true, nil
	}
	r := C.bp_frame_poll(l.handle)
	if r < 0 {
		return false, ErrDeviceLost
	}
	if r != 0 {
		l.handle = nil
	}
	return r != 0, nil
}

// Close never force-unmaps pending GPU reads.
func (l *FrameLease) Close() error {
	done, err := l.Poll()
	if err != nil {
		return err
	}
	if !done {
		return ErrFramePending
	}
	return nil
}

// Overlay is a subtitle layer composited by libplacebo onto the picture
// render (RenderAVFrameOverlay), before the signal and beam stages. Owned by
// the picture worker; Close it before the Device.
type Overlay struct {
	handle *C.bp_overlay
	device *Device
}

// OverlayPartFloats is the per-part stride of Update's parts slice: source
// rect x0,y0,x1,y1 (atlas pixels), destination rect x0,y0,x1,y1 (pixels from
// the render crop's top-left) and straight-alpha RGBA in the picture's space.
const OverlayPartFloats = 12

func (d *Device) NewOverlay() (*Overlay, error) {
	h := C.bp_overlay_create(d.handle)
	if h == nil {
		return nil, errors.New("overlay creation failed")
	}
	return &Overlay{handle: h, device: d}, nil
}

// Update uploads the first `rows` rows of a width x height single-channel
// coverage atlas and replaces the part list; no parts hides the overlay.
// It may block briefly on a driver upload and belongs on the picture worker.
func (o *Overlay) Update(atlas []byte, width, height, rows int, parts []float32) error {
	if len(parts)%OverlayPartFloats != 0 {
		return errors.New("overlay parts must be 12 floats each")
	}
	n := len(parts) / OverlayPartFloats
	if n == 0 {
		if C.bp_overlay_update(o.device.handle, o.handle, nil, 0, 0, 0, nil, 0) == 0 {
			if o.device.Failed() {
				return ErrDeviceLost
			}
			return errors.New("overlay upload failed")
		}
		return nil
	}
	if width <= 0 || height <= 0 || rows <= 0 || rows > height ||
		width > C.INT_MAX || height > C.INT_MAX || n > C.INT_MAX || width > len(atlas)/rows {
		return errors.New("invalid overlay atlas geometry")
	}
	if C.bp_overlay_update(o.device.handle, o.handle, (*C.uint8_t)(unsafe.Pointer(&atlas[0])), C.int(width), C.int(height), C.int(rows), (*C.float)(unsafe.Pointer(&parts[0])), C.int(n)) == 0 {
		if o.device.Failed() {
			return ErrDeviceLost
		}
		return errors.New("overlay upload failed")
	}
	return nil
}

// UpdateParts changes placement/colour while retaining the last uploaded
// coverage atlas. Call only when the atlas pixels and packing are unchanged.
// Like Update, an empty part list hides the overlay.
func (o *Overlay) UpdateParts(parts []float32) error {
	if len(parts)%OverlayPartFloats != 0 || len(parts)/OverlayPartFloats > C.INT_MAX {
		return errors.New("overlay parts must be 12 floats each and fit a C int")
	}
	var p *C.float
	if len(parts) > 0 {
		p = (*C.float)(unsafe.Pointer(&parts[0]))
	}
	if C.bp_overlay_update_parts(o.device.handle, o.handle, p, C.int(len(parts)/OverlayPartFloats)) == 0 {
		if o.device.Failed() {
			return ErrDeviceLost
		}
		return errors.New("overlay parts update failed")
	}
	return nil
}

// Parts is the number of parts drawn by the next render.
func (o *Overlay) Parts() int { return int(C.bp_overlay_parts(o.handle)) }

func (o *Overlay) Close() {
	if o != nil && o.handle != nil {
		C.bp_overlay_destroy(o.device.handle, o.handle)
		o.handle = nil
	}
}

// DrawOverlay blends overlay's subtitles alone onto target's crop (left,
// top, width, height), exactly as BeginAVFrameOverlay draws them after the
// picture (colours in frame's own space, so white text = video white), and
// writes no other pixel. For passes that change the picture but must not
// change its subtitles: drawPicture renders the picture without them,
// applies the deflicker gain, then draws them with this. nil or an empty
// overlay draws nothing. It does not wait for the GPU.
func (d *Device) DrawOverlay(target *Texture, frame unsafe.Pointer, left, top, width, height int, overlay *Overlay) error {
	if overlay == nil || overlay.handle == nil {
		return nil
	}
	if frame == nil || target == nil || target.Bits != 16 {
		return errors.New("overlay draw requires an AVFrame and fp16 target")
	}
	if d.sourceGate != nil {
		if err := d.sourceGate(800_000); err != nil {
			return err
		}
	}
	switch C.bp_overlay_draw(d.handle, target.handle, frame, C.int(left), C.int(top), C.int(width), C.int(height), overlay.handle) {
	case 1:
		return nil
	case -2:
		return ErrDeviceLost
	}
	return errors.New("libplacebo overlay draw failed")
}

// RenderAVFrameOverlay is RenderAVFrame with an optional subtitle overlay
// blended onto the target after the picture, inside the same render.
func (d *Device) RenderAVFrameOverlay(target *Texture, frame unsafe.Pointer, left, top, width, height int, overlay *Overlay) error {
	if overlay == nil || overlay.handle == nil {
		return d.RenderAVFrame(target, frame, left, top, width, height)
	}
	if frame == nil {
		return errors.New("nil AVFrame")
	}
	if target.Bits != 16 {
		return errors.New("field image must be fp16")
	}
	result := C.bp_render_frame_overlay(d.handle, target.handle, frame, C.int(left), C.int(top), C.int(width), C.int(height), overlay.handle)
	if result == -2 {
		return ErrDeviceLost
	}
	if result == -4 {
		return ErrGPUCompletionTimeout
	}
	if result == 0 {
		return errors.New("libplacebo AVFrame rendering failed")
	}
	return nil
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
