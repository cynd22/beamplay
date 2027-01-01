package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Complete enabled features cannot repair FFmpeg 9.0.2's integer FFV1 setup
// descriptor defect. This proves explicit software fallback with safe GPU
// upload/mapping; it does not claim native compute decode coverage.
func TestSharedVulkanFFV1SoftwareFallbackValidated(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	if testing.Short() {
		t.Skip("serial offscreen Vulkan diagnostic; run it on its own")
	}
	const fixture = "../../../phase0/clips/t6_scanlines_480p.mkv"
	if _, err := os.Stat(fixture); err != nil {
		t.Fatal("required small FFV1 fixture; from beamplay/ run sh ../tools/phase0/make_patterns.sh ../phase0/clips:", err)
	}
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
		reason := d.HardwareReason()
		closeTestDevice(d)
		t.Fatal("shared Vulkan compute decoder context required:", reason)
	}
	decoder, err := media.OpenWithOptions(fixture, media.OpenOptions{Mode: media.Passthrough, DisableProbes: true, HardwareDevice: hardware})
	if err != nil {
		closeTestDevice(d)
		t.Fatal(err)
	}
	var frame *media.Frame
	var lease *FrameLease
	var target *Texture
	completed := false
	defer func() {
		if !completed || d.Failed() {
			if frame != nil {
				frame.Quarantine()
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
	metadata := decoder.Metadata()
	initial := d.Diagnostics()
	if metadata.Codec != "ffv1" || !initial.ValidationEnabled || initial.ValidationErrors != 0 || initial.PendingFrame || !initial.ScalarBlockLayoutEnabled || !initial.ShaderInt16Enabled || !initial.StorageBuffer16BitAccessEnabled || !initial.UniformAndStorageBuffer16BitAccessEnabled || !initial.StoragePushConstant16Enabled || !initial.ShaderExpectAssumeEnabled || d.Failed() {
		t.Fatalf("required FFV1/validation path unavailable: metadata=%+v diagnostics=%+v", metadata, initial)
	}
	if !metadata.HardwareRequested || metadata.DecodePath != "software" || metadata.DecodeReason != metadata.NativeUnavailableReason || !strings.Contains(metadata.NativeUnavailableReason, "VUID-08114") {
		t.Fatalf("native FFV1 descriptor fallback was hidden: %+v", metadata)
	}
	target, err = d.NewTexture(320, 180, 16)
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 4; index++ {
		if d.Failed() {
			t.Fatalf("GPU failed before FFV1 frame %d: %+v", index, d.Diagnostics())
		}
		frame, err = decoder.Next()
		if err != nil || d.Failed() {
			t.Fatalf("software FFV1 decode frame %d: error=%v diagnostics=%+v", index, err, d.Diagnostics())
		}
		if frame.Metadata().Hardware || frame.Metadata().DecodedHardware {
			t.Fatalf("FFV1 created native decoder work despite descriptor gate: frame=%+v decoder=%+v", frame.Metadata(), decoder.Metadata())
		}
		lease, err = d.BeginAVFrame(target, frame.AVFrame(), 0, 0, 320, 180)
		if err != nil {
			t.Fatalf("begin FFV1 mapping frame %d: %v", index, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if d.Failed() {
				t.Fatalf("GPU failed retiring FFV1 frame %d: %+v", index, d.Diagnostics())
			}
			ready, err := lease.Poll()
			if err != nil {
				t.Fatalf("retire FFV1 mapping frame %d: %v", index, err)
			}
			if ready {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("FFV1 frame %d retirement timeout; owners retained", index)
			}
			time.Sleep(100 * time.Microsecond)
		}
		if err := lease.Close(); err != nil {
			t.Fatalf("close retired FFV1 mapping frame %d: %v", index, err)
		}
		lease = nil
		pixels, err := target.Readback()
		if err != nil || d.Failed() {
			t.Fatalf("FFV1 readback frame %d: error=%v diagnostics=%+v", index, err, d.Diagnostics())
		}
		var energy float64
		for pixel := 0; pixel < len(pixels); pixel += 4 {
			for channel := 0; channel < 3; channel++ {
				value := float64(pixels[pixel+channel])
				if math.IsNaN(value) || math.IsInf(value, 0) {
					t.Fatalf("nonfinite FFV1 frame %d pixel %d channel %d", index, pixel/4, channel)
				}
			}
			energy += float64(pixels[pixel])
		}
		if energy < 100 {
			t.Fatalf("software FFV1 frame %d rendered black: energy=%g", index, energy)
		}
		runtime.KeepAlive(frame)
		frame.Close()
		frame = nil
		info := d.Diagnostics()
		// QueueLocks counts only FFmpeg's AVVulkanDevice native queue callback,
		// not libplacebo upload/render submissions. No decoder callback is valid
		// for this software fallback, even though readback still uses the GPU.
		if info.ValidationErrors != 0 || info.PendingFrame || info.VideoBarrierSubmissions != 0 || info.QueueLocks != initial.QueueLocks || d.Failed() {
			t.Fatalf("FFV1 fallback submitted native decode work or failed at frame %d: %+v", index, info)
		}
	}
	completed = true
	// Keep the denial's historical VUID in metadata, already asserted above,
	// without emitting it as a fresh validation marker to the soak supervisor.
	t.Logf("native_FFV1_compute=false software_fallback=true native_validation_rule=08114 mapped_frames=4 probes=false playback_seeks=0 video_barrier_submissions=0 retired_before_frame_close=true codec=%s actual_decode_path=%s diagnostics=%+v", decoder.Metadata().Codec, decoder.Metadata().DecodePath, d.Diagnostics())
}
