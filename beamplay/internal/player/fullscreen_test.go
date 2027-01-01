package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"bytes"
	"context"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// goid is the calling goroutine's id (tests only: which thread made a call).
func goid() uint64 {
	var b [64]byte
	s := b[:runtime.Stack(b[:], false)]
	s = bytes.TrimPrefix(s, []byte("goroutine "))
	n, _ := strconv.ParseUint(string(s[:bytes.IndexByte(s, ' ')]), 10, 64)
	return n
}

type fullscreenCall struct {
	on            bool
	width, height int
	goroutine     uint64
}

type fakeScreen struct {
	mu      sync.Mutex
	started bool
	settled atomic.Bool
	calls   []fullscreenCall
}

func (f *fakeScreen) StartedFullscreen() bool { return f.started }
func (f *fakeScreen) SetFullscreen(on bool, width, height int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fullscreenCall{on, width, height, goid()})
	if on {
		f.settled.Store(false)
	}
	return nil
}
func (f *fakeScreen) FullscreenSettled() bool { return f.settled.Load() }
func (f *fakeScreen) Show() error             { return nil }
func (f *fakeScreen) Hide()                   {}
func (f *fakeScreen) PollEvents() (present.Events, error) {
	return present.Events{}, nil
}
func (f *fakeScreen) got() []fullscreenCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fullscreenCall(nil), f.calls...)
}

// beamModel is a fullscreen player with the beam on and qualified timing.
func beamModel(t *testing.T, c config.Config, w *fakeScreen) *Model {
	t.Helper()
	m := NewModel(c)
	m.attachScreen(w)
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.beamKey()
	if !m.Safety.Beam {
		t.Fatal("beam did not start")
	}
	return &m
}

func fullscreenCmd(t *testing.T, m *Model, on *bool, now time.Time) error {
	t.Helper()
	env := controlEnv{started: true, now: now}
	_, err := m.controlCommand(&control.Request{Cmd: "fullscreen", On: on}, &env)
	if err == nil && !env.status {
		t.Fatal("fullscreen did not ask for a status edge")
	}
	return err
}

func status(m *Model) control.Status {
	s := m.state()
	return m.controlStatus(&s, &controlEnv{}, time.Now())
}

// Esc in fullscreen (on=false): paused and beam off at once; the window
// leaves only after the beam-off frames reached the screen; windowed the
// beam stays refused (and misses are no burst); on=true returns, still
// paused, and the beam comes back by itself through the B gate once the
// window settled.
func TestFullscreenOffPausesBeamOffAndRestores(t *testing.T) {
	w := &fakeScreen{started: true}
	c := config.Default()
	c.Width, c.Height = 1600, 900
	m := beamModel(t, c, w)
	now := time.Now()
	m.presentID = 100
	if st := status(m); !st.Fullscreen || !st.Beam {
		t.Fatalf("before: %+v", st)
	}
	if err := fullscreenCmd(t, m, b(false), now); err != nil {
		t.Fatal(err)
	}
	if !m.Safety.Paused || m.Safety.Beam || m.state().Beam || !m.state().Windowed {
		t.Fatalf("not paused/beam off: %+v", m.Safety)
	}
	if st := status(m); st.Fullscreen || st.Beam || st.BeamReason != windowedReason {
		t.Fatalf("leaving status: %+v", st)
	}
	m.screenStep(now.Add(time.Millisecond), true, false)
	m.presentID = 107
	m.screenStep(now.Add(2*time.Millisecond), true, false)
	if len(w.got()) != 0 {
		t.Fatal("window left before the beam-off frames were presented")
	}
	m.presentID = 108
	m.screenStep(now.Add(3*time.Millisecond), true, false)
	if got := w.got(); len(got) != 1 || got[0].on || got[0].width != 1600 || got[0].height != 900 {
		t.Fatalf("leave call %+v", got)
	}
	// Windowed: B and the beam command are refused; misses are counted only.
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true})
	if m.Safety.Beam || m.Safety.Reason != windowedReason {
		t.Fatalf("B windowed: %+v", m.Safety)
	}
	env := controlEnv{started: true}
	if _, err := m.controlCommand(&control.Request{Cmd: "beam", On: b(true)}, &env); err == nil || err.Error() != windowedReason {
		t.Fatalf("beam windowed: %v", err)
	}
	for i := range 40 {
		m.Events(present.Events{TimingReady: true, Missed: uint64(10 * (i + 1)), Feedback: present.Feedback{TimestampNS: int64(i+1) * 1e6}})
	}
	if m.Safety.Reason != windowedReason {
		t.Fatalf("windowed misses tripped safety: %q", m.Safety.Reason)
	}
	// Back: one SDL call, beam still off until the window settles; paused.
	if err := fullscreenCmd(t, m, b(true), now); err != nil {
		t.Fatal(err)
	}
	if got := w.got(); len(got) != 2 || !got[1].on {
		t.Fatalf("return call %+v", got)
	}
	if st := status(m); !st.Fullscreen || st.Beam || !st.Paused {
		t.Fatalf("returning status %+v", st)
	}
	m.screenStep(now, true, false)
	if m.Safety.Beam || !m.state().Windowed {
		t.Fatal("beam back before the window settled")
	}
	w.settled.Store(true)
	m.screenStep(now, true, false) // settles
	m.screenStep(now, true, false) // gate open: beam returns
	if !m.Safety.Beam || !m.state().Beam || m.state().Windowed || !m.Safety.Paused {
		t.Fatalf("after return: %+v", m.Safety)
	}
	if st := status(m); !st.Fullscreen || !st.Beam || !st.Paused {
		t.Fatalf("final status %+v", st)
	}
}

// The return waits for the normal readiness gate too (timing requalifying
// after the window), and a beam that was off stays off.
func TestFullscreenRestoreWaitsForGateAndRemembersOff(t *testing.T) {
	w := &fakeScreen{started: true}
	m := beamModel(t, config.Default(), w)
	now := time.Now()
	fullscreenCmd(t, m, nil, now) // toggle: leave
	m.screenStep(now.Add(leaveTimeout), true, false)
	if got := w.got(); len(got) != 1 || got[0].on || got[0].width != 3840 {
		t.Fatalf("toggle off %+v", got)
	}
	m.TimingReady = false
	fullscreenCmd(t, m, nil, now) // toggle: back
	w.settled.Store(true)
	m.screenStep(now, true, false)
	m.screenStep(now, true, false)
	if m.Safety.Beam {
		t.Fatal("beam returned without qualified timing")
	}
	m.TimingReady = true
	m.screenStep(now, true, false)
	if !m.Safety.Beam {
		t.Fatal("beam did not return once timing qualified")
	}
	// Beam off by the viewer, then a round trip: it stays off.
	m.beamKey()
	fullscreenCmd(t, m, b(false), now)
	m.screenStep(now.Add(leaveTimeout), true, false)
	fullscreenCmd(t, m, b(true), now)
	w.settled.Store(true)
	for range 3 {
		m.screenStep(now, true, false)
	}
	if m.Safety.Beam {
		t.Fatal("beam turned on although it was off before")
	}
	// The viewer pressing B while windowed cancels the automatic return.
	m.beamKey()
	fullscreenCmd(t, m, b(false), now)
	m.screenStep(now.Add(leaveTimeout), true, true)
	fullscreenCmd(t, m, b(true), now)
	w.settled.Store(true)
	for range 3 {
		m.screenStep(now, true, false)
	}
	if m.Safety.Beam {
		t.Fatal("beam returned after the viewer took over B")
	}
}

// on=true before the window actually left cancels the leave: no SDL call,
// and the beam comes back. Repeated on=false is idempotent (one call).
func TestFullscreenCancelAndIdempotence(t *testing.T) {
	w := &fakeScreen{started: true}
	m := beamModel(t, config.Default(), w)
	now := time.Now()
	fullscreenCmd(t, m, b(false), now)
	fullscreenCmd(t, m, b(true), now)
	m.screenStep(now.Add(time.Second), true, false)
	if len(w.got()) != 0 || !m.Safety.Beam || !m.Safety.Paused {
		t.Fatalf("cancelled leave: calls %v beam %v", w.got(), m.Safety.Beam)
	}
	fullscreenCmd(t, m, b(false), now)
	m.screenStep(now.Add(leaveTimeout), true, false)
	fullscreenCmd(t, m, b(false), now)
	m.screenStep(now.Add(2*leaveTimeout), true, false)
	if got := w.got(); len(got) != 1 {
		t.Fatalf("repeated off made %d calls", len(got))
	}
	if err := fullscreenCmd(t, m, b(false), now); err != nil {
		t.Fatal(err)
	}
	env := controlEnv{started: false}
	if _, err := m.controlCommand(&control.Request{Cmd: "fullscreen", On: b(true)}, &env); err == nil {
		t.Fatal("fullscreen accepted before start")
	}
}

// the return to fullscreen did not land on the beam output (KWin kept
// the window on the other monitor). After returnTimeout the player goes
// back to a window and says so in the status message, does not exit, and
// keeps the beam off; a later on=true tries again and the beam returns
// once that one settles.
func TestFullscreenReturnTimesOutWindowed(t *testing.T) {
	w := &fakeScreen{started: true}
	c := config.Default()
	c.Output, c.Width, c.Height = "DP-1", 1600, 900
	m := beamModel(t, c, w)
	now := time.Now()
	fullscreenCmd(t, m, b(false), now)
	m.screenStep(now.Add(leaveTimeout), true, false)
	ret := now.Add(time.Second)
	fullscreenCmd(t, m, b(true), ret)
	m.screenStep(ret.Add(returnTimeout-time.Millisecond), true, false)
	if got := w.got(); len(got) != 2 || !status(m).Fullscreen {
		t.Fatalf("gave up early: calls %+v", got)
	}
	m.screenStep(ret.Add(returnTimeout), true, false)
	got := w.got()
	if len(got) != 3 || got[2].on || got[2].width != 1600 || got[2].height != 900 {
		t.Fatalf("no way back to a window: %+v", got)
	}
	st := status(m)
	if st.Fullscreen || st.Beam || !strings.Contains(st.Message, "not on DP-1") || m.Safety.Quit || m.Blocked != "" {
		t.Fatalf("after timeout: %+v quit %t blocked %q", st, m.Safety.Quit, m.Blocked)
	}
	for range 3 {
		m.screenStep(ret.Add(3*returnTimeout), true, false)
	}
	if len(w.got()) != 3 || m.Safety.Beam {
		t.Fatal("windowed after the timeout: more calls or the beam")
	}
	// Try again; this time it lands.
	again := ret.Add(10 * time.Second)
	fullscreenCmd(t, m, b(true), again)
	if strings.Contains(status(m).Message, "fullscreen failed") {
		t.Fatal("the old failure still shows while retrying")
	}
	w.settled.Store(true)
	m.screenStep(again, true, false)
	m.screenStep(again, true, false)
	if !m.Safety.Beam || !status(m).Fullscreen || len(w.got()) != 4 {
		t.Fatalf("retry: beam %t calls %+v", m.Safety.Beam, w.got())
	}
}

// A player opened windowed: on=false still pauses and turns the beam off
// (no window call), on=true is refused, and the beam gate is untouched.
func TestFullscreenOpenedWindowed(t *testing.T) {
	w := &fakeScreen{started: false}
	m := beamModel(t, config.Default(), w)
	if err := fullscreenCmd(t, m, b(false), time.Now()); err != nil {
		t.Fatal(err)
	}
	if !m.Safety.Paused || m.Safety.Beam || status(m).Fullscreen {
		t.Fatalf("windowed player: %+v", m.Safety)
	}
	if err := fullscreenCmd(t, m, b(true), time.Now()); err == nil {
		t.Fatal("on=true accepted by a windowed player")
	}
	m.beamKey()
	if !m.Safety.Beam || len(w.got()) != 0 {
		t.Fatalf("beam gate changed: beam %v calls %v", m.Safety.Beam, w.got())
	}
}

// Through RunControlled: the SDL window calls happen on the input loop's
// goroutine (the one calling PollEvents), never on the renderer's; status
// carries fullscreen; presents advancing let the window leave.
type screenRunWindow struct {
	fakeControlWindow
	fakeScreen
	polls    atomic.Uint64
	pollGoid atomic.Uint64
}

func (w *screenRunWindow) Show() error { return nil }
func (w *screenRunWindow) Hide()       {}
func (w *screenRunWindow) PollEvents() (present.Events, error) {
	w.pollGoid.Store(goid())
	n := w.polls.Add(1)
	return present.Events{Presented: true, Feedback: present.Feedback{PresentID: n}}, nil
}

type goidRenderer struct {
	fakeControlSource
	id atomic.Uint64
}

func (r *goidRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], _ chan<- Status) {
	r.id.Store(goid())
	<-ctx.Done()
}

func TestFullscreenCallsOnInputThread(t *testing.T) {
	path := controlSocketPath(t)
	srv, err := ListenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	w := &screenRunWindow{}
	w.started = true
	r := &goidRenderer{fakeControlSource: fakeControlSource{audio: &fakeControlAudio{}}}
	c := dialControl(t, path)
	result := make(chan error, 1)
	cfg := config.Default()
	cfg.Width, cfg.Height = 0, 0
	go func() {
		_, err := RunControlled(context.Background(), w, r, Capabilities{Control: r, Plan: r.Plan, Fullscreen: w}, cfg, nil, srv)
		result <- err
	}()
	c.next("hello")
	if st := c.next("status"); st["fullscreen"] != true {
		t.Fatalf("status %v", st)
	}
	c.send(`{"cmd":"fullscreen","on":false,"id":1}`)
	if rep := c.next("reply"); rep["ok"] != true {
		t.Fatalf("reply %v", rep)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(w.got()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	for {
		st := c.next("status")
		if st["fullscreen"] == false && st["paused"] == true && st["beam"] == false {
			break
		}
	}
	got := w.got()
	if len(got) != 1 || got[0].on || got[0].width != 1280 || got[0].height != 720 {
		t.Fatalf("calls %+v", got)
	}
	if got[0].goroutine != w.pollGoid.Load() || got[0].goroutine == r.id.Load() {
		t.Fatalf("SetFullscreen on goroutine %d; input %d, renderer %d", got[0].goroutine, w.pollGoid.Load(), r.id.Load())
	}
	c.send(`{"cmd":"quit"}`)
	if x := c.next("exit"); x["reason"] != "quit" {
		t.Fatalf("exit %v", x)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
