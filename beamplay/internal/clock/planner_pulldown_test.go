package clock

import (
	"math"
	"testing"
)

func TestPlanPulldown(t *testing.T) {
	p, err := PlanPulldown(72, 239.998, 239.998)
	if err != nil || p.FPH != New(10, 3) || p.Flashes != 0 || p.Speed != 1 || !p.Beam || math.Abs(p.CRTHz-71.9994) > .01 {
		t.Fatalf("72 Hz pulldown: %+v %v", p, err)
	}
	if _, err := PlanPulldown(130, 239.998, 239.998); err == nil {
		t.Fatal("above half the panel rate accepted")
	}
}
