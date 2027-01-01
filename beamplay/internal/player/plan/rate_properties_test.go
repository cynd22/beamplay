package plan

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"math"
	"testing"
)

// Extreme source rates must produce a safe beam cadence or an explained beam-
// off plan at normal speed.
func checkPlanOracle(t testing.TB, num, den uint32) {
	t.Helper()
	if num == 0 || den == 0 || num > math.MaxInt32 || den > math.MaxInt32 {
		return
	}
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.FPHSlew = 240, 400, 270, 0
	m := Metadata{Width: 640, Height: 480, SAR: Rate{1, 1}, FrameRate: Rate{int64(num), int64(den)}}
	v, err := BuildVariant(c, m, 1280, 720)
	if err != nil {
		t.Fatal(err)
	}
	p := v.Plan
	if !p.Beam {
		if p.Speed != 1 || p.Reason == "" {
			t.Fatalf("invalid beam-off plan: %+v", p)
		}
		return
	}
	if !v.FPH.Valid() || v.FPH.Float64() < 2 || v.FPH.Den > 5 || p.Flashes < 1 || p.Flashes > 1024 ||
		math.IsNaN(p.Speed) || math.Abs(p.Speed-1) > clock.SpeedTolerance {
		t.Fatalf("invalid plan for %d/%d: %+v", num, den, p)
	}
	if want := m.FrameRate.Float64() * p.Speed * float64(p.Flashes); math.Abs(p.CRTHz-want) > 1e-12*math.Max(1, want) {
		t.Fatalf("source/speed/flashes give %g Hz, plan gives %g", want, p.CRTHz)
	}
}

// The composed picture plan handles extreme positive source rates with either
// a safe cadence obeying source × speed × flashes, or explained beam-off at
// speed 1.
func TestPlanExtremeRationalRates(t *testing.T) {
	for _, r := range [][2]uint32{{1, math.MaxInt32}, {math.MaxInt32, 1}, {math.MaxInt32 - 1, math.MaxInt32},
		{24000, 1001}, {30000, 1001}, {24, 1}, {1, 86400}, {1, 1}, {120, 1}, {1001, 100000000}} {
		checkPlanOracle(t, r[0], r[1])
	}
}

// The composed picture plan handles extreme positive source rates with either
// a safe cadence obeying source × speed × flashes, or explained beam-off at
// speed 1.
func FuzzPlanRationalRates(f *testing.F) {
	for _, r := range [][2]uint32{{1, math.MaxInt32}, {math.MaxInt32, 1}, {24000, 1001}, {1, 86400}} {
		f.Add(r[0], r[1])
	}
	f.Fuzz(func(t *testing.T, num, den uint32) { checkPlanOracle(t, num, den) })
}
