package beamref

import (
	"beamplay/internal/budget"
	"math"
	"testing"
)

func TestOutputReferencePhysicalAndIntegerCeilings(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		for _, peak := range []float64{100, 400, 1000} {
			o := Output{Peak: peak, Reference: 270, Absolute: absolute, Dither: true, Seed: 17}
			cap := o.Ceiling10()
			if budget.PQDecode(float64(cap)/1023)/o.scale() > .95*peak || budget.PQDecode(float64(cap+1)/1023)/o.scale() <= .95*peak {
				t.Fatalf("ceiling %d is not the last safe code: %+v", cap, o)
			}
			for x, nits := range []float64{-1, 0, 1e-6, .2, 100, .95 * peak, peak, math.NaN(), math.Inf(-1), math.Inf(1)} {
				code := o.Code(nits, x, 3)
				if math.IsNaN(code) || code < 0 || budget.PQDecode(code)/o.scale() > .95*peak || budget.PQDecode(math.Round(code*1023)/1023)/o.scale() > .95*peak {
					t.Fatalf("unsafe code %g for input %g calibration %+v", code, nits, o)
				}
			}
		}
	}
}

func TestOutputReferenceDitherAndLift(t *testing.T) {
	if Dither(0, 0, 0) != -.5/1023 {
		t.Fatal("zero hash must be negative half a code")
	}
	for seed := uint32(0); seed < 32; seed++ {
		for y := range 8 {
			for x := range 8 {
				v := Dither(x, y, seed)
				if math.Abs(v) > .5/1023 || v != Dither(x, y, seed+65536) {
					t.Fatal("dither range or 16-bit seed contract violated")
				}
			}
		}
	}
	masked := RGB{0, .25, .5}
	if got := PictureLight(masked, 16, .25, true); got != (RGB{.25, 4.25, 8.25}) {
		t.Fatal("lift should be independent of mask transmission", got)
	}
	if got := PictureLight(masked, 16, .25, false); got != (RGB{}) {
		t.Fatal("bars should emit no light", got)
	}
}

func TestHaloReferenceFlashEnergy(t *testing.T) {
	for _, energy := range []float64{.001, .125, 1, 2.5} {
		for _, decay := range []float64{0, .05, .25, .5} {
			for _, minFlash := range []float64{0, 1.5} {
				for _, soften := range []float64{0, .5} {
					sum := 0.0
					for window := -4; window < 24; window++ {
						v := flashFraction(.375, energy, float64(window), soften, minFlash, decay, 2.5)
						if v < -1e-14 || v > 1+1e-14 {
							t.Fatalf("refresh light %g outside [0,1]", v)
						}
						sum += v
					}
					if math.Abs(sum-energy) > 1e-12 {
						t.Fatalf("flash energy %.10g, want %g (decay %g min %g soften %g)", sum, energy, decay, minFlash, soften)
					}
				}
			}
		}
	}
	// A dim pulse shorter than tau is a pure exponential of total energy e.
	if got, want := flashFraction(0, .125, 0, 0, 0, .25, 3), .125*(1-math.Exp(-4)); math.Abs(got-want) > 1e-14 {
		t.Fatalf("dim exponential %g, want %g", got, want)
	}
}

func TestHaloReferenceKnownHistoryAndMask(t *testing.T) {
	fields := [3]HaloField{{}, {Light: RGB{.5, .25, 0}, SourceEnergy: .25}, {}}
	h := Halo{Reserve: 4, Shape: 1, Peak: 8, FPH: 3, Gain: 1, Beam: true}
	// The previous field starts at this row now. Its weighted level is .5,
	// so it flashes for 1.5 refreshes at height {4,2,0} nits.
	for i, want := range []RGB{{4, 2, 0}, {2, 1, 0}, {0, 0, 0}} {
		h.Phase = float64(i) / 3
		if got := h.Light(fields, 0); got != want {
			t.Fatalf("refresh %d: %v, want %v", i, got, want)
		}
	}
	// An equal area of open/closed grille preserves each channel's mean.
	for _, mean := range []float64{.5, 1.0 / 3, .25} {
		for _, strength := range []float64{0, .5, 1} {
			for _, share := range []float64{0, .4, 1} {
				open := MaskHalo(RGB{2, 2, 2}, RGB{1, 1, 1}, mean, strength, share, 0)
				closed := MaskHalo(RGB{2, 2, 2}, RGB{}, mean, strength, share, 0)
				if math.Abs(mean*open[0]+(1-mean)*closed[0]-2) > 1e-14 {
					t.Fatal("mask weighting changed mean light")
				}
			}
		}
	}
	if got := MaskHalo(RGB{8, 1, 1}, RGB{1, 1, 1}, .5, 1, 1, 8); got != (RGB{8, 2, 2}) {
		t.Fatal("peak must cap after mask weighting", got)
	}
}

// Invalid physical light follows the same encoding/dither path as zero light.
func TestOutputNonfiniteBlack(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		for _, dither := range []bool{false, true} {
			for _, peak := range []float64{100, 400, 1000} {
				o := Output{Peak: peak, Reference: 270, Absolute: absolute, Dither: dither, Seed: 17}
				for _, invalid := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
					for x := range 64 {
						got := o.Code(invalid, x, 3)
						if got != o.Code(0, x, 3) {
							t.Fatalf("input %g: code %g, want black", invalid, got)
						}
					}
				}
			}
		}
	}
}
