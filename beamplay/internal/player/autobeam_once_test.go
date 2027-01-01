package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// burstWindow reports a burst of missed presents shortly after the beam
// first comes on, then calm timing. It counts beam-on edges.
type burstWindow struct {
	reviewWindow
	polls  atomic.Int64
	mu     sync.Mutex
	on     bool
	ons    int
	offs   int
	missed uint64
	burst  int // polls left in the burst
	burstd bool
	// timingDrop: polls with timing not ready before the burst starts, so the
	// beam goes off for the timing reason and the burst trips while it is off.
	timingDrop int
}

func (w *burstWindow) PollEvents() (present.Events, error) {
	n := w.polls.Add(1)
	w.mu.Lock()
	if w.on && !w.burstd {
		w.burstd, w.burst = true, 40
	}
	ready := true
	if w.burst > 0 && w.timingDrop > 0 {
		w.timingDrop--
		ready = false
	} else if w.burst > 0 {
		w.burst--
		w.missed++
	}
	missed := w.missed
	w.mu.Unlock()
	return present.Events{TimingReady: ready, TargetMSC: uint64(n), Missed: missed, PhaseSource: "kernel-drm", Feedback: present.Feedback{TimestampNS: n * 1e6}}, nil
}

func (w *burstWindow) StateChanged(s Snapshot) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s.Beam && !w.on {
		w.ons++
	}
	if !s.Beam && w.on {
		w.offs++
	}
	w.on = s.Beam
}

func runBurst(t *testing.T, once bool) (ons, offs int) {
	t.Helper()
	return runBurstAfterTimingDrop(t, once, 0)
}

func runBurstAfterTimingDrop(t *testing.T, once bool, drop int) (ons, offs int) {
	t.Helper()
	c := config.Default()
	c.Diag.AutoBeam, c.Diag.AutoBeamOnce, c.Diag.QuitAfter = true, once, 2600*time.Millisecond
	w := &burstWindow{timingDrop: drop}
	r := readyRenderer{&atomic.Int64{}}
	done, err := Run(context.Background(), w, r, Capabilities{StateObserver: w, Audio: r}, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ons == 0 || w.offs == 0 {
		t.Fatalf("once=%t: the burst never turned the beam off (on %d, off %d)", once, w.ons, w.offs)
	}
	return w.ons, w.offs
}

// ab and compare (AutoBeamOnce) turn the beam on once; after a miss burst
// turns it off it stays off (no automatic re-arm, DESIGN.md). The
// plain AutoBeam must also leave a miss withdrawal off.
func TestAutoBeamOnceNeverRearms(t *testing.T) {
	if ons, _ := runBurst(t, true); ons != 1 {
		t.Fatalf("AutoBeamOnce re-armed: beam came on %d times", ons)
	}
	if ons, _ := runBurst(t, false); ons != 1 {
		t.Fatalf("AutoBeam re-armed after misses: beam came on %d times", ons)
	}
}

// A reviewed event order: timing drops for a few polls
// (a resync during a stall), which turns the beam off for the timing reason,
// and the miss burst trips only afterwards, with the beam already off. The
// burst must still end automatic beam-on.
func TestAutoBeamBurstAfterTimingLossNeverRearms(t *testing.T) {
	if ons, offs := runBurstAfterTimingDrop(t, false, 3); ons != 1 {
		t.Fatalf("AutoBeam re-armed after timing loss then misses: on %d, off %d", ons, offs)
	}
}
