package clock

import (
	"math"
	"testing"
)

// The requested VFR tube rate is exactly on the permitted grid: panel / (5/2).
// Original timestamps require no speed adjustment or integer-Hz source rounding.
func TestVFRFractionalExactGrid(t *testing.T) {
	const panel = 241.25
	const target = 96.5
	p, err := PlanVFR([]Rational{New(24, 1), New(30, 1)}, panel, panel, target)
	if err != nil || !p.Beam || p.FPH != New(5, 2) || p.Speed != 1 || math.Abs(p.CRTHz-target) > 1e-12 {
		t.Fatalf("exact permitted VFR grid %.1f/(5/2)=%.1f rejected: plan=%+v err=%v", panel, target, p, err)
	}
}
