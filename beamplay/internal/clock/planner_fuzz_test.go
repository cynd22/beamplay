package clock

import (
	"math"
	"testing"
)

// Every accepted beam plan must have a valid cadence, finite rates and speed
// within the allowed tolerance.
func FuzzPlannerSafety(f *testing.F) {
	f.Add(uint64(24000), uint64(1001), 240.0, 240.0, 0.0)
	f.Add(uint64(1), uint64(1), math.MaxFloat64, 240.0, 96.0)
	f.Fuzz(func(t *testing.T, n, d uint64, measured, nominal, target float64) {
		if d == 0 {
			return
		}
		p, err := Plan(New(n, d), measured, nominal, target)
		if err != nil || !p.Beam {
			return
		}
		if !p.FPH.Valid() || p.FPH.Float64() < 2 || p.FPH.Den > 5 || p.Flashes < 1 || math.IsNaN(p.Speed) || math.IsInf(p.Speed, 0) || math.Abs(p.Speed-1) > SpeedTolerance || math.IsNaN(p.CRTHz) || math.IsInf(p.CRTHz, 0) {
			t.Fatalf("invalid beam plan: %+v", p)
		}
	})
}
