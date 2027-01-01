package calibration

import (
	"math"
	"testing"
)

// A simulated observer who sees pulses as `gain` times their energy, with a
// small just-noticeable difference, must drive every level to PSE ≈ gain.
func observe(s *Staircase, perceivedGain, jnd float64) {
	for i := 0; i < 1000 && !s.Done(); i++ {
		_, ratio, pulsedLeft, _ := s.Current()
		pulsed, steady := perceivedGain, ratio
		var a Answer
		switch {
		case math.Abs(math.Log2(pulsed/steady)) < jnd:
			a = AnswerSame
		case (pulsed > steady) == pulsedLeft:
			a = AnswerLeft
		default:
			a = AnswerRight
		}
		s.Answer(a)
	}
}

func TestStaircaseConvergesOnSimulatedObserver(t *testing.T) {
	for _, g := range []float64{1, 0.85, 1.12} {
		s := NewStaircase(MatchFractions[:], 2, 7)
		observe(s, g, 0.02)
		if !s.Done() {
			t.Fatalf("gain %v: staircase did not finish", g)
		}
		for _, l := range s.Levels {
			if math.Abs(math.Log2(l.PSE/g)) > 0.05 {
				t.Fatalf("gain %v level %v: PSE %.3f", g, l.Fraction, l.PSE)
			}
		}
	}
}

func TestStaircaseNeverExceedsSlotCeiling(t *testing.T) {
	s := NewStaircase([]float64{.95}, 2, 1)
	for i := 0; i < 40 && !s.Done(); i++ {
		f, ratio, pulsedLeft, _ := s.Current()
		if f*ratio/2 > 1+1e-9 {
			t.Fatalf("steady emission %.3f slots exceeds ceiling", f*ratio/2)
		}
		// Always say the pulsed side is brighter: pushes steady upward.
		if pulsedLeft {
			s.Answer(AnswerLeft)
		} else {
			s.Answer(AnswerRight)
		}
	}
}

func TestStaircaseRandomisesSide(t *testing.T) {
	s := NewStaircase(MatchFractions[:], 2, 3)
	left := 0
	for i := 0; i < 40 && !s.Done(); i++ {
		_, _, pulsedLeft, _ := s.Current()
		if pulsedLeft {
			left++
		}
		s.Answer(AnswerSame)
	}
	if left == 0 || left == 40 {
		t.Fatalf("pulsed side never varied (%d/40 left)", left)
	}
}

// An observer who says "same" for anything within ±15% must still be probed
// on both sides of equality instead of finishing at the starting ratio.
func TestSameExploresBothSides(t *testing.T) {
	s := NewStaircase([]float64{.1}, 2, 5)
	var below, above bool
	for i := 0; i < 200 && !s.Done(); i++ {
		_, ratio, pulsedLeft, _ := s.Current()
		below, above = below || ratio < 0.97, above || ratio > 1.03
		var a Answer
		switch {
		case math.Abs(math.Log2(ratio)) < 0.2:
			a = AnswerSame
		case (1 > ratio) == pulsedLeft:
			a = AnswerLeft
		default:
			a = AnswerRight
		}
		s.Answer(a)
	}
	l := s.Levels[0]
	if !below || !above || math.Abs(math.Log2(l.PSE)) > 0.1 {
		t.Fatalf("below=%v above=%v PSE=%.3f reversals=%v", below, above, l.PSE, l.Reversals)
	}
}
