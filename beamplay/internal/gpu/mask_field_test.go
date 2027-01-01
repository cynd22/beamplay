package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func grilleCPU(x int, picture beamref.RGB, size, strength, cut float64) beamref.RGB {
	mask := beamref.RGB{1, 0, 1}
	if math.Mod(math.Floor(float64(x)/size), 2) >= 1 {
		mask = beamref.RGB{0, 1, 0}
	}
	b := math.Min(1, math.Max(0, math.Max(picture[0], math.Max(picture[1], picture[2]))))
	var out beamref.RGB
	for c := range out {
		lo := 1 + (mask[c]-1)*cut
		hi := 1 + (mask[c]-1)*strength
		out[c] = math.Min(1, math.Max(0, lo+(hi-lo)*b))
	}
	return out
}

// With the beam on, the mask strength must follow the displayed field
// (tex1), not the newest field (tex0), which never emits at whole fph.
func TestMaskFollowsDisplayedField(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 16, 64
	next, shown := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	next.Clear(1, 1, 1, 1)
	shown.Clear(.2, .2, .2, 1)
	cur, prev := beamref.RGB{1, 1, 1}, beamref.RGB{.2, .2, .2}
	r := clock.New(2, 1)
	p := RefreshParameters{FPH: 2, Gain: 1, Beam: true, Mask: true, MaskSize: 2, MaskStrength: .3, MaskCut: 1.1}
	for m := uint64(0); m < 2; m++ {
		p.Phase = float32(clock.Phase(m, r))
		if err := d.Refresh(out, next, shown, shown, p); err != nil {
			t.Fatal(err)
		}
		pixels, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < h; y++ {
			light := beamref.Emit(beamref.History{cur, prev, prev}, clock.Phase(m, r), (float64(y)+.5)/h, 2, 1)
			for x := 0; x < w; x++ {
				g := grilleCPU(x, prev, 2, .3, 1.1)
				for c := 0; c < 3; c++ {
					want := light[c] * g[c]
					if got := float64(pixels[(y*w+x)*4+c]); math.Abs(got-want) > 4e-6 {
						t.Fatalf("MSC %d px %d,%d ch %d GPU %g want %g (mask from displayed field)", m, x, y, c, got, want)
					}
				}
			}
		}
	}
}

func TestOffscreenUnlitHistoryCannotChangeDisplayedGrille(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 4, 4
	dark := texture(t, d, w, h, 32)
	bright := texture(t, d, w, h, 32)
	emitting := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	dark.Clear(0, 0, 0, 1)
	bright.Clear(1, 1, 1, 1)
	emitting.Clear(.5, .5, .5, 1)
	p := RefreshParameters{FPH: 2, Gain: 1, Beam: true, Mask: true, MaskSize: 2, MaskStrength: .5, MaskCut: .9}
	for _, decay := range []float32{0, .25} {
		p.PhosphorDecay = decay
		history := beamref.History{{}, {}, {.5, .5, .5}}
		want := .3 * beamref.EmitPhosphor(history, 0, .875, 2, 1, float64(decay))[1]
		for _, balance := range []float32{0, .5} {
			p.FlashBalance = balance
			for i, unlit := range []*Texture{dark, bright} {
				if err := d.Refresh(out, dark, unlit, emitting, p); err != nil {
					t.Fatal(err)
				}
				pixels, err := out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				// Only the oldest field reaches the bottom-left pixel at phase zero.
				got := float64(pixels[(h-1)*w*4+1])
				if math.IsNaN(got) || math.Abs(got-want) > 4e-6 {
					t.Fatalf("decay %g balance %g unlit field %d: green %g want %g", decay, balance, i, got, want)
				}
			}
		}
	}
}
