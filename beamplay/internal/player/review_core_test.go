package player

import (
	"testing"

	"beamplay/internal/config"
	"beamplay/internal/present"
)

func beamOnModel(t *testing.T) Model {
	t.Helper()
	m := NewModel(config.Default())
	m.MediaReady, m.BeamAllowed = true, true
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true, Feedback: present.Feedback{TimestampNS: 4e9}})
	if !m.Safety.Beam {
		t.Fatalf("beam did not enable: %q", m.Safety.Reason)
	}
	return m
}

// a discarded feedback (ns=0) last in a poll batch must not be
// the miss timestamp. 10 misses in a batch ending with a discard, then 15
// more 20 ms later, are 25 misses in well under a second: beam off.
func TestReviewDiscardedFeedbackDoesNotStampMisses(t *testing.T) {
	m := beamOnModel(t)
	discard := present.Feedback{Discarded: true, PresentID: 3}
	batch := present.Events{TimingReady: true, Presented: true, Missed: 10, Feedback: discard, FeedbackCount: 2}
	batch.Feedbacks[0] = present.Feedback{TimestampNS: 5e9, PresentID: 2}
	batch.Feedbacks[1] = discard
	m.Events(batch)
	m.Events(present.Events{TimingReady: true, Presented: true, Missed: 25, Feedback: present.Feedback{TimestampNS: 5.02e9, PresentID: 4}})
	if m.Safety.Beam {
		t.Fatal("25 misses within 20 ms left the beam on")
	}
}

// With only a discarded feedback in the batch, the stamp falls back to the
// monotonic clock instead of 0.
func TestReviewMissStampNeverZero(t *testing.T) {
	e := present.Events{Missed: 1, Feedback: present.Feedback{Discarded: true}, FeedbackCount: 1}
	e.Feedbacks[0] = e.Feedback
	if ns := missTimestamp(e); ns <= 0 {
		t.Fatalf("miss stamp %d", ns)
	}
}

// render priority follows Config.Diag.RenderPriority; 0 never
// touches the thread (pattern mode used to force real-time).
func TestReviewRenderPriorityFollowsConfig(t *testing.T) {
	var levels []int
	old := setThreadPriority
	t.Cleanup(func() { setThreadPriority = old })
	setThreadPriority = func(level int) (string, bool) { levels = append(levels, level); return "", true }
	raiseRenderPriority(0)
	raiseRenderPriority(1)
	raiseRenderPriority(2)
	if len(levels) != 2 || levels[0] != 1 || levels[1] != 2 {
		t.Fatalf("priority calls %v", levels)
	}
}

// the render thread's plan lines go through tryLog, which queues while
// the stderr writer keeps up and drops (never blocks) once it is a full
// channel behind, as a stalled pipe to the UI would leave it.
func TestTryLogNeverBlocks(t *testing.T) {
	ch := make(chan string, 2)
	if !tryLog(ch, "a\n") || !tryLog(ch, "b\n") {
		t.Fatal("tryLog dropped a line with room in the channel")
	}
	if tryLog(ch, "c\n") { // full, nobody reading: would block a plain send
		t.Fatal("tryLog queued past a full channel")
	}
	if got := <-ch + <-ch; got != "a\nb\n" {
		t.Fatalf("queued %q", got)
	}
}
