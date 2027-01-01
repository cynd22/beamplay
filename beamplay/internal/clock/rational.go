// Package clock keeps the panel-to-CRT ratio exact (BUILD_SPEC §4.6).
package clock

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
)

type Rational struct{ Num, Den uint64 }

func New(num, den uint64) Rational {
	if den == 0 {
		panic("clock: zero denominator")
	}
	g := gcd(num, den)
	return Rational{num / g, den / g}
}
func gcd(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
func (r Rational) Valid() bool      { return r.Num > 0 && r.Den > 0 }
func (r Rational) Float64() float64 { return float64(r.Num) / float64(r.Den) }
func (r Rational) String() string {
	if r.Den == 1 {
		return fmt.Sprint(r.Num)
	}
	return fmt.Sprintf("%d/%d", r.Num, r.Den)
}

// PhaseNumerator uses a 128-bit product: MSC may already be near uint64's limit.
func PhaseNumerator(msc uint64, fph Rational) uint64 {
	if !fph.Valid() {
		panic("clock: invalid fph")
	}
	hi, lo := bits.Mul64(msc, fph.Den)
	_, rem := bits.Div64(hi%fph.Num, lo, fph.Num)
	return rem
}
func Phase(msc uint64, fph Rational) float64 {
	phase := float64(PhaseNumerator(msc, fph)) / float64(fph.Num)
	// Only the final shader-facing conversion uses float. Very large ratios can
	// round Num-1 to Num; keep that rounding from crossing a CRT boundary.
	if phase >= 1 {
		return math.Nextafter(1, 0)
	}
	return phase
}

func Cycle(msc uint64, fph Rational) (uint64, error) {
	if !fph.Valid() {
		return 0, errors.New("clock: invalid fph")
	}
	hi, lo := bits.Mul64(msc, fph.Den)
	if hi >= fph.Num {
		return 0, errors.New("clock: CRT cycle counter overflow")
	}
	q, _ := bits.Div64(hi, lo, fph.Num)
	return q, nil
}
