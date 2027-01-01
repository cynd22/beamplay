package player

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/present"
)

type reviewWindow struct{ hidden atomic.Bool }

func (*reviewWindow) Show() error { return nil }
func (w *reviewWindow) Hide()     { w.hidden.Store(true) }
func (*reviewWindow) PollEvents() (present.Events, error) {
	return present.Events{Keys: keyEvents(present.KeyEscape)}, nil
}

type reviewBlockedRenderer struct{ release chan struct{} }

func (r reviewBlockedRenderer) Run(context.Context, *atomic.Pointer[Snapshot], chan<- Status) {
	<-r.release
}

type reviewCriticalRenderer struct{ NativeRenderer }

func (r *reviewCriticalRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], status chan<- Status) {
	for range 8 {
		offer(status, Status{Message: "ordinary diagnostics"})
	}
	r.publish(status, Status{FramePresented: true})
	r.publish(status, Status{Message: "durable failure", Fatal: true})
	<-ctx.Done()
}

type reviewNoKeysWindow struct{ reviewWindow }

func (*reviewNoKeysWindow) PollEvents() (present.Events, error) { return present.Events{}, nil }

func TestReviewCriticalFirstPresentSurvivesFatalAndFullDiagnostics(t *testing.T) {
	r := &reviewCriticalRenderer{}
	w := &reviewNoKeysWindow{}
	recorded := make(chan struct{})
	returned := make(chan error, 1)
	go func() {
		_, err := Run(context.Background(), w, r, Capabilities{Critical: r}, config.Default(), func() error { close(recorded); return nil })
		returned <- err
	}()
	select {
	case err := <-returned:
		if err == nil || !strings.Contains(err.Error(), "durable failure") {
			t.Fatalf("fatal result=%v", err)
		}
		if !w.hidden.Load() {
			t.Fatal("durable fatal did not hide")
		}
	case <-time.After(time.Second):
		t.Fatal("full diagnostics lost durable fatal")
	}
	select {
	case <-recorded:
	case <-time.After(time.Second):
		t.Fatal("fatal hid durable first-present marker")
	}
}

func TestReviewCriticalStatusMergesFirstPresentAndFatal(t *testing.T) {
	r := &NativeRenderer{}
	status := make(chan Status, 8)
	for range cap(status) {
		status <- Status{Message: "ordinary"}
	}
	r.publish(status, Status{FramePresented: true})
	r.publish(status, Status{Message: "durable failure", Fatal: true})
	s := r.CriticalStatus()
	if !s.Fatal || !s.FramePresented {
		t.Fatalf("durable status lost independent events: %+v", s)
	}
	if len(status) != cap(status) {
		t.Fatal("fixture diagnostics were not saturated")
	}
}

// Esc must remain independent of native acquisition and teardown latency.
func TestReviewEscDoesNotJoinBlockedRenderer(t *testing.T) {
	w := &reviewWindow{}
	release := make(chan struct{})
	defer close(release)
	type result struct {
		done <-chan struct{}
		err  error
	}
	returned := make(chan result, 1)
	go func() {
		done, err := Run(context.Background(), w, reviewBlockedRenderer{release}, Capabilities{}, config.Default(), nil)
		returned <- result{done, err}
	}()
	select {
	case out := <-returned:
		if out.err != nil {
			t.Fatal(out.err)
		}
		if !w.hidden.Load() {
			t.Fatal("Esc returned without hiding window")
		}
		select {
		case <-out.done:
			t.Fatal("blocked renderer unexpectedly completed")
		default:
		}
	case <-time.After(time.Second):
		t.Fatal("Esc waited for blocked renderer")
	}
}

func TestReviewMissedBurstWinsOverBeamToggle(t *testing.T) {
	m := NewModel(config.Default())
	m.MediaReady, m.BeamAllowed = true, true
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true, Missed: 25, Feedback: present.Feedback{TimestampNS: 2e9}})
	if m.Safety.Beam || m.Snapshot().Beam {
		t.Fatal("same-batch beam toggle bypassed missed-present burst")
	}
	if m.Safety.Reason != "missed present burst: beam disabled" {
		t.Fatalf("reason=%q", m.Safety.Reason)
	}
}

type reviewRecordingWindow struct {
	reviewWindow
	recording <-chan struct{}
}

func (w *reviewRecordingWindow) PollEvents() (present.Events, error) {
	select {
	case <-w.recording:
		return present.Events{Keys: keyEvents(present.KeyEscape)}, nil
	default:
		return present.Events{}, nil
	}
}

type reviewPresentedRenderer struct{}

func (reviewPresentedRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], status chan<- Status) {
	status <- Status{FramePresented: true}
	<-ctx.Done()
}

// Recording first-launch state may involve slow fsync; input must keep pumping.
func TestReviewEscDuringFirstLaunchRecording(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	w := &reviewRecordingWindow{recording: entered}
	returned := make(chan error, 1)
	go func() {
		_, err := Run(context.Background(), w, reviewPresentedRenderer{}, Capabilities{}, config.Default(), func() error { close(entered); <-release; return nil })
		returned <- err
	}()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
		if !w.hidden.Load() {
			t.Fatal("recording prevented Esc hide")
		}
	case <-time.After(time.Second):
		t.Fatal("Esc blocked on first-launch recording")
	}
}
