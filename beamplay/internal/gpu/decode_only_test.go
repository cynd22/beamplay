package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Run this test alone in a fresh process during GPU fault isolation. There
// are no textures, libplacebo frame mappings/render calls, or playback seeks: a
// decode-to-decode validation fault therefore does not require render interop.
func TestSharedVulkanH264DecodeOnlyValidated(t *testing.T) {
	if testing.Short() {
		t.Skip("serial offscreen Vulkan diagnostic; run it on its own")
	}
	runSharedVulkanDecodeOnly(t, decodeOnlyH264Fixture(t), media.OpenOptions{Mode: media.Passthrough}, 16)
}

// Auto includes native idet probing and its startup rewinds. Keep this test
// independently selectable so it can start in a fresh diagnostic process.
func TestSharedVulkanH264AutoDecodeOnlyValidated(t *testing.T) {
	if testing.Short() {
		t.Skip("serial offscreen Vulkan diagnostic; run it on its own")
	}
	runSharedVulkanDecodeOnly(t, decodeOnlyH264Fixture(t), media.OpenOptions{}, 16)
}

func TestSharedVulkanH264ScrollDecodeOnlyValidated(t *testing.T) {
	if testing.Short() {
		t.Skip("serial offscreen Vulkan diagnostic; run it on its own")
	}
	const fixture = "../../../phase0/clips/m_scroll_5994p.mkv"
	if _, err := os.Stat(fixture); err != nil {
		t.Fatal("required native H264 scrolling fixture; from beamplay/ run sh ../tools/phase0/make_patterns.sh ../phase0/clips:", err)
	}
	runSharedVulkanDecodeOnly(t, fixture, media.OpenOptions{Mode: media.Passthrough, DisableProbes: true}, 1000)
}

// Keep the mapped case independent of Auto's probes and owner-drop tests. Each
// original frame stays alive until its GPU lease retires and readback finishes.
func TestSharedVulkanH264MappedFramesValidated(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	if testing.Short() {
		t.Skip("serial offscreen Vulkan diagnostic; run it on its own")
	}
	fixture := decodeOnlyH264Fixture(t)
	t.Setenv("VK_LAYER_VALIDATE_SYNC", "1")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: true, DisableTimer: true})
	if err != nil {
		t.Fatal(err)
	}
	hardware := d.HardwareDevice()
	if hardware == nil {
		closeTestDevice(d)
		t.Fatal("shared Vulkan decode bridge required:", d.HardwareReason())
	}
	decoder, err := media.OpenWithOptions(fixture, media.OpenOptions{Mode: media.Passthrough, HardwareDevice: hardware})
	if err != nil {
		closeTestDevice(d)
		t.Fatal(err)
	}
	var active *media.Frame
	var lease *FrameLease
	var target *Texture
	completed := false
	defer func() {
		if !completed || d.Failed() {
			if active != nil {
				active.Quarantine()
			}
			decoder.Quarantine()
			if lease != nil {
				retainTestNative(lease)
			}
			if target != nil {
				retainTestNative(target)
			}
			retainTestNative(d)
			return
		}
		closeTestDecoder(d, decoder)
		closeTestTexture(d, target)
		closeTestDevice(d)
	}()
	initial := d.Diagnostics()
	if !initial.ValidationEnabled || initial.ValidationErrors != 0 || initial.PendingFrame || d.Failed() {
		t.Fatalf("required validation unavailable or failed before mapping: %+v", initial)
	}
	target, err = d.NewTexture(320, 192, 16)
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 16; index++ {
		if d.Failed() {
			t.Fatalf("GPU failed before mapped frame %d: %+v", index, d.Diagnostics())
		}
		active, err = decoder.Next()
		if err != nil || d.Failed() {
			t.Fatalf("native decode frame %d: error=%v diagnostics=%+v", index, err, d.Diagnostics())
		}
		if !active.Metadata().Hardware {
			t.Fatalf("native H264 rejected at frame %d: %+v", index, decoder.Metadata())
		}
		lease, err = d.BeginAVFrame(target, active.AVFrame(), 0, 0, 320, 192)
		if err != nil {
			t.Fatalf("begin mapped frame %d: %v", index, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if d.Failed() {
				t.Fatalf("GPU failed retiring mapped frame %d: %+v", index, d.Diagnostics())
			}
			ready, err := lease.Poll()
			if err != nil {
				t.Fatalf("retire mapped frame %d: %v", index, err)
			}
			if ready {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("mapped frame %d retirement timeout; owners retained", index)
			}
			time.Sleep(100 * time.Microsecond)
		}
		if err := lease.Close(); err != nil {
			t.Fatalf("close retired mapping frame %d: %v", index, err)
		}
		lease = nil
		pixels, err := target.Readback()
		if err != nil || d.Failed() {
			t.Fatalf("readback frame %d: error=%v diagnostics=%+v", index, err, d.Diagnostics())
		}
		var energy float64
		for pixel := 0; pixel < len(pixels); pixel += 4 {
			for channel := 0; channel < 3; channel++ {
				value := float64(pixels[pixel+channel])
				if math.IsNaN(value) || math.IsInf(value, 0) {
					t.Fatalf("nonfinite mapped frame %d pixel %d channel %d", index, pixel/4, channel)
				}
			}
			energy += float64(pixels[pixel])
		}
		if energy < 100 {
			t.Fatalf("mapped frame %d rendered black: energy=%g", index, energy)
		}
		runtime.KeepAlive(active)
		active.Close()
		active = nil
	}
	active, err = decoder.Next()
	if !errors.Is(err, io.EOF) || d.Failed() {
		t.Fatalf("unexpected frame or fault after 16 mapped frames: error=%v diagnostics=%+v", err, d.Diagnostics())
	}
	final := d.Diagnostics()
	if final.ValidationErrors != 0 || final.PendingFrame || d.Failed() {
		t.Fatalf("mapping validation failed after retirement: %+v", final)
	}
	completed = true
	t.Logf("native_mapped_frames=16 passthrough=true auto_probes=false playback_seeks=0 owner_drop=false mappings_retired_before_frame_close=true diagnostics=%+v", final)
}

func decodeOnlyH264Fixture(t *testing.T) string {
	t.Helper()
	testenv.RequireEncoder(t, "libx264")
	clip := filepath.Join(t.TempDir(), "hardware-h264.mkv")
	command := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "smptebars=size=320x192:rate=60", "-vf", "setparams=range=limited:color_primaries=bt709:color_trc=bt709:colorspace=bt709", "-frames:v", "16", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", clip)
	if log, err := command.CombinedOutput(); err != nil {
		t.Fatalf("software H264 fixture encoder: %v %s", err, log)
	}
	return clip
}

func runSharedVulkanDecodeOnly(t *testing.T, fixture string, options media.OpenOptions, minimumFrames int) {
	t.Helper()
	t.Setenv("VK_LAYER_VALIDATE_SYNC", "1")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: true, DisableTimer: true})
	if err != nil {
		t.Fatal(err)
	}
	hardware := d.HardwareDevice()
	if hardware == nil {
		closeTestDevice(d)
		t.Fatal("shared Vulkan decode bridge required:", d.HardwareReason())
	}
	initial := d.Diagnostics()
	if !initial.ValidationEnabled || initial.ValidationErrors != 0 || initial.PendingFrame || d.Failed() {
		closeTestDevice(d)
		t.Fatalf("required validation unavailable or failed before decode: %+v", initial)
	}
	options.HardwareDevice = hardware
	decoder, err := media.OpenWithOptions(fixture, options)
	if err != nil {
		closeTestDevice(d)
		t.Fatal(err)
	}
	var active *media.Frame
	completed := false
	defer func() {
		if !completed || d.Failed() {
			if active != nil {
				active.Quarantine()
			}
			decoder.Quarantine()
			retainTestNative(d)
			return
		}
		closeTestDecoder(d, decoder)
		closeTestDevice(d)
	}()
	if d.Failed() {
		t.Fatalf("native decode failed during media Open; mode=%q probes_disabled=%t diagnostics=%+v", options.Mode, options.DisableProbes, d.Diagnostics())
	}
	if decoder.Metadata().Codec != "h264" {
		t.Fatalf("decode-only fixture is not H264: %+v", decoder.Metadata())
	}
	frames := 0
	for {
		if d.Failed() {
			t.Fatalf("native decode failed before frame %d; no mapping/render calls; diagnostics=%+v", frames, d.Diagnostics())
		}
		active, err = decoder.Next()
		if d.Failed() {
			t.Fatalf("native decode failed at frame %d; no mapping/render calls; error=%v diagnostics=%+v", frames, err, d.Diagnostics())
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("native decode-only frame %d: %v", frames, err)
		}
		if !active.Metadata().Hardware || !active.Metadata().DecodedHardware {
			t.Fatalf("native H264 decode fell back at frame %d: frame=%+v decoder=%+v", frames, active.Metadata(), decoder.Metadata())
		}
		// No GPU renderer borrows this frame. FFmpeg's own DPB and submission
		// dependencies retain the decode images still needed by native work.
		active.Close()
		active = nil
		frames++
	}
	if frames < minimumFrames {
		t.Fatalf("fixture ended before exercising sustained DPB reuse: %d frames", frames)
	}
	final := d.Diagnostics()
	if !final.ValidationEnabled || final.ValidationErrors != 0 || final.PendingFrame || d.Failed() {
		t.Fatalf("native decode-only validation failed: frames=%d diagnostics=%+v", frames, final)
	}
	completed = true
	t.Logf("native_decode_only=true playback_seeks=0 probes_disabled=%t mode=%q libplacebo_frame_mappings=0 render_calls=0 frames=%d metadata=%+v diagnostics=%+v", options.DisableProbes, options.Mode, frames, decoder.Metadata(), final)
}
