package look

import (
	"math"
	"testing"
)

// The wire profile: rows at 1/3 and 2/3 of the face (or the middle), each
// removing strength x sigma sqrt(2 pi) px of light per column, every row's
// factor in [1-strength, 1], and 1 a few rows away.
func TestDamperProfile(t *testing.T) {
	if r := DamperRows(2, 120, 1920); r != [2]float64{760, 1400} {
		t.Fatal(r)
	}
	if r := DamperRows(1, 0, 2160); r != [2]float64{1080, DamperNone} {
		t.Fatal(r)
	}
	if r := DamperRows(0, 0, 2160); r != [2]float64{DamperNone, DamperNone} {
		t.Fatal(r)
	}
	for _, centre := range []float64{1000, 1000.5, 1000.25, 1000.9} {
		rows := [2]float64{centre, DamperNone}
		removed, deepest := 0.0, 1.0
		for y := 980; y < 1020; y++ {
			f := DamperFactor(y, rows, DamperStrength)
			if f < 1-DamperStrength || f > 1 {
				t.Fatalf("row %d factor %g", y, f)
			}
			if math.Abs(float64(y)+.5-centre) > 4 && f != 1 {
				t.Fatalf("row %d (wire at %g) factor %g, want 1", y, centre, f)
			}
			removed += 1 - f
			deepest = min(deepest, f)
		}
		want := DamperStrength * DamperSigma * math.Sqrt(2*math.Pi)
		if math.Abs(removed-want) > 1e-6 { // the 4-sigma cut-off
			t.Fatalf("wire at %g removes %g px, want %g", centre, removed, want)
		}
		// Faint: no row loses more than ~26 %, and one wire is at most ~2 rows.
		if deepest < .73 || deepest > .87 {
			t.Fatalf("wire at %g: deepest row keeps %g", centre, deepest)
		}
	}
}
