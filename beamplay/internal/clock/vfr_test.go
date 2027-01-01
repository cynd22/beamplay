package clock

import (
	"math"
	"testing"
)

func TestMixedVFRBroadcast60HzWithoutSpeedResample(t *testing.T) {
	p, e := PlanVFR([]Rational{New(24000, 1001), New(30000, 1001)}, 239.98, 240, 0)
	if e != nil || !p.Beam || p.FPH != New(4, 1) || p.Speed != 1 || p.Flashes != 0 || math.Abs(p.CRTHz-59.995) > 1e-9 {
		t.Fatal(p, e)
	}
}

func TestVFRCRTOverrideKeepsTimestamps(t *testing.T) {
	for _, rates := range [][]Rational{nil, {New(24000, 1001), New(30000, 1001)}} {
		for _, hz := range []float64{96, 100, 120} {
			p, err := PlanVFR(rates, 239.98, 240, hz)
			if err != nil || !p.Beam || p.Speed != 1 || p.Flashes != 0 || math.Abs(p.CRTHz-hz*239.98/240) > 1e-9 || p.FPH.Float64() < 2 || p.FPH.Den > 5 {
				t.Fatalf("rates=%v target=%g: %+v, %v", rates, hz, p, err)
			}
		}
	}
}

func TestVFRCRTOverrideGuards(t *testing.T) {
	for _, hz := range []float64{-1, math.NaN(), math.Inf(1)} {
		if _, err := PlanVFR(nil, 240, 240, hz); err == nil {
			t.Fatalf("accepted CRT rate %g", hz)
		}
	}
	for _, rate := range []Rational{{}, New(121, 1)} {
		p, err := PlanVFR([]Rational{rate}, 240, 240, 96)
		if p.Beam || (rate.Valid() && err != nil) || (!rate.Valid() && err == nil) {
			t.Fatalf("rate=%v: %+v, %v", rate, p, err)
		}
	}
}
