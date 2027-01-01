package clock

import (
	"math"
	"testing"
)

// 72 Hz flicker is visible at about 247 nits on the test panel. A target
// CRT rate must reach the exact 96/120 Hz film cadences on a 240 Hz panel.
func TestPlannerHonoursCRTTargetForFilm(t *testing.T) {
	cases := []struct {
		target  float64
		fph     Rational
		flashes int
	}{
		{0, New(5, 2), 4},
		{72, New(10, 3), 3},
		{96, New(5, 2), 4},
		{120, New(2, 1), 5},
		{200, New(2, 1), 5}, // above the fph>=2 limit: nearest legal cadence
	}
	for _, measured := range []float64{240, 239.995} {
		for _, c := range cases {
			p, err := Plan(New(24000, 1001), measured, 240, c.target)
			if err != nil || !p.Beam {
				t.Fatalf("target %v: %+v %v", c.target, p, err)
			}
			if p.FPH != c.fph || p.Flashes != c.flashes {
				t.Fatalf("measured %v target %v: fph %s flashes %d, want %s/%d", measured, c.target, p.FPH, p.Flashes, c.fph, c.flashes)
			}
			if crt := measured / p.FPH.Float64(); math.Abs(p.CRTHz-crt) > 1e-9 || math.Abs(p.Speed-1) > 0.005 {
				t.Fatalf("target %v: inconsistent plan %+v", c.target, p)
			}
		}
	}
}
