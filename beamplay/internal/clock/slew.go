package clock

import "math"

// SlewDen is the resolution of the integer-ratio slew (1/10000 refresh).
const SlewDen = 10000

// Slew uses upstream Blur Busters' ratio nudge for beamplay's seam rolling.
// Upstream uses it for LCD inversion and says OLEDs do not need it.
// An exact whole-number fph (e.g. 2) puts the seam on the same rows every cycle.
// Nudging it slightly (2 -> 2.001) makes the seam roll slowly through the
// picture instead. Non-integer ratios are returned unchanged (a rational
// ratio repeats a fixed set of hand-off rows), as is everything when slew
// is 0. Each source frame
// still gets the same whole number of CRT cycles; only the CRT rate shifts
// by slew/fph (0.05% at fph 2, slew 0.001).
func Slew(fph Rational, slew float64) Rational {
	if fph.Den != 1 || !(slew > 0) || math.IsInf(slew, 0) {
		return fph
	}
	step := uint64(math.Round(slew * SlewDen))
	if step == 0 {
		return fph
	}
	return New(fph.Num*SlewDen+step, SlewDen)
}
