package clock

import "testing"

func TestSlewOnlyMovesIntegerRatios(t *testing.T) {
	if got := Slew(New(2, 1), 0.001); got != New(20010, 10000) {
		t.Fatalf("fph 2 slewed to %s", got)
	}
	for _, fph := range []Rational{New(10, 3), New(5, 2)} {
		if got := Slew(fph, 0.001); got != fph {
			t.Fatalf("non-integer %s changed to %s", fph, got)
		}
	}
	if got := Slew(New(2, 1), 0); got != New(2, 1) {
		t.Fatalf("slew 0 changed fph to %s", got)
	}
}

// The seam is where the lit window starts: phase*fph. With exact fph 2 it
// returns to the same place every cycle; slewed, it walks through the frame.
func TestSlewMovesSeamAcrossCycles(t *testing.T) {
	fph := Slew(New(2, 1), 0.001)
	first := Phase(1000, fph)
	moved := false
	for msc := uint64(1002); msc < 1200; msc += 2 {
		if Phase(msc, fph) != first {
			moved = true
		}
	}
	if !moved {
		t.Fatal("slewed seam stayed fixed")
	}
	exact := New(2, 1)
	for msc := uint64(1002); msc < 1200; msc += 2 {
		if Phase(msc, exact) != Phase(1000, exact) {
			t.Fatal("exact fph 2 seam should repeat every cycle")
		}
	}
}
