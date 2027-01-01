package player

import (
	"beamplay/internal/present"
	"context"
	"testing"
	"time"
)

func TestPacingCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := waitPacing(ctx, present.MonotonicNS()+int64(time.Hour)); err != context.Canceled {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancellation blocked")
	}
}
func TestPacingFallbackAndSourceAccounting(t *testing.T) {
	p := newCompositorPacing()
	if err := p.source(context.Background(), 300_000); err != nil {
		t.Fatal(err)
	}
	x, err := p.refresh(context.Background(), &Snapshot{}, 0)
	if err != nil || !x.Fallback || x.SourceJobs != 1 || len(x.Source) != 1 || !x.Source[0].Fallback {
		t.Fatalf("%+v %v", x, err)
	}
	x, _ = p.refresh(context.Background(), &Snapshot{}, 0)
	if x.SourceJobs != 0 || len(x.Source) != 0 {
		t.Fatal("duplicate source decisions")
	}
}
func TestPacingFeedbackAndTarget(t *testing.T) {
	p := newCompositorPacing()
	now := present.MonotonicNS()
	f := present.Feedback{PresentID: 10, VblankIndex: 90, TimestampNS: now, RefreshNS: 4_166_667, HardwareClock: true}
	p.feedback(f)
	// Already past the deadline: do not silently change the beam's target.
	x, err := p.refresh(context.Background(), &Snapshot{PacingFeedback: f}, 91)
	if err != nil || !x.Window.Valid || x.Window.FlipNS != now+4_166_667 || x.ActualStartNS < x.PlannedSubmitNS {
		t.Fatalf("%+v %v", x, err)
	}
	f.PresentID++
	f.Discarded = true
	f.TimestampNS += 4_166_667
	p.feedback(f)
	if p.feedbackID != 10 {
		t.Fatal("discard moved anchor")
	}
}
