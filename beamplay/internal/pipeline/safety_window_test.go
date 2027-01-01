package pipeline

import "testing"

// the raw-miss limit applies to any 1 s span, not to a window
// anchored at the first miss. One miss at t=0, then a single stall episode
// from 0.96 s missing one vblank every 2 ms: 45 misses in 88 ms straddle the
// old window boundary (22 + 23, neither over 24) and must turn the beam off
// at the 25th.
func TestSafetyRawLimitSlides(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	s.Missed(1, 1)
	for i := range int64(44) {
		s.Missed(960e6+i*2e6, 1)
		if !s.Beam {
			if i < rawLimit-1 {
				t.Fatalf("beam off after only %d misses", i+2)
			}
			return
		}
	}
	t.Fatal("45 misses in 88 ms left the beam on")
}

// Misses spread so no 1 s span holds more than rawLimit stay on.
func TestSafetyRawLimitSpreadStaysOn(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	for i := range int64(100) {
		// One miss every 50 ms joins one long episode; 20 per second.
		s.Missed(1e9+i*50e6, 1)
	}
	if !s.Beam {
		t.Fatalf("20 misses/s turned the beam off: %q", s.Reason)
	}
}
