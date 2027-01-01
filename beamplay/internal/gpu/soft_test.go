package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// The softened GPU window must match beamref.EmitSoft and conserve energy.
func TestOffscreenSoftSeamMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 512
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	colour := beamref.RGB{.004, .05, .5}
	in.Clear(float32(colour[0]), float32(colour[1]), float32(colour[2]), 1)
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(10, 3)} {
		for _, soften := range []float64{.1, .5} {
			var energy [h][3]float64
			p := RefreshParameters{FPH: float32(r.Float64()), Gain: 1, Beam: true, SeamSoften: float32(soften)}
			cycles := r.Num
			if cycles > 40 {
				cycles = 40 // slewed ratios: check parity only over a prefix
			}
			for m := uint64(0); m < cycles; m++ {
				p.Phase = float32(clock.Phase(m, r))
				if e := d.Refresh(out, in, in, in, p); e != nil {
					t.Fatal(e)
				}
				pixels, e := out.Readback()
				if e != nil {
					t.Fatal(e)
				}
				for y := 0; y < h; y++ {
					want := beamref.EmitSoft(beamref.History{colour, colour, colour}, clock.Phase(m, r), (float64(y)+.5)/h, r.Float64(), 1, soften)
					for ch := 0; ch < 3; ch++ {
						got := float64(pixels[(y*w)*4+ch])
						energy[y][ch] += got
						if math.Abs(got-want[ch]) > 4e-6 {
							t.Fatalf("fph %s soften %v MSC %d row %d ch %d GPU %.9g CPU %.9g", r, soften, m, y, ch, got, want[ch])
						}
					}
				}
			}
			if cycles == r.Num {
				for y := 0; y < h; y++ {
					for ch, b := range colour {
						want := math.Min(b*r.Float64(), r.Float64()) * float64(r.Den)
						if math.Abs(energy[y][ch]-want) > 2e-5 {
							t.Fatalf("conservation fph %s soften %v row %d ch %d got %g want %g", r, soften, y, ch, energy[y][ch], want)
						}
					}
				}
			}
		}
	}
}

func TestOffscreenMinFlashMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 512
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	colour := beamref.RGB{.004, .05, .7}
	in.Clear(float32(colour[0]), float32(colour[1]), float32(colour[2]), 1)
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(10, 3)} {
		for _, c := range []struct{ soften, minFlash float64 }{{0, .5}, {0, 1}, {.25, 1}} {
			p := RefreshParameters{FPH: float32(r.Float64()), Gain: 1, Beam: true, SeamSoften: float32(c.soften), MinFlash: float32(c.minFlash)}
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
					want := beamref.EmitShaped(beamref.History{colour, colour, colour}, clock.Phase(m, r), (float64(y)+.5)/h, r.Float64(), 1, c.soften, c.minFlash)
					for ch := 0; ch < 3; ch++ {
						if got := float64(pixels[(y*w)*4+ch]); math.Abs(got-want[ch]) > 4e-6 {
							t.Fatalf("fph %s %+v MSC %d row %d ch %d GPU %.9g CPU %.9g", r, c, m, y, ch, got, want[ch])
						}
					}
				}
			}
		}
	}
}

func TestOffscreenPhosphorDecayMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 512
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	colour := beamref.RGB{.004, .2, .9}
	in.Clear(float32(colour[0]), float32(colour[1]), float32(colour[2]), 1)
	for _, r := range []clock.Rational{clock.New(5, 2), clock.New(2, 1)} {
		for _, tau := range []float64{.1, .4} {
			p := RefreshParameters{FPH: float32(r.Float64()), Gain: 1, Beam: true, PhosphorDecay: float32(tau)}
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
					want := beamref.EmitPhosphor(beamref.History{colour, colour, colour}, clock.Phase(m, r), (float64(y)+.5)/h, r.Float64(), 1, tau)
					for ch := 0; ch < 3; ch++ {
						if got := float64(pixels[(y*w)*4+ch]); math.Abs(got-want[ch]) > 1e-5 {
							t.Fatalf("fph %s tau %v MSC %d row %d ch %d GPU %.9g CPU %.9g", r, tau, m, y, ch, got, want[ch])
						}
					}
				}
			}
		}
	}
}

// Distinct history fields exercise their order and individual photon budgets
// at the suggested shaders' tau, including gain below one and slewed cadence.
func TestOffscreenPhosphorDecayDistinctFieldsMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 512
	colours := beamref.History{{.9, .03, .3}, {.2, .95, .004}, {.004, .5, 1}}
	var in [3]*Texture
	for i := range in {
		in[i] = texture(t, d, w, h, 32)
		in[i].Clear(float32(colours[i][0]), float32(colours[i][1]), float32(colours[i][2]), 1)
	}
	out := texture(t, d, w, h, 32)
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(5, 2), clock.New(12, 5)} {
		t.Run(r.String(), func(t *testing.T) {
			// Zero also checks that the reference's decay-off fallback matches.
			for _, tau := range []float64{0, .25} {
				const gain = .85
				p := RefreshParameters{FPH: float32(r.Float64()), Gain: gain, Beam: true, PhosphorDecay: float32(tau)}
				n := r.Num
				if n > 60 {
					n = 60 // check a prefix of the long slewed cadence
				}
				for m := uint64(0); m < n; m++ {
					p.Phase = float32(clock.Phase(m, r))
					if err := d.Refresh(out, in[0], in[1], in[2], p); err != nil {
						t.Fatal(err)
					}
					pixels, err := out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					for y := 0; y < h; y++ {
						want := beamref.EmitPhosphor(colours, clock.Phase(m, r), (float64(y)+.5)/h, r.Float64(), gain, tau)
						for ch := 0; ch < 3; ch++ {
							if got := float64(pixels[(y*w)*4+ch]); math.Abs(got-want[ch]) > 1e-5 {
								t.Fatalf("fph %s gain %g tau %g MSC %d row %d ch %d GPU %.9g CPU %.9g", r, gain, tau, m, y, ch, got, want[ch])
							}
						}
					}
				}
			}
		})
	}
}

func TestOffscreenBlackLiftAddsSteadyNits(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 8, 8
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	in.Clear(0, .1, 0, 1)
	for _, lift := range []float32{0, 0.5, 3} {
		p := RefreshParameters{FPH: 4, Gain: 1, SlotNits: 200, PeakNits: 400, ReferenceNits: 270, AbsolutePQ: true, Encode: true, BlackLift: lift}
		if err := d.Refresh(out, in, in, in, p); err != nil {
			t.Fatal(err)
		}
		pixels, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for ch, nits := range []float64{float64(lift), 20 + float64(lift), float64(lift)} {
			want, _ := budget.Encode(nits, 270, budget.PQAbsolute)
			if got := float64(pixels[ch]); math.Abs(got-want) > 2e-4 {
				t.Fatalf("lift %v ch %d code %g want %g", lift, ch, got, want)
			}
		}
	}
}

// Black lift stays inside the picture frame: bars are true black on OLED.
func TestOffscreenBlackLiftOnlyInsidePicture(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 8, 8
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	in.Clear(0, 0, 0, 1)
	p := RefreshParameters{FPH: 4, Gain: 1, SlotNits: 200, PeakNits: 400, ReferenceNits: 270, AbsolutePQ: true, Encode: true, BlackLift: 1, Picture: [4]float32{2, 0, 6, 8}}
	if err := d.Refresh(out, in, in, in, p); err != nil {
		t.Fatal(err)
	}
	pixels, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	lifted, _ := budget.Encode(1, 270, budget.PQAbsolute)
	for x := 0; x < w; x++ {
		got := float64(pixels[4*x])
		want := 0.0
		if x >= 2 && x < 6 {
			want = lifted
		}
		if math.Abs(got-want) > 2e-4 {
			t.Fatalf("x=%d code %g want %g", x, got, want)
		}
	}
}
