package clock

import (
	"math"
	"testing"
)

// TIMING.md says a measured rate slightly below nominal changes speed,
// rather than the ratio. 120p at 240 Hz has a legal one-flash fph=2 plan.
func TestHalfPanelMeasuredRate(t *testing.T) {
	wantSpeed := 239.998 / 240
	for _, nominal := range []float64{240, 239.998} {
		p, err := Plan(New(120, 1), 239.998, nominal, 0)
		if err != nil || !p.Beam || p.FPH != New(2, 1) || p.Flashes != 1 || math.Abs(p.Speed-wantSpeed) > 1e-12 {
			t.Errorf("nominal=%g: legal fph=2 at speed %.12f rejected: plan=%+v err=%v", nominal, wantSpeed, p, err)
		}
	}
}
