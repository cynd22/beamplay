package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAVFrameSMPTEColorAgainstFFmpegLibplacebo(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 256, 144
	dir := t.TempDir()
	clip := filepath.Join(dir, "bars.mkv")
	reference := filepath.Join(dir, "reference.gbrpf32le")
	command := func(args ...string) {
		t.Helper()
		c := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
		if output, e := c.CombinedOutput(); e != nil {
			t.Fatalf("FFmpeg reference command: %v %s", e, output)
		}
	}
	command("-f", "lavfi", "-i", "smptebars=size=256x144:rate=1", "-vf", "setparams=range=limited:color_primaries=bt709:color_trc=bt709:colorspace=bt709", "-frames:v", "1", "-c:v", "ffv1", clip)
	// FFmpeg 9 libplacebo accepts software input itself; hwupload is unnecessary.
	command("-i", clip, "-vf", "libplacebo=format=gbrpf32le:colorspace=gbr:color_primaries=bt2020:color_trc=linear:range=full:dithering=-1", "-frames:v", "1", "-f", "rawvideo", reference)
	decoder, e := media.Open(clip)
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, decoder)
	frame, e := decoder.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, frame)
	out := texture(t, d, w, h, 16)
	if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, w, h); e != nil {
		t.Fatal(e)
	}
	runtime.KeepAlive(frame)
	actual, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(reference)
	if e != nil {
		t.Fatal(e)
	}
	n := w * h
	if len(raw) != n*12 {
		t.Fatal("wrong reference length", len(raw))
	}
	maxDE, sumDE, count := 0.0, 0.0, 0
	for y := 8; y < h-8; y += 8 {
		for x := 8; x < w-8; x += 8 {
			i := y*w + x
			want := [3]float64{float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(2*n+i)*4:]))), float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))), float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(n+i)*4:])))}
			got := [3]float64{float64(actual[i*4]), float64(actual[i*4+1]), float64(actual[i*4+2])}
			a, b := lab2020(got), lab2020(want)
			de := math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
			if de > maxDE {
				maxDE = de
				if de > .12 {
					t.Logf("max x%d y%d got%v want%v", x, y, got, want)
				}
			}
			sumDE += de
			count++
		}
	}
	t.Logf("SMPTE bars independent FFmpeg libplacebo DeltaE76 max=%.6f mean=%.6f samples=%d", maxDE, sumDE/float64(count), count)
	if maxDE > .12 {
		t.Fatalf("SMPTE colour mismatch DeltaE76 %.6f exceeds .12", maxDE)
	}
	if e = d.LoadGuest("//!HOOK MAIN\n//!BIND HOOKED\nvec4 hook(){return HOOKED_tex(HOOKED_pos)*0.5;}\n"); e != nil {
		t.Fatal(e)
	}
	if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, w, h); e != nil {
		t.Fatal(e)
	}
	withHook, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	diff := 0.0
	for i := range actual {
		diff += math.Abs(float64(actual[i] - withHook[i]))
	}
	if diff < 1 {
		t.Fatal("hook silently skipped", diff)
	}
	if e = d.LoadGuest("//!HOOK MAIN\n//!BIND HOOKED\n//!WHEN 0\nvec4 hook(){return HOOKED_tex(HOOKED_pos);}\n"); e != nil {
		t.Fatal(e)
	}
	if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, w, h); e == nil {
		t.Fatal("inactive hook set did not fail loudly")
	}
}

func lab2020(c [3]float64) [3]float64 {
	xyz := [3]float64{.6369580483*c[0] + .1446169036*c[1] + .1688809752*c[2], .262700212*c[0] + .6779980715*c[1] + .0593017165*c[2], .028072693*c[1] + 1.0609850577*c[2]}
	f := func(v float64) float64 {
		if v > 216.0/24389 {
			return math.Cbrt(v)
		}
		return (24389.0/27*v + 16) / 116
	}
	x, y, z := f(xyz[0]/.95047), f(xyz[1]), f(xyz[2]/1.08883)
	return [3]float64{116*y - 16, 500 * (x - y), 200 * (y - z)}
}
