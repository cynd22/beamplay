package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

type faultsSubtitleErrorRun struct {
	reviewWindow
	phase     atomic.Int32
	seek      atomic.Pointer[Snapshot]
	errorSent atomic.Bool
	status    chan<- Status
}

func (f *faultsSubtitleErrorRun) PollEvents() (present.Events, error) {
	e := present.Events{TimingReady: true, MeasuredHz: 240}
	switch f.phase.Load() {
	case 0:
		e.Keys = keyEvents('b')
	case 1:
		// The renderer publishes no more frame status after the error, so an
		// empty channel proves the input owner consumed the error message.
		if f.errorSent.Load() && len(f.status) == 0 {
			e.Keys = keyEvents(present.KeyRight)
			f.phase.Store(3)
		}
	case 4:
		e.Keys = keyEvents(present.KeyEscape)
	}
	return e, nil
}

func (f *faultsSubtitleErrorRun) StateChanged(s Snapshot) {
	switch f.phase.Load() {
	case 0:
		if s.Beam {
			f.phase.Store(1)
		}
	case 3:
		copy := s
		f.seek.Store(&copy)
		f.phase.Store(4)
	}
}

func (f *faultsSubtitleErrorRun) Run(ctx context.Context, snaps *atomic.Pointer[Snapshot], status chan<- Status) {
	r := &NativeRenderer{}
	for f.phase.Load() == 0 {
		r.publish(status, Status{Message: "playing", Ready: true, BeamAllowed: true, MediaPTS: 600})
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Millisecond):
		}
	}
	// The real subtitle switcher's failure callback in serveRequests publishes
	// exactly this message-only Status. Make its loader's first call fail.
	sw := newSubSwitch(ctx, func(context.Context, media.SubtitleStream, subs.Config) (*subs.Renderer, error) {
		return nil, errors.New("injected subtitle read failure")
	}, []media.SubtitleStream{{Index: 0, Stream: 1, ASS: true}}, subs.Config{})
	defer sw.close()
	failed := false
	env := subEnv{log: io.Discard, w: 320, h: 240, failed: func(msg string) {
		f.status = status
		r.publish(status, Status{Message: msg, Notification: true})
		f.errorSent.Store(true)
		failed = true
	}}
	sw.step(nil, &subRequest{track: 0}, env)
	for !failed {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Millisecond):
		}
		sw.step(nil, nil, env)
	}
	// Leave a gap before the next normal frame status, as a slow acquisition
	// or source-frame render can. The input must keep the old media position.
	<-ctx.Done()
}

func TestSubtitleErrorDoesNotResetSeekPosition(t *testing.T) {
	f := &faultsSubtitleErrorRun{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done, err := Run(ctx, f, f, Capabilities{StateObserver: f}, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	s := f.seek.Load()
	if s == nil {
		t.Fatalf("did not reach seek after injected subtitle failure: phase=%d", f.phase.Load())
	}
	if s.SeekSeconds != 610 {
		t.Fatalf("right arrow after subtitle read failure sought to %g s, want 610 s from the unchanged 600 s position (beam=%t)", s.SeekSeconds, s.Beam)
	}
}
