package present

import "testing"

// once the render thread dispatches, feedback queues until the
// non-RT input thread drains it. A 32-refresh input stall (133 ms at 240 Hz)
// must not latch the sticky overflow that blocks the beam for the session.
func TestFeedbackRingSurvivesInputStall(t *testing.T) {
	if !testFeedbackRing(32) {
		t.Fatal("32 undrained feedbacks overflowed or were lost")
	}
}
