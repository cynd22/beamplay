package clock

import (
	"math"
	"math/big"
	"testing"
)

// Two panel refreshes per tube cycle is legal, including at exactly half
// the panel rate, in constant-rate, variable-rate and pulldown plans.
func TestHalfPanelBoundary(t *testing.T) {
	for _, mode := range []string{"constant", "variable", "pulldown"} {
		t.Run(mode, func(t *testing.T) {
			var p PlanResult
			var err error
			switch mode {
			case "constant":
				p, err = Plan(New(120, 1), 240, 240, 120)
			case "variable":
				p, err = PlanVFR([]Rational{New(120, 1)}, 240, 240, 120)
			case "pulldown":
				p, err = PlanPulldown(120, 240, 240)
			}
			if err != nil || !p.Beam || p.FPH != New(2, 1) || p.CRTHz != 120 || p.Speed != 1 {
				t.Fatalf("half-panel cadence: %+v, %v", p, err)
			}
		})
	}
}

// Neither measured nor nominal clock may be zero.
func TestPlannerRejectsZeroPanelClocks(t *testing.T) {
	for _, rates := range [][2]float64{{0, 240}, {240, 0}} {
		if p, err := Plan(New(24, 1), rates[0], rates[1], 96); err == nil || p.Beam {
			t.Errorf("zero measured/nominal clock %v accepted: %+v, %v", rates, p, err)
		}
	}
}

// Either zero part makes a ratio and its cycle calculation invalid.
func TestRationalValidityRejectsEitherZeroPart(t *testing.T) {
	for _, r := range []Rational{{}, {Num: 1}, {Den: 1}} {
		if r.Valid() {
			t.Errorf("invalid ratio %v accepted", r)
		}
		if _, err := Cycle(1, r); err == nil {
			t.Errorf("cycle accepted invalid ratio %v", r)
		}
	}
}

// A measured clock 0.4% slower still fits the documented +/-0.5% speed
// allowance. A guard narrowed to 0.25% silently removes the beam.
func TestPlannerUsesFullSpeedAllowance(t *testing.T) {
	p, err := Plan(New(24, 1), 239.04, 240, 96)
	if err != nil || !p.Beam || p.FPH != New(5, 2) || p.Flashes != 4 || !(math.Abs(p.Speed-.996) <= 1e-12) {
		t.Fatalf("legal 0.4%% slowdown rejected: %+v, %v", p, err)
	}
}

func TestPlannerCandidateGridUsesNominalClock(t *testing.T) {
	// For this one-frame/s source, 1201/5 is the largest candidate on the
	// nominal grid that still meets the speed limit (240.25 is too slow).
	// It is therefore nearest the requested 0.5 Hz. Building the candidate
	// grid from the measured clock loses it even though it is legal.
	p, err := Plan(New(1, 1), 239.04, 240, .5)
	if err != nil || !p.Beam || p.FPH != New(1201, 5) || p.Flashes != 1 {
		t.Fatalf("nominal candidate grid changed with measurement: %+v, %v", p, err)
	}
}

func TestPlannerDefaultWhen96GridIsUnavailable(t *testing.T) {
	// At 271 Hz no denominator <=5 produces a four-flash 96 Hz cadence
	// inside the speed limit. Of the legal three- and five-flash grids,
	// 271/(15/4) = 72.266... is nearer 96 than 271/(9/4) = 120.444....
	p, err := Plan(New(24, 1), 271, 271, 0)
	if err != nil || !p.Beam || p.FPH != New(15, 4) || p.Flashes != 3 {
		t.Fatalf("nearest legal cadence to film's default 96 Hz: %+v, %v", p, err)
	}
}

func TestPlannerTiePrefersShorterDenominator(t *testing.T) {
	// 72 and 96 are both exactly 12 Hz from the requested 84, and both
	// play at speed 1. Their fph denominators are 3 and 2 respectively.
	for _, source := range []Rational{New(24, 1), New(24000, 1001)} {
		p, err := Plan(source, 240, 240, 84)
		if err != nil || !p.Beam || p.FPH != New(5, 2) || p.Flashes != 4 {
			t.Fatalf("source %s: tied cadences must prefer denominator 2: %+v, %v", source, p, err)
		}
	}
}

func TestPlannerTieKeepsEarlierShorterDenominator(t *testing.T) {
	// 60 and 90 are equally far from 75. The earlier candidate's integer
	// ratio 4 is preferred to 8/3, even when both speed errors are zero.
	p, err := Plan(New(30, 1), 240, 240, 75)
	if err != nil || !p.Beam || p.FPH != New(4, 1) || p.Flashes != 2 {
		t.Fatalf("later candidate displaced the shorter denominator: %+v, %v", p, err)
	}
}

// Nonstandard fractional source rates retain their exact cadence table.
func TestCadenceTablePreservesFractionalSource(t *testing.T) {
	rows := TableCadences(New(47, 2), 240)
	wantHz := []float64{47, 70.5, 94, 117.5}
	wantFPH := []Rational{New(240, 47), New(160, 47), New(120, 47), New(96, 47)}
	if len(rows) != len(wantHz) {
		t.Fatalf("23.5 fps: got %d table rows, want 4", len(rows))
	}
	for i, row := range rows {
		if row.CRTHz != wantHz[i] || row.FPH != wantFPH[i] || row.Flashes != i+2 || row.Speed != 1 {
			t.Errorf("fractional-rate table row %d: %+v", i, row)
		}
	}
}

// Include the table's arithmetic lower endpoint.
func TestCadenceTableIncludes45HzBoundary(t *testing.T) {
	rows := TableCadences(New(45, 1), 240)
	if len(rows) != 2 || rows[0].CRTHz != 45 || rows[0].FPH != New(16, 3) || rows[1].CRTHz != 90 {
		t.Fatalf("45 Hz is included in the arithmetic table: %+v", rows)
	}
}

// Include the 24.1/25.1/30.1 fps default-band endpoints.
func TestPlannerDefaultBandEndpoints(t *testing.T) {
	for _, tc := range []struct {
		source  Rational
		panel   float64
		fph     Rational
		flashes int
	}{
		{New(241, 10), 271.5, New(15, 4), 3},
		{New(251, 10), 300, New(3, 1), 4},
		{New(301, 10), 240, New(2, 1), 4},
	} {
		p, err := Plan(tc.source, tc.panel, tc.panel, 0)
		if err != nil || !p.Beam || p.FPH != tc.fph || p.Flashes != tc.flashes {
			t.Errorf("default band includes %s fps: %+v, %v", tc.source, p, err)
		}
	}
}

// 0.999 fps maps to nominal 1 fps.
func TestNominalSourceCanRoundUpToOne(t *testing.T) {
	if got := nominalSource(New(999, 1000)); got != New(1, 1) {
		t.Fatalf("0.999 fps should use nominal 1 fps: %s", got)
	}
}

func TestPlannerIncludesIntegerPrecisionBoundary(t *testing.T) {
	// The nominal one-flash ratio has center exactly 2^53, the included
	// floating-point integer-precision limit. This is an arithmetic bound,
	// exercised without a display or a practical viewing-rate assumption.
	source := New(15, 1<<49)
	p, err := Plan(source, 240, 240, source.Float64())
	if err != nil || !p.Beam || p.Flashes != 1 || p.FPH.Den != 1 {
		t.Fatalf("the included 2^53 candidate center was lost: %+v, %v", p, err)
	}
}

// Include the 20 Hz arithmetic endpoint.
func TestPulldownIncludesMinimumRate(t *testing.T) {
	p, err := PlanPulldown(20, 240, 240)
	if err != nil || !p.Beam || p.FPH != New(12, 1) || p.CRTHz != 20 || p.Speed != 1 || p.Flashes != 0 {
		t.Fatalf("20 Hz arithmetic lower endpoint: %+v, %v", p, err)
	}
}

func TestPlannerIncludesLastBoundedFlashCount(t *testing.T) {
	// A slow timestamped source can hold a picture for many cycles. The
	// 1024-flash search limit itself is included, and gives exact speed 1:
	// (15/128 frames/s) * 1024 flashes/frame = 120 Hz.
	p, err := Plan(New(15, 128), 240, 240, 120)
	if err != nil || !p.Beam || p.FPH != New(2, 1) || p.Flashes != 1024 || p.Speed != 1 {
		t.Fatalf("last bounded flash count was skipped: %+v, %v", p, err)
	}
}

func TestPlannerSearchIncludesFastMeasuredEdge(t *testing.T) {
	// A +0.5% measured clock permits 121 flashes of a one-frame/s source
	// at speed 120.6/121. Flooring the nominal 120-flash upper bound loses
	// that candidate, whose speed is nearer 1 than 120.6/120.
	p, err := Plan(New(1, 1), 241.2, 240, 120)
	if err != nil || !p.Beam || p.FPH != New(2, 1) || p.Flashes != 121 || !(math.Abs(p.Speed-120.6/121) <= 1e-12) {
		t.Fatalf("search lost legal measured-edge candidate: %+v, %v", p, err)
	}
}

func Test25pDefaultIsNearest100(t *testing.T) {
	// A hole in the short-denominator grid can leave three or five
	// flashes as the nearest options. Here 125.37 is 25.37 from 100,
	// while 74.625 is 25.375 away. A 96 Hz default chooses the wrong one.
	p, err := Plan(New(25, 1), 313.425, 315, 0)
	if err != nil || !p.Beam || p.FPH != New(5, 2) || p.Flashes != 5 {
		t.Fatalf("25p default did not choose nearest legal grid to 100 Hz: %+v, %v", p, err)
	}
}

// Use the 100 Hz default for 25p and its fractional band, including holes in
// the cadence grid.
func TestFractional25pStillDefaultsTo100(t *testing.T) {
	p, err := Plan(New(501, 20), 300, 300, 0)
	if err != nil || !p.Beam || p.FPH != New(3, 1) || p.Flashes != 4 {
		t.Fatalf("25.05 fps is still in the <=25.1 fps, 100 Hz default band: %+v, %v", p, err)
	}
}

func TestPlannerComparesMagnitudeOfSpeedError(t *testing.T) {
	// At 120.48 Hz, 120 flashes play at 1.004, closer to 1 than the
	// 0.995702... of 121 flashes. A signed comparison prefers the latter.
	p, err := Plan(New(1, 1), 240.96, 240, 120)
	if err != nil || !p.Beam || p.FPH != New(2, 1) || p.Flashes != 120 || !(math.Abs(p.Speed-1.004) <= 1e-12) {
		t.Fatalf("selected slower playback instead of smaller speed error: %+v, %v", p, err)
	}
}

func TestPhaseHandlesProductHighWordAboveDivisor(t *testing.T) {
	// The rational API accepts any positive ratio. For ratios below 1,
	// the high product word needs reduction before bits.Div64, too.
	for _, fph := range []Rational{New(3, 7), New(1, math.MaxUint64)} {
		product := new(big.Int).Mul(new(big.Int).SetUint64(math.MaxUint64), new(big.Int).SetUint64(fph.Den))
		want := new(big.Int).Mod(product, new(big.Int).SetUint64(fph.Num)).Uint64()
		if got := PhaseNumerator(math.MaxUint64, fph); got != want {
			t.Fatalf("phase numerator %d for %s, want %d", got, fph, want)
		}
	}
}

// hi == divisor already means the 128-bit quotient needs 65 bits.
// The API must return an error before bits.Div64 would panic.
func TestCycleExactOverflowBoundary(t *testing.T) {
	if _, err := Cycle(1<<63, New(1, 2)); err == nil {
		t.Fatal("2^63 * 2 / 1 must report counter overflow")
	}
	got, err := Cycle((1<<63)-1, New(1, 2))
	if err != nil || got != math.MaxUint64-1 {
		t.Fatalf("last fitting adjacent counter: %d, %v", got, err)
	}
}

func TestSlewQuantizationAndInvalidNudges(t *testing.T) {
	// Resolution is 1/10000 refresh, rounded to the nearest step. These
	// values lie on either side of half a step and below a full step.
	for _, tc := range []struct {
		nudge float64
		want  Rational
	}{
		{.000049, New(2, 1)},
		{.000051, New(20001, 10000)},
		{.00106, New(20011, 10000)},
		{-0.001, New(2, 1)},
		{math.NaN(), New(2, 1)},
		{math.Inf(1), New(2, 1)},
		{math.Inf(-1), New(2, 1)},
	} {
		if got := Slew(New(2, 1), tc.nudge); got != tc.want {
			t.Errorf("nudge %g: got %s, want %s", tc.nudge, got, tc.want)
		}
	}
}

// Phase remainder and cycle quotient agree with arbitrary-precision integer
// division; overflow is reported and phase stays in [0,1)
func FuzzPhaseAndCycle(f *testing.F) {
	for _, seed := range [][3]uint64{
		{0, 5, 2}, {math.MaxUint64, 10, 3}, {1 << 63, 1, 2},
		{1, 5, 2}, {math.MaxUint64, math.MaxUint64, 3},
		{1 << 31, 5, 2}, {1 << 32, 5, 2},
		{1 << 31, math.MaxUint64, math.MaxUint64 - 1},
		{1 << 32, math.MaxUint64, math.MaxUint64 - 1},
		{math.MaxUint64, math.MaxUint64, math.MaxUint64 - 1},
		{math.MaxUint64, 3, 7}, {math.MaxUint64 - 1, math.MaxUint64, 1},
	} {
		f.Add(seed[0], seed[1], seed[2])
	}
	f.Fuzz(func(t *testing.T, msc, numerator, denominator uint64) {
		checkWideClockArithmetic(t, msc, numerator, denominator)
	})
}

// Phase and cycle must equal exact integer division, with overflow reported.
func checkWideClockArithmetic(t testing.TB, msc, numerator, denominator uint64) {
	t.Helper()
	if numerator == 0 || denominator == 0 {
		return
	}
	ratio := New(numerator, denominator)
	// Division with arbitrary-precision integers is independent of the
	// implementation's two-word multiply/divide and overflow checks.
	product := new(big.Int).Mul(new(big.Int).SetUint64(msc), new(big.Int).SetUint64(ratio.Den))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(product, new(big.Int).SetUint64(ratio.Num), remainder)
	if got := PhaseNumerator(msc, ratio); got != remainder.Uint64() {
		t.Fatalf("msc=%d ratio=%s phase numerator=%d want=%s", msc, ratio, got, remainder)
	}
	cycle, err := Cycle(msc, ratio)
	if quotient.IsUint64() {
		if err != nil || cycle != quotient.Uint64() {
			t.Fatalf("msc=%d ratio=%s cycle=%d err=%v want=%s", msc, ratio, cycle, err, quotient)
		}
	} else if err == nil {
		t.Fatalf("overflowing cycle accepted: msc=%d ratio=%s cycle=%d want=%s", msc, ratio, cycle, quotient)
	}
	if phase := Phase(msc, ratio); !(phase >= 0 && phase < 1) {
		t.Fatalf("phase left [0,1): %g", phase)
	}
}

// Large refresh counters must retain exact phase and cycle at integer boundaries.
func TestClockCounterBoundaries(t *testing.T) {
	for _, boundary := range []uint64{24 * 3600 * 240, 1 << 31, 1 << 32, 1 << 53, 1 << 63, math.MaxUint64 - 10} {
		for _, r := range []Rational{New(5, 2), New(2001, 1000), New(12, 5), New(math.MaxUint64, math.MaxUint64-1)} {
			for d := uint64(0); d < 10; d++ {
				checkWideClockArithmetic(t, boundary+d, r.Num, r.Den)
			}
		}
	}
}
