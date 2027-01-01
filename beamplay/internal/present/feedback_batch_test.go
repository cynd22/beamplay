package present

import "testing"

// The native ring explicitly tolerates 32 undrained refreshes. The startup
// gate must see a discard at the end of such a batch, even if timing still
// qualifies (discards intentionally leave the hardware regression intact).
func TestFeedbackBatchRetainsTrailingDiscard(t *testing.T) {
	c, _ := NewVblankClock(1e9 / 240)
	d := NativeDisplay{Clock: c}
	for i := uint64(1); i <= 40; i++ {
		var warm Events
		d.observeFeedback(&warm, vblankSample(i, 240))
	}
	var e Events
	for i := uint64(41); i <= 49; i++ {
		f := vblankSample(i, 240)
		f.PresentID = i
		d.observeFeedback(&e, f)
	}
	d.observeFeedback(&e, Feedback{PresentID: 50, Discarded: true})
	d.feedbackStatus(&e, true)
	if !e.TimingReady {
		t.Fatal("fixture must retain qualified timing across a discard")
	}
	for _, f := range e.Feedbacks[:e.FeedbackCount] {
		if f.PresentID == 50 && f.Discarded {
			return
		}
	}
	t.Fatalf("trailing discard ID %d absent from startup-gate batch: count=%d retained IDs=%d..%d timing_ready=%t", e.Feedback.PresentID, e.FeedbackCount, e.Feedbacks[0].PresentID, e.Feedbacks[e.FeedbackCount-1].PresentID, e.TimingReady)
}

// A concurrent producer can refill the native ring during a drain. Losing
// intermediate records must remain visible to the startup gate as a gap.
func TestFeedbackBatchOverflowReportsGap(t *testing.T) {
	for _, away := range []bool{false, true} {
		c, _ := NewVblankClock(1e9 / 240)
		d := NativeDisplay{Clock: c, away: away}
		var e Events
		for i := uint64(1); i <= uint64(len(e.Feedbacks))+10; i++ {
			f := vblankSample(i, 240)
			f.PresentID = i
			d.observeFeedback(&e, f)
		}
		last := e.Feedbacks[e.FeedbackCount-1]
		if e.FeedbackCount != len(e.Feedbacks) || last.PresentID != e.Feedback.PresentID || !last.Discontinuity {
			t.Fatalf("away=%t: overflow lost gap or newest feedback: count=%d last=%+v", away, e.FeedbackCount, last)
		}
	}
}
