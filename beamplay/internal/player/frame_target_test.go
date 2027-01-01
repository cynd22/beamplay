package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"testing"
)

func TestFrameTargetCountsQueuedFrames(t *testing.T) {
	// Newest feedback was present 10 landing at index 99 (so MSC=100); two
	// more frames are queued, so the next lands at 102.
	s := &Snapshot{MSC: 100, PresentID: 10}
	if got := FrameTarget(s, 12, 101); got != 102 {
		t.Fatalf("target %d, want 102", got)
	}
}

func TestFrameTargetNeverRepeatsOrRegresses(t *testing.T) {
	// Stale snapshot while rendering ahead: still strictly increasing.
	s := &Snapshot{MSC: 100, PresentID: 10}
	last := uint64(0)
	for submitted := uint64(10); submitted < 20; submitted++ {
		got := FrameTarget(s, submitted, last)
		if last > 0 && got != last+1 {
			t.Fatalf("submitted %d: target %d after %d", submitted, got, last)
		}
		last = got
	}
}

func TestFrameTargetReanchorsAfterRealMiss(t *testing.T) {
	// Steady: index 99 fed back for present 10, frames 11 and 12 queued.
	last := FrameTarget(&Snapshot{MSC: 100, PresentID: 10}, 12, 101)
	// Present 11 landed one vblank late (index 101, not 100): the queued frame
	// frames 12 and 13 now land on 102 and 103, so the new one targets 104.
	got := FrameTarget(&Snapshot{MSC: 102, PresentID: 11}, 13, last)
	if got != 104 {
		t.Fatalf("target %d, want 104 after miss (last %d)", got, last)
	}
}

func TestFrameTargetUnavailableWithoutTiming(t *testing.T) {
	if got := FrameTarget(&Snapshot{}, 5, 40); got != 0 {
		t.Fatalf("target %d without timing", got)
	}
	if got := FrameTarget(nil, 5, 40); got != 0 {
		t.Fatalf("target %d for nil snapshot", got)
	}
}

func TestModelTracksNewestPresentID(t *testing.T) {
	m := NewModel(config.Default())
	m.Events(present.Events{Presented: true, Feedback: present.Feedback{PresentID: 7}})
	m.Events(present.Events{}) // a poll with no feedback must not clear it
	if got := m.Snapshot().PresentID; got != 7 {
		t.Fatalf("present id %d, want 7", got)
	}
}
