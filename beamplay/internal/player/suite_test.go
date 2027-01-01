package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/present"
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type suiteWindow struct {
	reviewWindow
	polls             atomic.Int64
	beamOn, osdHidden atomic.Bool
}

func (w *suiteWindow) PollEvents() (present.Events, error) {
	n := w.polls.Add(1)
	// Misses and phase-source flips every few polls must not keep the OSD up.
	source := "kernel-drm"
	if n%3 == 0 {
		source = "hardware-timestamp"
	}
	return present.Events{TimingReady: true, TargetMSC: uint64(n), Missed: uint64(n / 40), PhaseSource: source, Feedback: present.Feedback{TimestampNS: n * 1e6}}, nil
}
func (w *suiteWindow) StateChanged(s Snapshot) {
	if s.Beam {
		w.beamOn.Store(true)
	}
	if !s.OSDVisible {
		w.osdHidden.Store(true)
	}
}

// readyRenderer reports media ready with the beam allowed, and a measured A/V
// drift that changes on every poll.
type readyRenderer struct{ n *atomic.Int64 }

func (r readyRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], status chan<- Status) {
	status <- Status{Ready: true, BeamAllowed: true}
	<-ctx.Done()
}
func (r readyRenderer) AudioEvents(AudioInput) audio.PlaybackStatus {
	return audio.PlaybackStatus{AVOffsetSeconds: float64(r.n.Add(1)) * 1e-3}
}

// --auto-beam turns the beam on once allowed, --quit-after ends the run, and
// a drifting A/V measurement no longer keeps the OSD (a 4K pass) up.
func TestAutoBeamQuitAfterAndOSDFade(t *testing.T) {
	old := osdLinger
	osdLinger = 50 * time.Millisecond
	defer func() { osdLinger = old }()
	c := config.Default()
	c.Diag.AutoBeam, c.Diag.QuitAfter = true, 400*time.Millisecond
	w := &suiteWindow{}
	start := time.Now()
	r := readyRenderer{&atomic.Int64{}}
	done, err := Run(context.Background(), w, r, Capabilities{StateObserver: w, Audio: r}, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("quit-after took %s", took)
	}
	if !w.beamOn.Load() {
		t.Fatal("auto-beam never turned the beam on")
	}
	if !w.osdHidden.Load() {
		t.Fatal("OSD stayed visible while only A/V drift, misses and phase source changed")
	}
}
