package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSharedVulkanHardwareDecodeAndFrameMapping(t *testing.T) {
	d := device(t)
	hardware := d.HardwareDevice()
	t.Logf("hardware_reason=%s", d.HardwareReason())
	if hardware == nil {
		t.Fatal("machine's shared Vulkan decode bridge unavailable", d.HardwareReason())
	}
	testenv.RequireEncoder(t, "libx264")
	clip := filepath.Join(t.TempDir(), "hardware-h264.mkv")
	command := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "smptebars=size=320x192:rate=60", "-vf", "setparams=range=limited:color_primaries=bt709:color_trc=bt709:colorspace=bt709", "-frames:v", "16", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", clip)
	if log, e := command.CombinedOutput(); e != nil {
		t.Fatalf("hardware fixture encoder: %v %s", e, log)
	}
	decoder, e := media.OpenWithOptions(clip, media.OpenOptions{Mode: media.Passthrough, HardwareDevice: hardware})
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, decoder)
	out := texture(t, d, 320, 192, 16)
	for i := 0; i < 4; i++ {
		frame, e := decoder.Next()
		if e != nil {
			t.Fatal(e)
		}
		defer closeTestFrame(d, frame)
		if !frame.Metadata().Hardware {
			t.Fatalf("shared device did not select Vulkan H264: %+v decoder=%+v", frame.Metadata(), decoder.Metadata())
		}
		if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, 320, 192); e != nil {
			closeTestFrame(d, frame)
			t.Fatal(e)
		}
		runtime.KeepAlive(frame)
		closeTestFrame(d, frame)
		p, e := out.Readback()
		if e != nil {
			t.Fatal(e)
		}
		energy := 0.0
		for j := 0; j < len(p); j += 4 {
			if math.IsNaN(float64(p[j])) || math.IsInf(float64(p[j]), 0) {
				t.Fatal("nonfinite hardware-frame mapping")
			}
			energy += float64(p[j])
		}
		if energy < 100 {
			t.Fatal("hardware frame rendered black")
		}
	}
	t.Logf("decoded hardware metadata=%+v", decoder.Metadata())
	auto, e := media.OpenWithOptions(clip, media.OpenOptions{HardwareDevice: hardware})
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, auto)
	autoFrame, e := auto.Next()
	if e != nil {
		closeTestDecoder(d, auto)
		t.Fatal(e)
	}
	defer closeTestFrame(d, autoFrame)
	if !autoFrame.Metadata().Hardware || auto.Metadata().Cadence != media.Progressive {
		t.Fatalf("Auto's idet probe failed to preserve native Vulkan progressive decode: %+v %+v", autoFrame.Metadata(), auto.Metadata())
	}
	if e = d.RenderAVFrame(out, autoFrame.AVFrame(), 0, 0, 320, 192); e != nil {
		t.Fatal(e)
	}
	runtime.KeepAlive(autoFrame)
	closeTestFrame(d, autoFrame)
	closeTestDecoder(d, auto)
	// FFmpeg 9 can accelerate FFV1 through Vulkan compute as well. PNG still
	// has no Vulkan decoder; requested hardware must explicitly fall back.
	fallback, e := media.OpenWithOptions("../../../phase0/clips/t2_checker_1px.png", media.OpenOptions{Mode: media.Passthrough, HardwareDevice: hardware})
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, fallback)
	frame, e := fallback.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, frame)
	if frame.Metadata().Hardware {
		t.Fatal("PNG falsely claimed hardware decode")
	}
	t.Logf("unsupported PNG fallback=%+v", fallback.Metadata())
	closeTestFrame(d, frame)
	closeTestDecoder(d, fallback)
	retained, e := decoder.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, retained)
	if !retained.Metadata().Hardware {
		t.Fatal("retained hardware context changed decode path")
	}
	if e = d.RenderAVFrame(out, retained.AVFrame(), 0, 0, 320, 192); e != nil {
		t.Fatal(e)
	}
	runtime.KeepAlive(retained)
	d.Finish()
	// Prove that a completed hardware frame retains its native owners after
	// both decoder and Go device close. Keep the device's failure observer alive
	// for every submission; decoding after Go Close would lose that observer.
	closeTestDecoder(d, decoder)
	closeTestTexture(d, out)
	closeTestDevice(d)
	closeTestFrame(d, retained)
}

func TestRealHEVCAndH264SharedHardwareColor(t *testing.T) {
	d := device(t)
	hardware := d.HardwareDevice()
	if hardware == nil {
		t.Fatal(d.HardwareReason())
	}
	const w, h = 320, 180
	out := texture(t, d, w, h, 16)
	for _, file := range []string{"../../../testclips/real/film-hd-underwater-dark.mkv", "../../../testclips/real/dvd-upscale-interior-faces.mkv"} {
		if d.Failed() {
			t.Fatal("previous hardware subtest failed GPU validation; stop before another decoder")
		}
		t.Run(filepath.Base(file), func(t *testing.T) {
			if _, e := os.Stat(file); os.IsNotExist(e) {
				t.Skip("needs a local 10-bit HD HEVC film clip or 8-bit H.264 DVD-upscale clip; see testclips/MANIFEST.md")
			}
			hw, e := media.OpenWithOptions(file, media.OpenOptions{Mode: media.Passthrough, HardwareDevice: hardware})
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestDecoder(d, hw)
			hf, e := hw.Next()
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestFrame(d, hf)
			if hw.Metadata().Codec == "hevc" {
				if hf.Metadata().Hardware || !hw.Metadata().HardwareRequested || !strings.Contains(hw.Metadata().NativeUnavailableReason, "07239") {
					t.Fatalf("HEVC validation gate missing: %+v", hw.Metadata())
				}
			} else if !hf.Metadata().Hardware {
				t.Fatalf("real decoder rejected shared Vulkan: %+v", hw.Metadata())
			}
			if e = d.RenderAVFrame(out, hf.AVFrame(), 0, 0, w, h); e != nil {
				t.Fatal(e)
			}
			runtime.KeepAlive(hf)
			hp, e := out.Readback()
			if e != nil {
				t.Fatal(e)
			}
			sw, e := media.OpenWithOptions(file, media.OpenOptions{Mode: media.Passthrough})
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestDecoder(d, sw)
			sf, e := sw.Next()
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestFrame(d, sf)
			if e = d.RenderAVFrame(out, sf.AVFrame(), 0, 0, w, h); e != nil {
				t.Fatal(e)
			}
			runtime.KeepAlive(sf)
			sp, e := out.Readback()
			if e != nil {
				t.Fatal(e)
			}
			max, sum, count := 0.0, 0.0, 0
			for y := 4; y < h-4; y += 4 {
				for x := 4; x < w-4; x += 4 {
					i := (y*w + x) * 4
					a := lab2020([3]float64{float64(hp[i]), float64(hp[i+1]), float64(hp[i+2])})
					b := lab2020([3]float64{float64(sp[i]), float64(sp[i+1]), float64(sp[i+2])})
					de := math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
					max = math.Max(max, de)
					sum += de
					count++
				}
			}
			t.Logf("codec=%s actual_decode_path=%s native_Vulkan_vs_software_DeltaE76_max=%g mean=%g", hw.Metadata().Codec, hw.Metadata().DecodePath, max, sum/float64(count))
			if max > .2 {
				t.Fatal("hardware/software colour mismatch", max)
			}
		})
	}
}
