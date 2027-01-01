package calibration

import (
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"strings"
	"testing"
)

func testSpec(name string) Spec {
	return Spec{Name: name, PeakNits: 400, ReferenceNits: 270, Mapping: budget.PQRelative, FPH: clock.New(4, 1), Gain: .7}
}
func TestRawPQAndHeadroom(t *testing.T) {
	for _, m := range []budget.Mapping{budget.PQRelative, budget.PQAbsolute} {
		s := testSpec("t1")
		s.Mapping = m
		for _, raw := range Steps {
			physical := s.RawPQPhysical(raw)
			if s.StepAvailable(raw) {
				code, e := budget.Encode(physical, s.ReferenceNits, m)
				if e != nil || math.Abs(budget.PQDecode(code)-raw) > 1e-8 {
					t.Fatalf("raw=%v code=%v err=%v", raw, code, e)
				}
				if physical > s.Ceiling() {
					t.Fatal("ceiling")
				}
			}
		}
		p, e := s.Build(120, 80)
		if e != nil {
			t.Fatal(e)
		}
		for i := 0; i < len(p); i += 4 {
			if p[i] < 0 || p[i] > 1 {
				t.Fatal("field exceeds ceiling")
			}
		}
	}
	s := testSpec("t1")
	if !s.StepAvailable(270) || s.StepAvailable(300) {
		t.Fatal("relative headroom step classification")
	}
}
func TestPhotonCycleMeans(t *testing.T) {
	for _, f := range []clock.Rational{clock.New(4, 1), clock.New(10, 3), clock.New(24, 5)} {
		s := testSpec("t4")
		s.FPH = f
		for row := range Fractions {
			for _, y := range []float64{.001, .25, .5, .999} {
				sum := 0.0
				for m := uint64(0); m < f.Num; m++ {
					sum += s.Emission(m, y, row, true)
				}
				want := s.Emission(0, y, row, false)
				if math.Abs(sum/float64(f.Num)-want) > 1e-12 {
					t.Fatalf("fph=%v row=%v y=%v got=%v want=%v", f, row, y, sum/float64(f.Num), want)
				}
			}
		}
	}
}
func TestHeaderRetainsSafety(t *testing.T) {
	s := testSpec("t4")
	h := s.Header()
	for _, part := range []string{"atomicAdd(clamped_pixels,1u)", "light = output_code(light, pos, halo_grille)", "calibration_beam_emission(pos)*field.a"} {
		if !strings.Contains(h, part) {
			t.Fatal(part)
		}
	}
}
func TestRefreshMathNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	s := testSpec("t4")
	if n := testing.AllocsPerRun(1000, func() { _ = s.Emission(123456789, .7, 3, true) }); n != 0 {
		t.Fatal(n)
	}
}

func TestCheckerNativePixels(t *testing.T) {
	s := testSpec("t2")
	p, err := s.Build(192, 128)
	if err != nil {
		t.Fatal(err)
	}
	for y := 20; y < 50; y++ {
		for x := 20; x < 50; x++ {
			v := p[(y*192+x)*4]
			want := float32(0)
			if (x+y)%2 == 0 {
				want = float32(80 / s.Ceiling())
			}
			if v != want {
				t.Fatalf("(%d,%d) got%v want%v", x, y, v, want)
			}
		}
	}
}
func TestInvalidPatterns(t *testing.T) {
	for _, s := range []Spec{{Name: "unknown"}, {Name: "t4", PeakNits: 400, ReferenceNits: 270, Mapping: budget.PQRelative, FPH: clock.New(1, 1), Gain: .7}, {Name: "t1", PeakNits: math.NaN(), ReferenceNits: 270, Mapping: budget.PQRelative}} {
		if s.Validate() == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
}
