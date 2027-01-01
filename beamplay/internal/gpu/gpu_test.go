package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"os"
	"runtime"
	"testing"
)

func device(t *testing.T) *Device {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: os.Getenv("BEAMPLAY_VULKAN_VALIDATION") == "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(d) })
	t.Logf("headless device=%s", d.Name())
	return d
}
func texture(t *testing.T, d *Device, w, h, bits int) *Texture {
	t.Helper()
	x, e := d.NewTexture(w, h, bits)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { closeTestTexture(d, x) })
	return x
}

func TestOffscreenBeamCPUConservation4K(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 3840, 2160
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	in.Clear(.1, .5, 1, 1)
	var energy [h][3]float64
	for _, r := range []clock.Rational{clock.New(4, 1), clock.New(10, 3), clock.New(24, 5)} {
		energy = [h][3]float64{}
		p := RefreshParameters{FPH: float32(r.Float64()), Gain: .7, Beam: true}
		for m := uint64(0); m < r.Num; m++ {
			p.Phase = float32(clock.Phase(m, r))
			if e := d.Refresh(out, in, in, in, p); e != nil {
				t.Fatal(e)
			}
			pixels, e := out.Readback()
			if e != nil {
				t.Fatal(e)
			}
			for y := 0; y < h; y++ {
				want := beamref.Emit(beamref.History{{.1, .5, 1}, {.1, .5, 1}, {.1, .5, 1}}, clock.Phase(m, r), (float64(y)+.5)/h, r.Float64(), .7)
				for ch := 0; ch < 3; ch++ {
					got := float64(pixels[(y*w)*4+ch])
					energy[y][ch] += got
					if math.Abs(got-want[ch]) > 4e-6 {
						t.Fatalf("ratio%s MSC%d line%d ch%d got%.9g want%.9g", r, m, y, ch, got, want[ch])
					}
				}
			}
			d.Finish()
			if ns := d.GPUTimeNS(); ns > 0 {
				t.Logf("fph=%s msc=%d gpu_ns=%d", r, m, ns)
			}
		}
		for y := 0; y < h; y++ {
			for ch, b := range []float64{.1, .5, 1} {
				want := math.Min(b*r.Float64()*.7, r.Float64()) * float64(r.Den)
				if math.Abs(energy[y][ch]-want) > 2e-5 {
					t.Fatalf("conservation ratio%s row%d ch%d got%g want%g", r, y, ch, energy[y][ch], want)
				}
			}
		}
	}
}

func TestRefreshNoGoAllocationsAndMaskLock(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := device(t)
	in := texture(t, d, 16, 8, 32)
	out := texture(t, d, 16, 8, 32)
	in.Clear(.5, .5, .5, 1)
	p := RefreshParameters{FPH: 4, Gain: .7, Mask: true, MaskSize: 2, MaskStrength: .3, MaskCut: 1.1}
	if e := d.Refresh(out, in, in, in, p); e != nil {
		t.Fatal(e)
	}
	d.Finish()
	if n := testing.AllocsPerRun(30, func() {
		if e := d.Refresh(out, in, in, in, p); e != nil {
			panic(e)
		}
	}); n != 0 {
		t.Fatalf("refresh allocates %g Go objects", n)
	}
	got, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			for ch := 0; ch < 3; ch++ {
				keep := (x/2)%2 == 0 && ch != 1 || (x/2)%2 == 1 && ch == 1
				factor := .3
				if keep {
					factor = 1
				}
				want := .5 * .7 * factor
				if math.Abs(float64(got[(y*16+x)*4+ch])-want) > 1e-6 {
					t.Fatalf("mask coordinate x%d y%d ch%d", x, y, ch)
				}
			}
		}
	}
}

func TestFP16LinearUnclampedReadback(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	out := texture(t, d, 4, 4, 16)
	out.Clear(-.125, 2, .03125, 1)
	p, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < len(p); i += 4 {
		if p[i] != -.125 || p[i+1] != 2 || p[i+2] != .03125 {
			t.Fatal("fp16 field image clipped", p[i:i+4])
		}
	}
}
