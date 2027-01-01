package player

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/present"
)

// These owners exercise Run without SDL, a surface, a GPU, or audio.
type zeroMSCWindow struct {
	hidden atomic.Bool
	events chan present.Events
	last   present.Events
}

func (*zeroMSCWindow) Show() error { return nil }
func (w *zeroMSCWindow) Hide()     { w.hidden.Store(true) }
func (w *zeroMSCWindow) PollEvents() (present.Events, error) {
	select {
	case e := <-w.events:
		w.last = e
		w.last.Keys = nil
		return e, nil
	default:
		return w.last, nil
	}
}

type zeroMSCRenderer struct{ snapshots chan Snapshot }

func (r zeroMSCRenderer) Run(ctx context.Context, state *atomic.Pointer[Snapshot], status chan<- Status) {
	status <- Status{Ready: true, BeamAllowed: true}
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			select {
			case r.snapshots <- *state.Load():
			case <-ctx.Done():
				return
			}
		}
	}
}

func TestZeroMSCPlaybackControlsRemainAvailable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &zeroMSCWindow{events: make(chan present.Events, 128)}
	r := zeroMSCRenderer{snapshots: make(chan Snapshot, 128)}
	type result struct {
		done <-chan struct{}
		err  error
	}
	returned := make(chan result, 1)
	go func() {
		done, err := Run(ctx, w, r, Capabilities{}, config.Default(), nil)
		returned <- result{done, err}
	}()
	waitSnapshot := func(match func(Snapshot) bool) Snapshot {
		t.Helper()
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case s := <-r.snapshots:
				if match(s) {
					return s
				}
			case out := <-returned:
				t.Fatalf("playback exited before Esc: %v", out.err)
			case <-deadline.C:
				t.Fatal("fake renderer did not receive expected snapshot")
			}
		}
	}
	clock, err := present.NewWaylandClock(1)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint64(1); i <= 64; i++ {
		if err := clock.Observe(present.Feedback{MSC: i, TimestampNS: int64(i) * 4166701, HardwareClock: true}); err != nil {
			t.Fatal(err)
		}
	}
	hz, ready := clock.RefreshHz()
	if !ready {
		t.Fatal("valid trace did not establish timing")
	}
	w.events <- present.Events{Presented: true, TimingReady: true, MeasuredHz: hz, TargetMSC: clock.TargetMSC()}
	waitSnapshot(func(s Snapshot) bool { return s.TimingReady })
	w.events <- present.Events{Presented: true, Keys: keyEvents('b'), TimingReady: true, MeasuredHz: hz, TargetMSC: clock.TargetMSC()}
	waitSnapshot(func(s Snapshot) bool { return s.Beam })
	for i := int64(65); i <= 128; i++ {
		f := present.Feedback{TimestampNS: i * 4166701, RefreshNS: 4166701, HardwareClock: true, PresentID: uint64(i)}
		if err := clock.Observe(f); err != nil {
			t.Fatal(err)
		}
		hz, ready := clock.RefreshHz()
		w.events <- present.Events{Presented: true, Feedback: f, TimingReady: ready, MeasuredHz: hz, TargetMSC: clock.TargetMSC(), TimingReason: clock.TimingReason()}
	}
	waitSnapshot(func(s Snapshot) bool { return !s.TimingReady && !s.Beam && s.MSC == 0 })
	if w.hidden.Load() {
		t.Fatal("zero MSC hid otherwise usable playback")
	}
	w.events <- present.Events{Presented: true, Keys: keyEvents('b', ' '), TimingReason: present.TimingNoMSC}
	s := waitSnapshot(func(s Snapshot) bool { return s.Paused })
	if s.Beam || s.TimingReady {
		t.Fatal("B enabled beam without MSC")
	}
	if w.hidden.Load() {
		t.Fatal("Space or B hid playback")
	}
	w.events <- present.Events{Keys: keyEvents(present.KeyEscape), TimingReason: present.TimingNoMSC}
	select {
	case out := <-returned:
		if out.err != nil {
			t.Fatal(out.err)
		}
		if !w.hidden.Load() {
			t.Fatal("Esc did not hide playback")
		}
		select {
		case <-out.done:
		case <-time.After(time.Second):
			t.Fatal("Esc did not cancel fake renderer")
		}
	case <-time.After(time.Second):
		t.Fatal("Esc did not return")
	}
}
