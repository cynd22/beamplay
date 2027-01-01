package beamref

import (
	"beamplay/internal/clock"
	"math"
	"testing"
)

func TestMinFlashConservesEnergyAndLeavesBrightPixels(t *testing.T) {
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(5, 2), clock.New(10, 3)} {
		for _, minFlash := range []float64{.25, .5, 1, 2} {
			for _, b := range []float64{.002, .05, .21, .5, 1} {
				h := History{{b, b, b}, {b, b, b}, {b, b, b}}
				for y := 0.0005; y < 1; y += 0.0371 {
					sum := 0.0
					for m := uint64(0); m < r.Num; m++ {
						e := EmitShaped(h, clock.Phase(m, r), y, r.Float64(), 1, 0, minFlash)[0]
						if e < -1e-12 || e > 1+1e-9 {
							t.Fatalf("emission %g outside one slot", e)
						}
						if PhotonBudget(b, r.Float64(), 1) >= minFlash && e != Emit(h, clock.Phase(m, r), y, r.Float64(), 1)[0] {
							t.Fatalf("fph %s b %v min %v: bright pixel changed", r, b, minFlash)
						}
						sum += e
					}
					if want := PhotonBudget(b, r.Float64(), 1) * float64(r.Den); math.Abs(sum-want) > 1e-9 {
						t.Fatalf("fph %s min %v b %v: cycle light %g want %g", r, minFlash, b, sum, want)
					}
				}
			}
		}
	}
}

// Dark pixels: the per-row change in how light splits between the two
// refreshes at the fph-2 centre seam must become as gentle as a pixel whose
// natural flash is minFlash long.
func TestMinFlashWidensDarkSeam(t *testing.T) {
	const H = 1958
	jump := func(b, minFlash float64) float64 {
		h := History{{b, b, b}, {b, b, b}, {b, b, b}}
		share := func(y int) float64 {
			tube := (float64(y) + .5) / H
			r0 := EmitShaped(h, 0, tube, 2, 1, 0, minFlash)[0]
			r1 := EmitShaped(h, .5, tube, 2, 1, 0, minFlash)[0]
			return r0 / (r0 + r1)
		}
		m := 0.0
		for y := H/2 - 300; y < H/2+300; y++ {
			m = math.Max(m, math.Abs(share(y+1)-share(y)))
		}
		return m
	}
	for _, b := range []float64{.002, .02} {
		hard, shaped, reference := jump(b, 0), jump(b, 1), jump(.5, 0)
		t.Logf("b %.3f: per-row split change hard %.4f min-flash-1 %.4f (b=0.5 natural %.4f)", b, hard, shaped, reference)
		if math.Abs(shaped-reference) > 1e-9 || shaped > hard/5 {
			t.Fatalf("b %v: shaped %.4f, want natural-length behaviour %.4f", b, shaped, reference)
		}
	}
}
