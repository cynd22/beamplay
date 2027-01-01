package player

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/present"
)

type startupWindow struct {
	ready, escape, hidden atomic.Bool
	polls                 atomic.Int32
}

func (*startupWindow) Show() error          { return nil }
func (w *startupWindow) Hide()              { w.hidden.Store(true) }
func (w *startupWindow) StartupReady() bool { return w.ready.Load() }
func (w *startupWindow) PollEvents() (present.Events, error) {
	w.polls.Add(1)
	if w.escape.Load() {
		return present.Events{Keys: keyEvents(present.KeyEscape)}, nil
	}
	return present.Events{}, nil
}

type startupRenderer struct {
	calls   atomic.Int32
	entered chan struct{}
}

func (r *startupRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], _ chan<- Status) {
	r.calls.Add(1)
	close(r.entered)
	<-ctx.Done()
}

type startupResult struct {
	done <-chan struct{}
	err  error
}

func runStartupFixture(w *startupWindow, r *startupRenderer) <-chan startupResult {
	result := make(chan startupResult, 1)
	go func() {
		done, err := Run(context.Background(), w, r, Capabilities{Startup: w}, config.Default(), nil)
		result <- startupResult{done, err}
	}()
	return result
}
func awaitStartupReturn(t *testing.T, results <-chan startupResult) {
	t.Helper()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatal(result.err)
		}
		select {
		case <-result.done:
		case <-time.After(time.Second):
			t.Fatal("renderer completion did not close")
		}
	case <-time.After(time.Second):
		t.Fatal("input stopped during startup")
	}
}
func TestStartupEscBeforeReadyDoesNotStartRenderer(t *testing.T) {
	w := &startupWindow{}
	w.escape.Store(true)
	r := &startupRenderer{entered: make(chan struct{})}
	awaitStartupReturn(t, runStartupFixture(w, r))
	if r.calls.Load() != 0 || !w.hidden.Load() {
		t.Fatalf("calls=%d hidden=%t", r.calls.Load(), w.hidden.Load())
	}
}
func TestStartupWaitPumpsInputThenStartsOnce(t *testing.T) {
	w := &startupWindow{}
	r := &startupRenderer{entered: make(chan struct{})}
	results := runStartupFixture(w, r)
	defer w.escape.Store(true)
	deadline := time.Now().Add(time.Second)
	for w.polls.Load() < 5 {
		if time.Now().After(deadline) {
			t.Fatal("startup did not pump input")
		}
		time.Sleep(time.Millisecond)
	}
	if r.calls.Load() != 0 {
		t.Fatal("renderer started before settled geometry")
	}
	w.ready.Store(true)
	select {
	case <-r.entered:
	case <-time.After(time.Second):
		t.Fatal("ready geometry did not start renderer")
	}
	// Several subsequent polls must not launch a second renderer.
	before := w.polls.Load()
	for w.polls.Load() < before+5 {
		if time.Now().After(deadline) {
			t.Fatal("input stopped after startup")
		}
		time.Sleep(time.Millisecond)
	}
	w.escape.Store(true)
	awaitStartupReturn(t, results)
	if r.calls.Load() != 1 || !w.hidden.Load() {
		t.Fatalf("calls=%d hidden=%t", r.calls.Load(), w.hidden.Load())
	}
}
func TestStartupTimeoutBoundary(t *testing.T) {
	start := time.Unix(1, 0)
	if startupExpired(start, start.Add(startupTimeout-time.Nanosecond)) {
		t.Fatal("early timeout")
	}
	if !startupExpired(start, start.Add(startupTimeout)) {
		t.Fatal("missing timeout at deadline")
	}
}

func TestStartupBeamRequiresSteadyPicturePresents(t *testing.T) {
	m := NewModel(config.Default())
	m.MediaReady, m.BeamAllowed = true, true
	m.startupBeam.begin(10)
	at := int64(time.Second)
	index := uint64(100)
	for id := uint64(1); id < 600; id++ {
		at += int64(time.Second / 240)
		index++
		if id == 181 {
			index++
		} // the retained early startup miss
		e := present.Events{TimingReady: true, Presented: true, Keys: keyEvents('b'), TargetMSC: index + 1,
			Feedback: present.Feedback{PresentID: id, VblankIndex: index, TimestampNS: at, HardwareClock: true, VSync: true}}
		m.Events(e)
		if id <= 181 && (m.TimingReady || m.Safety.Beam) {
			t.Fatalf("early beam at %d", id)
		}
		if id == 400 && m.TimingReady {
			t.Fatal("miss did not restart settling interval")
		}
		if id == 450 && (!m.TimingReady || !m.startupBeam.ready) {
			t.Fatal("steady startup never qualified")
		}
	}
	// Qualification alone never presses B; a later miss still follows the
	// normal safety rule, with no automatic re-arm supplied by this gate.
	m.Safety.Beam = false
	m.Events(present.Events{TimingReady: true})
	if m.Safety.Beam {
		t.Fatal("startup gate enabled beam itself")
	}
}

func TestStartupBeamRejectsDiscardAndTimingLoss(t *testing.T) {
	for _, mode := range []string{"discard", "timing", "discontinuity"} {
		t.Run(mode, func(t *testing.T) {
			g := startupBeam{}
			g.begin(1)
			for id := uint64(1); id <= 300; id++ {
				f := present.Feedback{PresentID: id, VblankIndex: id, TimestampNS: int64(time.Second) + int64(id)*int64(time.Second/240), HardwareClock: true, VSync: true}
				e := present.Events{TimingReady: true, Presented: true, Feedback: f}
				if id == 180 {
					switch mode {
					case "discard":
						e.Feedback.Discarded = true
					case "timing":
						e.TimingReady = false
					case "discontinuity":
						e.Feedback.Discontinuity = true
					}
				}
				if g.observe(&e) {
					t.Fatalf("qualified despite %s at %d", mode, id)
				}
			}
		})
	}
}

func TestStartupBeamCannotQualifyOverBlack(t *testing.T) {
	g := startupBeam{required: true}
	e := present.Events{TimingReady: true, Presented: true, Feedback: present.Feedback{PresentID: 500, VblankIndex: 500, TimestampNS: int64(10 * time.Second), HardwareClock: true, VSync: true}}
	if g.observe(&e) {
		t.Fatal("qualified before first decoded picture")
	}
	g.begin(501)
	if g.observe(&e) {
		t.Fatal("old black-frame feedback qualified startup")
	}
}

func TestStartupBeamMissAfterThresholdInSameBatch(t *testing.T) {
	g := startupBeam{}
	g.begin(1)
	feedback := func(id, index uint64) present.Feedback {
		return present.Feedback{PresentID: id, VblankIndex: index, TimestampNS: int64(time.Second) + int64(index-1)*int64(5*time.Millisecond), HardwareClock: true, VSync: true}
	}
	for id := uint64(1); id <= 200; id++ {
		e := present.Events{TimingReady: true, Presented: true, Feedback: feedback(id, id)}
		if g.observe(&e) {
			t.Fatal("early qualification")
		}
	}
	e := present.Events{TimingReady: true, Presented: true, FeedbackCount: 2}
	e.Feedbacks[0], e.Feedbacks[1] = feedback(201, 201), feedback(202, 203)
	if g.observe(&e) {
		t.Fatal("qualified before considering newest miss in batch")
	}
}

func TestStartupBeamTrailingDiscardInLongBatch(t *testing.T) {
	g := startupBeam{}
	g.begin(1)
	feedback := func(id uint64) present.Feedback {
		return present.Feedback{PresentID: id, VblankIndex: id, TimestampNS: int64(time.Second) + int64(id-1)*int64(5*time.Millisecond), HardwareClock: true, VSync: true}
	}
	for id := uint64(1); id <= 200; id++ {
		e := present.Events{TimingReady: true, Presented: true, Feedback: feedback(id)}
		if g.observe(&e) {
			t.Fatal("early qualification")
		}
	}
	e := present.Events{TimingReady: true, Presented: true, FeedbackCount: 10}
	for i := 0; i < e.FeedbackCount; i++ {
		e.Feedbacks[i] = feedback(uint64(201 + i))
	}
	e.Feedbacks[9].Discarded = true
	e.Feedback = e.Feedbacks[9]
	if g.observe(&e) {
		t.Fatal("qualified despite trailing discard beyond the former eight-record limit")
	}
}
