package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type mediaErrorWindow struct {
	reviewWindow
	polls             int
	phase             *atomic.Int32
	beamOn, beamAfter atomic.Bool
	afterSeen         atomic.Bool
}

func (w *mediaErrorWindow) PollEvents() (present.Events, error) {
	w.polls++
	e := present.Events{TimingReady: true, MeasuredHz: 240, TargetMSC: uint64(w.polls)}
	if w.polls == 20 {
		e.Keys = keyEvents('b') // B, once media reports ready
	}
	if w.phase.Load() == 2 {
		e.Keys = keyEvents(present.KeyEscape)
	}
	return e, nil
}
func (w *mediaErrorWindow) StateChanged(s Snapshot) {
	switch w.phase.Load() {
	case 0:
		if s.Beam {
			w.beamOn.Store(true)
		}
	case 1:
		// Keep the latest state: a snapshot taken before the error status is
		// processed may still show the beam.
		w.afterSeen.Store(true)
		w.beamAfter.Store(s.Beam)
	}
}

type mediaErrorRenderer struct{ phase *atomic.Int32 }

func (r mediaErrorRenderer) Run(ctx context.Context, snaps *atomic.Pointer[Snapshot], status chan<- Status) {
	deadline := time.After(2 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			r.phase.Store(2)
			<-ctx.Done()
			return
		case <-time.After(time.Millisecond):
		}
		if r.phase.Load() == 0 {
			offer(status, Status{Message: "playing", Ready: true, BeamAllowed: true, FramePresented: true})
			if s := snaps.Load(); s != nil && s.Beam {
				r.phase.Store(1)
				status <- Status{Message: "MEDIA ERROR: decode failed - ESC QUITS", Ready: true, BeamAllowed: false}
				time.Sleep(20 * time.Millisecond)
				r.phase.Store(2)
			}
		}
	}
}

// A media error mid-playback must take the beam down in the input model, so
// the OSD and the renderer agree that the frozen frame is no longer strobed.
func TestMediaErrorWithdrawsBeam(t *testing.T) {
	var phase atomic.Int32
	w := &mediaErrorWindow{phase: &phase}
	done, err := Run(context.Background(), w, mediaErrorRenderer{&phase}, Capabilities{StateObserver: w}, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if !w.beamOn.Load() || !w.afterSeen.Load() || w.beamAfter.Load() {
		t.Fatalf("beam on before=%v, observed after=%v, beam after error=%v", w.beamOn.Load(), w.afterSeen.Load(), w.beamAfter.Load())
	}
}
