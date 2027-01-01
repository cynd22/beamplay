package clock

import (
	"beamplay/internal/testenv"
	"math"
	"math/big"
	"math/rand"
	"testing"
)

func TestPhaseMatchesBigIntegerAndMSCJumps(t *testing.T) {
	rng := rand.New(rand.NewSource(41))
	for _, fph := range []Rational{New(4, 1), New(10, 3), New(24, 5), New(55, 24), New(math.MaxUint64, math.MaxUint64-1)} {
		for i := 0; i < 1000; i++ {
			msc := rng.Uint64()
			want := new(big.Int).Mul(new(big.Int).SetUint64(msc), new(big.Int).SetUint64(fph.Den))
			want.Mod(want, new(big.Int).SetUint64(fph.Num))
			if got := PhaseNumerator(msc, fph); got != want.Uint64() {
				t.Fatalf("msc=%d fph=%s got %d want %d", msc, fph, got, want.Uint64())
			}
		}
	}
	for _, msc := range []uint64{0, 1, 2, 9, 10, 11, 999999, math.MaxUint64} {
		if Phase(msc, New(10, 3)) != float64((msc%10)*3%10)/10 {
			t.Fatal("phase did not follow target MSC jump")
		}
	}
	if _, err := Cycle(math.MaxUint64, New(1, math.MaxUint64)); err == nil {
		t.Fatal("overflow silently wrapped")
	}
	if p := Phase(math.MaxUint64-1, New(math.MaxUint64, 1)); p >= 1 || p < 0 {
		t.Fatal("rounded phase crossed cycle boundary", p)
	}
	cycle, err := Cycle(math.MaxUint64, New(10, 3))
	want := new(big.Int).Mul(new(big.Int).SetUint64(math.MaxUint64), big.NewInt(3))
	want.Div(want, big.NewInt(10))
	if err != nil || cycle != want.Uint64() {
		t.Fatal(cycle, err, want)
	}
}

func TestAllTIMINGTables(t *testing.T) {
	// Expected CRT-rate columns transcribed from every panel table. The NTSC
	// twins have exactly the same fph; only their playback speed differs.
	expected := map[uint64]map[uint64][]uint64{
		240: {24: {48, 72, 96, 120}, 25: {50, 75, 100}, 30: {60, 90, 120}, 50: {50, 100}, 60: {60, 120}, 120: {120}},
		120: {24: {48}, 25: {50}, 30: {60}, 50: {50}, 60: {60}, 120: {}},
		144: {24: {48, 72}, 25: {50}, 30: {60}, 50: {50}, 60: {60}, 120: {}},
		165: {24: {48, 72}, 25: {50, 75}, 30: {60}, 50: {50}, 60: {60}, 120: {}},
		360: {24: {48, 72, 96, 120, 144}, 25: {50, 75, 100, 125, 150}, 30: {60, 90, 120, 150, 180}, 50: {50, 100, 150}, 60: {60, 120, 180}, 120: {120}},
	}
	sources := []Rational{New(24000, 1001), New(24, 1), New(25, 1), New(30000, 1001), New(30, 1), New(50, 1), New(60000, 1001), New(60, 1), New(120000, 1001), New(120, 1)}
	total := 0
	for panel, table := range expected {
		for _, source := range sources {
			played := uint64(math.Round(source.Float64()))
			rates := table[played]
			rows := TableCadences(source, panel)
			if len(rows) != len(rates) {
				t.Fatalf("panel %d source %s: %d rows want %d", panel, source, len(rows), len(rates))
			}
			for i, row := range rows {
				total++
				if row.CRTHz != float64(rates[i]) || row.Flashes != int(rates[i]/played) || row.FPH != New(panel, rates[i]) || row.PlayedAs != New(played, 1) {
					t.Fatalf("panel %d source %s: %+v", panel, source, row)
				}
				wantSpeed := 1.0
				if source.Den == 1001 {
					wantSpeed = 1.001
				}
				if math.Abs(row.Speed-wantSpeed) > 1e-12 {
					t.Fatal("wrong speed", row.Speed, wantSpeed)
				}
			}
		}
	}
	t.Logf("checked %d cadence rows, including unavailable rows", total)
}

func TestPlannerDefaultsAndMeasuredRate(t *testing.T) {
	cases := []struct {
		source Rational
		fph    Rational
		k      int
	}{
		{New(24000, 1001), New(5, 2), 4}, {New(24, 1), New(5, 2), 4},
		{New(25, 1), New(12, 5), 4}, {New(30000, 1001), New(2, 1), 4},
		{New(30, 1), New(2, 1), 4}, {New(50, 1), New(24, 5), 1},
		{New(60000, 1001), New(4, 1), 1}, {New(60, 1), New(4, 1), 1},
	}
	for _, c := range cases {
		for _, measured := range []float64{240, 239.98} {
			plan, err := Plan(c.source, measured, 240, 0)
			if err != nil || !plan.Beam || plan.FPH != c.fph || plan.Flashes != c.k {
				t.Fatalf("%s at %g: %+v %v", c.source, measured, plan, err)
			}
			if math.Abs(plan.CRTHz-measured/c.fph.Float64()) > 1e-12 || math.Abs(plan.Speed-plan.CRTHz/(c.source.Float64()*float64(c.k))) > 1e-12 {
				t.Fatal("rates not floated independently")
			}
		}
	}
	for _, source := range []Rational{New(144, 1), New(240, 1)} {
		p, err := Plan(source, 240, 240, 0)
		if err != nil || p.Beam || p.Speed != 1 {
			t.Fatal(p, err)
		}
	}
	if _, err := Plan(New(60, 1), math.NaN(), 240, 0); err == nil {
		t.Fatal("accepted NaN")
	}
}

func TestPlannerSafetyProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(19))
	for i := 0; i < 10000; i++ {
		source := New(uint64(1+rng.Intn(200000)), 1000)
		panel := float64(60 + rng.Intn(500))
		plan, err := Plan(source, panel*(1+(rng.Float64()-.5)*.0002), panel, 0)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Beam && (plan.FPH.Den > 5 || plan.FPH.Float64() < 2 || plan.Flashes < 1 || math.Abs(plan.Speed-1) > .005+1e-12) {
			t.Fatal("unsafe plan", plan)
		}
	}
}

func TestRationalString(t *testing.T) {
	if New(24, 6).String() != "4" || New(10, 3).String() != "10/3" {
		t.Fatal("rational representation")
	}
}

func TestPhaseAndCycleNoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	fph := New(10, 3)
	if n := testing.AllocsPerRun(1000, func() { _ = Phase(math.MaxUint64, fph); _, _ = Cycle(math.MaxUint64, fph) }); n != 0 {
		t.Fatal("per-refresh clock allocates", n)
	}
}
