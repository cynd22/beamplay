package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// controlSocketPath is a temp socket path short enough for sun_path (108
// bytes); the project's TMPDIR can be too deep for it.
func controlSocketPath(t *testing.T) string {
	testenv.RequireLocalSocket(t)
	t.Helper()
	dir := t.TempDir()
	if len(dir) > 80 {
		var err error
		if dir, err = os.MkdirTemp("/tmp", "bpctl"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	return filepath.Join(dir, "c.sock")
}

func TestControlDropsShutdownSummary(t *testing.T) {
	for _, drops := range []int{0, 3} {
		t.Run(fmt.Sprint(drops), func(t *testing.T) {
			s, err := ListenControl(controlSocketPath(t))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			// Two connections share the total even after one disconnects.
			for range 2 {
				cc := &controlConn{out: make(chan []byte, 1), dropped: &s.dropped}
				cc.send([]byte("queued"))
				for range drops {
					cc.send([]byte("lost"))
				}
			}
			log, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			old := os.Stderr
			os.Stderr = log
			defer func() { os.Stderr = old }()
			s.Close()
			s.Close()
			got, err := os.ReadFile(log.Name())
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if drops != 0 {
				want = fmt.Sprintf("event=control_drops count=%d\n", 2*drops)
			}
			if string(got) != want {
				t.Fatalf("summary %q, want %q", got, want)
			}
		})
	}
}

type controlClient struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func dialControl(t *testing.T, path string) *controlClient {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &controlClient{t: t, conn: c, r: bufio.NewReader(c)}
}

func (c *controlClient) send(line string) {
	c.t.Helper()
	if _, err := c.conn.Write([]byte(line + "\n")); err != nil {
		c.t.Fatal(err)
	}
}

// next returns the next event, skipping status lines unless asked for.
func (c *controlClient) next(ev string) map[string]any {
	c.t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		line, err := c.r.ReadBytes('\n')
		if err != nil {
			c.t.Fatalf("waiting for %s: %v", ev, err)
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			c.t.Fatalf("bad line %q: %v", line, err)
		}
		if m["ev"] == ev {
			return m
		}
	}
}

type fakeControlAudio struct {
	offset, base float64
	device       string
	gain         atomic.Uint64
	gains        atomic.Int64
}

func (*fakeControlAudio) UpdateClock(audio.Clock) {}
func (a *fakeControlAudio) Status() audio.PlaybackStatus {
	return audio.PlaybackStatus{DeviceOffset: a.offset, BaseOffset: a.base, DeviceName: a.device}
}
func (*fakeControlAudio) CloseAsync() <-chan struct{} { c := make(chan struct{}); close(c); return c }
func (*fakeControlAudio) RequestDeviceChange()        {}
func (a *fakeControlAudio) SetOffset(s float64)       { a.offset = math.Max(-10, math.Min(10, s)) }
func (a *fakeControlAudio) Nudge(s float64)           { a.offset = math.Max(-10, math.Min(10, a.offset+s)) }
func (a *fakeControlAudio) RebaseOffset(name string, value float64) error {
	if name == "" || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 10 {
		return errors.New("audio device changed or invalid offset")
	}
	if name == a.device {
		a.base = value
	} else {
		a.offset = a.base
	}
	return nil
}
func (a *fakeControlAudio) SetGain(g float64) { a.gain.Store(math.Float64bits(g)); a.gains.Add(1) }

type fakeControlSource struct{ audio Audio }

func (fakeControlSource) MediaFile() string      { return "/clips/film.mkv" }
func (fakeControlSource) MediaDuration() float64 { return 120 }
func (s fakeControlSource) ControlAudio() Audio  { return s.audio }
func (fakeControlSource) Plan() *PlanInfo        { return &PlanInfo{FPH: "5/2", CRTHz: 96} }
func (fakeControlSource) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], _ chan<- Status) {
	<-ctx.Done()
}

type fakeControlWindow struct {
	mu      sync.Mutex
	forward bool
	queued  []present.InputEvent
	cursor  []bool
}

func (w *fakeControlWindow) SetInputForward(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.forward = on
	w.queued = nil
}
func (w *fakeControlWindow) DrainInput(out []present.InputEvent) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := copy(out, w.queued)
	w.queued = w.queued[n:]
	return n
}
func (w *fakeControlWindow) SetCursorVisible(v bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cursor = append(w.cursor, v)
}
func (w *fakeControlWindow) push(e present.InputEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.forward {
		w.queued = append(w.queued, e)
	}
}

// stepUntil runs control ticks until cond holds (or fails after 3 s).
func stepUntil(t *testing.T, l *controlLoop, m *Model, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("control loop condition not reached")
		}
		var e present.Events
		l.step(m, &e, true, time.Now())
		time.Sleep(time.Millisecond)
	}
}

// stepRead runs control ticks until the client reads an ev event.
func stepRead(t *testing.T, l *controlLoop, m *Model, c *controlClient, ev string) map[string]any {
	t.Helper()
	got := make(chan map[string]any, 1)
	go func() { got <- c.next(ev) }()
	var r map[string]any
	stepUntil(t, l, m, func() bool {
		select {
		case r = <-got:
			return true
		default:
			return false
		}
	})
	return r
}

func newTestControl(t *testing.T) (*ControlServer, *controlLoop, *fakeControlWindow, *fakeControlAudio, string) {
	t.Helper()
	path := controlSocketPath(t)
	srv, err := ListenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	a := &fakeControlAudio{}
	w := &fakeControlWindow{}
	src := fakeControlSource{audio: a}
	l := newControlLoop(srv, Capabilities{Control: src, Plan: src.Plan, ControlWindow: w})
	return srv, l, w, a, path
}

func TestControlSocketRoundTrip(t *testing.T) {
	_, l, w, _, path := newTestControl(t)
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket %v %v", fi, err)
	}
	m := NewModel(config.Default())
	m.compare = &compareState{names: []string{"sd480", "trinitron"}, white: []float64{120, 100}}
	c := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	hello := c.next("hello")
	if hello["version"] != 1.0 || hello["file"] != "/clips/film.mkv" || hello["duration"] != 120.0 || hello["control_keys"] != true || hello["preset"] != 0.0 || hello["position"] != 0.0 || fmt.Sprint(hello["chapters"]) != "[]" {
		t.Fatalf("hello %v", hello)
	}
	if p, _ := hello["presets"].([]any); len(p) != 2 || p[0] != "sd480" {
		t.Fatalf("presets %v", hello["presets"])
	}
	if !w.forward {
		t.Fatal("input forwarding not on while connected")
	}
	c.send(`{"cmd":"pause","id":7,"extra":"ignored"}`)
	var reply map[string]any
	done := make(chan struct{})
	go func() { reply = c.next("reply"); close(done) }()
	stepUntil(t, l, &m, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	if reply["id"] != 7.0 || reply["ok"] != true || !m.Safety.Paused {
		t.Fatalf("reply %v paused %v", reply, m.Safety.Paused)
	}
	for _, tc := range []struct{ line, err string }{
		{`{"cmd":"warp","id":"a"}`, "unknown cmd warp"},
		{`{"cmd":"load","path":"/x","id":1}`, "load unavailable"},
		{`{"cmd":"sub_track","index":null,"id":2}`, "subtitle switching unavailable"},
		{`{"cmd":"audio_track","index":1,"id":3}`, "no audio"},
		{`{"cmd":"chapter","by":1,"id":4}`, "no chapters"},
		{`not json`, "bad json"},
	} {
		c.send(tc.line)
		done := make(chan map[string]any, 1)
		go func() { done <- c.next("reply") }()
		var r map[string]any
		stepUntil(t, l, &m, func() bool {
			select {
			case r = <-done:
				return true
			default:
				return false
			}
		})
		if r["ok"] != false || !strings.HasPrefix(r["error"].(string), tc.err) {
			t.Errorf("%s: %v", tc.line, r)
		}
	}
	// Forwarded input reaches the client.
	w.push(present.InputEvent{Kind: present.InputKey, Name: "Space", Mods: present.ModShift | present.ModCtrl})
	w.push(present.InputEvent{Kind: present.InputDown, Button: 1, X: 10, Y: 20, TimestampNS: 1234567890123456})
	got := make(chan [2]map[string]any, 1)
	go func() { got <- [2]map[string]any{c.next("key"), c.next("mouse")} }()
	var ev [2]map[string]any
	stepUntil(t, l, &m, func() bool {
		select {
		case ev = <-got:
			return true
		default:
			return false
		}
	})
	if ev[0]["key"] != "Space" || ev[0]["repeat"] != false {
		t.Fatalf("key %v", ev[0])
	}
	if mods, _ := ev[0]["mods"].([]any); len(mods) != 2 || mods[0] != "shift" || mods[1] != "ctrl" {
		t.Fatalf("mods %v", ev[0]["mods"])
	}
	if ev[1]["kind"] != "down" || ev[1]["button"] != 1.0 || ev[1]["x"] != 10.0 || ev[1]["y"] != 20.0 || ev[1]["timestamp_ns"] != 1234567890123456.0 {
		t.Fatalf("mouse %v", ev[1])
	}
	c.conn.Close()
	stepUntil(t, l, &m, func() bool { return !l.connected() })
	if w.forward {
		t.Fatal("forwarding left on after disconnect")
	}
}

func TestControlPointerLeaveFollowsPendingMotion(t *testing.T) {
	_, l, w, _, path := newTestControl(t)
	m := NewModel(config.Default())
	c := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	// A throttled move must be flushed before leave, never after it: a late
	// move would start a new UI dwell with the pointer already elsewhere.
	l.lastMove = time.Now()
	l.forward(&present.InputEvent{Kind: present.InputMove, X: 100, Y: 200}, l.lastMove)
	if !l.movePending {
		t.Fatal("expected a throttled move")
	}
	w.push(present.InputEvent{Kind: present.InputLeave})
	move := stepRead(t, l, &m, c, "mouse")
	leave := c.next("mouse")
	if move["kind"] != "move" || move["x"] != 100.0 || move["y"] != 200.0 {
		t.Fatalf("pending move: %v", move)
	}
	if leave["kind"] != "leave" || l.movePending {
		t.Fatalf("leave: %v, pending motion: %v", leave, l.movePending)
	}
}

func TestControlSecondClientRefused(t *testing.T) {
	_, l, _, _, path := newTestControl(t)
	m := NewModel(config.Default())
	first := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	first.next("hello")
	second := dialControl(t, path)
	if e := second.next("error"); e["error"] != "busy" {
		t.Fatalf("second client got %v", e)
	}
	if _, err := second.r.ReadByte(); err == nil {
		t.Fatal("second client not closed")
	}
	// The first client still works; after it leaves a new one is accepted.
	first.send(`{"cmd":"status","id":1}`)
	if r := stepRead(t, l, &m, first, "reply"); r["ok"] != true {
		t.Fatalf("first client after refusal: %v", r)
	}
	first.conn.Close()
	stepUntil(t, l, &m, func() bool { return !l.connected() })
	third := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	third.next("hello")
}

func TestControlStaleAndLiveSocketPaths(t *testing.T) {
	path := controlSocketPath(t)
	// A stale socket: its listener died without unlinking.
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	ln.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("stale socket not left behind", err)
	}
	srv, err := ListenControl(path)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	// A live one is refused and left working.
	if _, err := ListenControl(path); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("live socket not refused: %v", err)
	}
	if c, err := net.Dial("unix", path); err != nil {
		t.Fatal("live socket damaged by refused listen", err)
	} else {
		c.Close()
	}
	srv.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("socket not removed on close", err)
	}
	// Any other file is never deleted.
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListenControl(path); err == nil {
		t.Fatal("regular file accepted as socket path")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Fatal("regular file damaged")
	}
}

func f(v float64) *float64 { return &v }
func b(v bool) *bool       { return &v }

func TestControlCommandsMapToModel(t *testing.T) {
	m := NewModel(config.Default())
	m.MediaPTS = 30
	a := &fakeControlAudio{offset: .1}
	env := &controlEnv{started: true, audio: a, duration: 100}
	run := func(req control.Request) (modelActions, error) { e := *env; return m.controlCommand(&req, &e) }

	gen := m.SeekGeneration
	if _, err := run(control.Request{Cmd: "seek", To: f(50)}); err != nil || m.SeekGeneration != gen+1 || m.SeekSeconds != 50 {
		t.Fatalf("seek to: gen %d seconds %g err %v", m.SeekGeneration, m.SeekSeconds, err)
	}
	if _, err := run(control.Request{Cmd: "seek", By: f(-60)}); err != nil || m.SeekSeconds != 0 {
		t.Fatalf("seek by below zero: %g %v", m.SeekSeconds, err)
	}
	if _, err := run(control.Request{Cmd: "seek", To: f(500)}); err != nil || m.SeekSeconds != 100-controlSeekEndMargin {
		t.Fatalf("seek past end: %g %v", m.SeekSeconds, err)
	}
	if _, err := run(control.Request{Cmd: "seek"}); err == nil {
		t.Fatal("seek without to/by accepted")
	}
	if _, err := run(control.Request{Cmd: "seek", To: f(1), By: f(1)}); err == nil {
		t.Fatal("seek with to and by accepted")
	}

	run(control.Request{Cmd: "pause"})
	if !m.Safety.Paused {
		t.Fatal("pause toggle")
	}
	run(control.Request{Cmd: "pause", Paused: b(true)})
	if !m.Safety.Paused {
		t.Fatal("pause paused=true unpaused")
	}
	run(control.Request{Cmd: "pause", Paused: b(false)})
	if m.Safety.Paused {
		t.Fatal("pause paused=false")
	}

	for _, tc := range [][2]float64{{.5, .5}, {-2, 0}, {9, 1}, {1.5, 1}, {1, 1}, {0, 0}} {
		if _, err := run(control.Request{Cmd: "volume", Level: f(tc[0])}); err != nil || m.Volume != tc[1] {
			t.Errorf("volume %g -> %g (%v), want %g", tc[0], m.Volume, err, tc[1])
		}
	}
	if _, err := run(control.Request{Cmd: "volume"}); err == nil {
		t.Fatal("volume without level accepted")
	}
	run(control.Request{Cmd: "volume", Level: f(.8)})
	run(control.Request{Cmd: "mute"})
	if !m.Muted {
		t.Fatal("mute toggle")
	}
	m.applyGain(a)
	if math.Float64frombits(a.gain.Load()) != 0 {
		t.Fatal("mute did not zero the gain")
	}
	run(control.Request{Cmd: "mute", Muted: b(false)})
	m.applyGain(a)
	m.applyGain(a)
	if math.Float64frombits(a.gain.Load()) != .8 || a.gains.Load() != 2 {
		t.Fatalf("unmute gain %g after %d calls", math.Float64frombits(a.gain.Load()), a.gains.Load())
	}

	run(control.Request{Cmd: "audio_offset", By: f(.05)})
	if math.Abs(a.offset-.15) > 1e-12 {
		t.Fatalf("audio_offset by: %g", a.offset)
	}
	run(control.Request{Cmd: "audio_offset", To: f(-.2)})
	if math.Abs(a.offset+.2) > 1e-12 {
		t.Fatalf("audio_offset to: %g", a.offset)
	}
	run(control.Request{Cmd: "audio_offset", To: f(50)})
	if a.offset != 10 {
		t.Fatalf("audio_offset not clamped: %g", a.offset)
	}
	noAudio := controlEnv{started: true}
	if _, err := m.controlCommand(&control.Request{Cmd: "audio_offset", By: f(1)}, &noAudio); err == nil {
		t.Fatal("audio_offset without audio accepted")
	}

	// Beam: refused with the reason until the B key's gate opens.
	m.TimingReason = "measuring refresh"
	if _, err := run(control.Request{Cmd: "beam", On: b(true)}); err == nil || err.Error() != "measuring refresh" || m.Safety.Beam {
		t.Fatalf("beam refused: %v beam %v", err, m.Safety.Beam)
	}
	m.TimingReady, m.MediaReady, m.BeamAllowed, m.TimingReason = true, true, true, ""
	e := *env
	if _, err := m.controlCommand(&control.Request{Cmd: "beam"}, &e); err != nil || !m.Safety.Beam || !e.beam {
		t.Fatalf("beam toggle on: %v %v %v", err, m.Safety.Beam, e.beam)
	}
	run(control.Request{Cmd: "beam", On: b(true)})
	if !m.Safety.Beam {
		t.Fatal("beam on=true toggled off")
	}
	run(control.Request{Cmd: "beam", On: b(false)})
	if m.Safety.Beam {
		t.Fatal("beam on=false")
	}

	if _, err := run(control.Request{Cmd: "preset", Index: control.Line(0)}); err == nil {
		t.Fatal("preset outside compare accepted")
	}
	m.compare = &compareState{names: []string{"a", "b", "c"}, white: []float64{1, 2, 3}}
	if keys, err := run(control.Request{Cmd: "preset", Index: control.Line(2)}); err != nil || keys != (modelActions{presetNumber: 3}) {
		t.Fatalf("preset 2 -> %x %v", keys, err)
	}
	for _, bad := range []float64{3, -1, 1.5} {
		if _, err := run(control.Request{Cmd: "preset", Index: control.Line(bad)}); err == nil {
			t.Errorf("preset %g accepted", bad)
		}
	}
	notStarted := controlEnv{}
	if _, err := m.controlCommand(&control.Request{Cmd: "preset", Index: control.Line(1)}, &notStarted); err == nil {
		t.Fatal("preset before start accepted")
	}

	if _, err := run(control.Request{Cmd: "tune", Code: f(1)}); err == nil {
		t.Fatal("tune without tuning accepted")
	}
	m.tune = newTuneState([]config.Config{config.Default()})
	for _, tc := range []struct {
		req  control.Request
		code int
	}{{control.Request{Cmd: "tune", Code: f(3)}, 3}, {control.Request{Cmd: "tune", Action: "save"}, tuneSave}, {control.Request{Cmd: "tune", Action: "reset"}, tuneReset}} {
		if keys, err := run(tc.req); err != nil || keys != (modelActions{tuneCode: tc.code}) {
			t.Errorf("tune %+v -> %x %v", tc.req, keys, err)
		}
	}
	for _, bad := range []control.Request{{Cmd: "tune", Code: f(21)}, {Cmd: "tune", Code: f(0)}, {Cmd: "tune", Action: "boost"}, {Cmd: "tune"}} {
		if _, err := run(bad); err == nil {
			t.Errorf("tune %+v accepted", bad)
		}
	}

	var shown []bool
	cur := *env
	cur.cursor = func(v bool) { shown = append(shown, v) }
	m.controlCommand(&control.Request{Cmd: "cursor", Visible: b(true)}, &cur)
	m.controlCommand(&control.Request{Cmd: "cursor", Visible: b(false)}, &cur)
	if len(shown) != 2 || !shown[0] || shown[1] {
		t.Fatalf("cursor %v", shown)
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "cursor"}, &cur); err == nil {
		t.Fatal("cursor without visible accepted")
	}

	st := *env
	m.controlCommand(&control.Request{Cmd: "status"}, &st)
	if !st.status {
		t.Fatal("status command did not ask for a status")
	}
	run(control.Request{Cmd: "quit"})
	if !m.Safety.Quit {
		t.Fatal("quit")
	}
}

// EOF holds the last picture with eof:true; a backwards seek clears it (the
// renderer then reports the playing message again).
func TestControlEOFStatusClearsOnSeekBack(t *testing.T) {
	m := NewModel(config.Default())
	m.MediaPTS = 99
	m.Message = "END OF FILE - ESC QUITS"
	env := controlEnv{started: true, duration: 100}
	s := m.Snapshot()
	if !m.controlStatus(&s, &env, time.Now()).EOF {
		t.Fatal("eof not reported")
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "seek", By: f(-30)}, &env); err != nil {
		t.Fatal(err)
	}
	s = m.Snapshot()
	if st := m.controlStatus(&s, &env, time.Now()); st.EOF || m.SeekSeconds != 69 {
		t.Fatalf("eof %v after seek back to %g", st.EOF, m.SeekSeconds)
	}
}

// hello reports where playback is, or the --start position before the
// first frame.
func TestControlHelloPosition(t *testing.T) {
	m := NewModel(config.Default())
	m.SeekGeneration, m.SeekSeconds = 1, 1234.5
	l := &controlLoop{}
	if h := l.hello(&m); h.Position != 1234.5 {
		t.Fatalf("hello before first frame: %g", h.Position)
	}
	m.MediaPTS = 1240
	if h := l.hello(&m); h.Position != 1240 {
		t.Fatalf("hello while playing: %g", h.Position)
	}
}

// The beam command is one B press: refused (beam off, the B key's reason)
// when the gate is closed, even with the beam already latched on.
func TestControlBeamUsesBKeyGate(t *testing.T) {
	m := NewModel(config.Default())
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, false
	env := controlEnv{}
	_, err := m.controlCommand(&control.Request{Cmd: "beam", On: b(true)}, &env)
	if err == nil || err.Error() != "HARDWARE TIMING OR CADENCE NOT READY" || m.Safety.Beam {
		t.Fatalf("closed gate: %v beam %v", err, m.Safety.Beam)
	}
	key := NewModel(config.Default())
	key.TimingReady, key.MediaReady, key.BeamAllowed = true, true, false
	key.Events(present.Events{Keys: keyEvents('b'), TimingReady: true})
	if key.Safety.Reason != m.Safety.Reason || key.Safety.Beam != m.Safety.Beam {
		t.Fatalf("B key %q/%v vs command %q/%v", key.Safety.Reason, key.Safety.Beam, m.Safety.Reason, m.Safety.Beam)
	}
}

// Socket intents use the same named actions as number and letter keys.
func TestControlIntentsSwitchPresetAndTune(t *testing.T) {
	m := NewModel(config.Default())
	m.compare = &compareState{names: []string{"a", "b"}, white: []float64{120, 90}}
	m.tune = newTuneState([]config.Config{config.Default(), config.Default()})
	env := controlEnv{started: true}
	keys, _ := m.controlCommand(&control.Request{Cmd: "preset", Index: control.Line(1)}, &env)
	m.applyActions(keys, time.Now())
	if m.compare.current != 1 {
		t.Fatal("preset command did not switch")
	}
	keys, _ = m.controlCommand(&control.Request{Cmd: "tune", Code: f(15)}, &env) // white up
	m.applyActions(keys, time.Now())
	if s := m.Snapshot(); !s.TuneActive || s.WhiteNits != 130 {
		t.Fatalf("tune command: active %v white %g", s.TuneActive, s.WhiteNits)
	}
}

// While a client is connected only window close survives as a
// built-in (Esc is forwarded); on disconnect the bindings return.
func TestControlForwardingSuppressesBuiltinsAndWindowCloseStillQuits(t *testing.T) {
	_, l, _, _, path := newTestControl(t)
	m := NewModel(config.Default())
	m.MediaPTS = 20
	m.tune = newTuneState([]config.Config{config.Default()})
	c := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")

	gen := m.SeekGeneration
	all := present.Events{Keys: keyEvents(' ', 'b', '5', 'o', present.KeyRight, '='), AudioDevices: present.AudioPlaybackAdded}
	e := all
	l.step(&m, &e, true, time.Now())
	if keyBindings(&e) != (keyActions{}) || e.AudioDevices != present.AudioPlaybackAdded {
		t.Fatalf("filtered events %+v", e)
	}
	m.Events(e)
	m.applyActions(keyBindings(&e).intents(), time.Now())
	if m.Safety.Paused || m.SeekGeneration != gen || m.Snapshot().TuneActive {
		t.Fatal("a built-in binding ran while connected")
	}

	// Esc is the shell's (it is forwarded as a key event): no quit.
	e = all
	e.Escape = true
	l.step(&m, &e, true, time.Now())
	m.Events(e)
	if m.Safety.Quit || keyBindings(&e).keys != 0 {
		t.Fatalf("Esc quit in control mode (keys %+v)", e.Keys)
	}

	// Window close (SDL quit, Alt+F4, the compositor) still quits.
	e = all
	e.Escape = true
	e.WindowClose = true
	l.step(&m, &e, true, time.Now())
	m.Events(e)
	if !m.Safety.Quit || keyBindings(&e).keys != 1 {
		t.Fatalf("window close did not quit while connected (keys %+v)", e.Keys)
	}

	// After disconnect Esc quits again.
	m = NewModel(config.Default())
	c.conn.Close()
	stepUntil(t, l, &m, func() bool { return !l.connected() })
	e = present.Events{Keys: keyEvents(present.KeyEscape)}
	l.step(&m, &e, true, time.Now())
	m.Events(e)
	if !m.Safety.Quit {
		t.Fatal("Esc did not quit after disconnect")
	}

	m = NewModel(config.Default())
	c.conn.Close()
	stepUntil(t, l, &m, func() bool { return !l.connected() })
	e = all
	l.step(&m, &e, true, time.Now())
	m.Events(e)
	if !m.Safety.Paused || m.SeekGeneration == 0 {
		t.Fatal("built-in bindings did not return on disconnect")
	}
}

func TestControlStatusFields(t *testing.T) {
	m := NewModel(config.Default())
	m.MediaPTS, m.missed, m.MeasuredHz = 12.5, 3, 239.96
	m.Message = "END OF FILE - ESC QUITS"
	m.Volume, m.Muted = .7, true
	m.compare = &compareState{names: []string{"a", "b"}, white: []float64{120, 90}, current: 1}
	a := &fakeControlAudio{offset: -.15, base: -.2, device: "BT headphones"}
	planConfig := m.Config
	planConfig.NominalHz = 240
	variant, err := planVariant(planConfig, media.Metadata{Width: 1920, Height: 1080,
		SAR: media.Rate{Num: 1, Den: 1}, FrameRate: media.Rate{Num: 24000, Den: 1001}, DecodePath: "software"}, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	env := controlEnv{audio: a, duration: 99, plan: &variant.info}
	s := m.Snapshot()
	st := m.controlStatus(&s, &env, time.Now())
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	json.Unmarshal(raw, &got)
	// No tuning state: the look's own knob values.
	wantTune := map[string]any{"beam_sigma": .32, "beam_bloom": 0.0, "beam_h_sigma": -1.0, "mask_size": 2.0, "mask_strength": .7, "phosphor_decay": 0.0, "black_lift": 0.0, "white_nits": 120.0, "flash_balance": 0.0}
	if !reflect.DeepEqual(got["tune"], wantTune) {
		t.Errorf("tune = %v, want %v", got["tune"], wantTune)
	}
	delete(got, "tune")
	// The source fixes in effect (none: the defaults), no layer, no failure.
	wantSource := map[string]any{"deband": false, "deband_iterations": 2.0, "deband_threshold": 48.0, "deband_radius": 16.0, "deband_grain": 32.0, "deflicker": 0.0, "deflicker_window": .5, "set": []any{}, "deband_error": ""}
	if !reflect.DeepEqual(got["source"], wantSource) {
		t.Errorf("source = %v, want %v", got["source"], wantSource)
	}
	delete(got, "source")
	want := map[string]any{"ev": "status", "position": 12.5, "duration": 99.0, "paused": false, "eof": true, "beam": false, "beam_ready": false, "beam_auto": true,
		"decode": "software", "source_rate": "24000/1001",
		"beam_reason": "hardware timing not ready", "fph": "5/2", "crt_hz": 96.0, "panel_hz": 239.96, "misses": 3.0, "volume": .7, "muted": true,
		"audio_offset": -.15, "audio_offset_base": -.2, "audio_device": "BT headphones", "preset": 1.0, "tuned": false, "white_nits": 90.0, "message": "END OF FILE - ESC QUITS", "sub_track": nil, "sidecar_subtitle": "", "audio_track": 0.0, "fullscreen": false, "look": ""}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected field %s", k)
		}
	}
	// File/replan metadata remains available without the transient OSD text.
	m.Message = ""
	env.plan = &PlanInfo{Decode: "hardware", Source: "25", FPH: "12/5", CRTHz: 100}
	updated := m.controlStatus(&s, &env, time.Now())
	if updated.Decode != "hardware" || updated.SourceRate != "25" || updated.Message != "" {
		t.Fatalf("new plan metadata without OSD: %+v", updated)
	}
	if updated.Edge() == st.Edge() {
		t.Fatal("plan metadata not an edge")
	}
	env.plan = nil
	empty := m.controlStatus(&s, &env, time.Now())
	if empty.Decode != "" || empty.SourceRate != "" {
		t.Fatalf("metadata before plan: %+v", empty)
	}
}

type controlRunWindow struct {
	fakeControlWindow
	polls     atomic.Int64
	escAt     atomic.Int64
	osdShown  atomic.Bool
	connected atomic.Bool
}

func (*controlRunWindow) Show() error { return nil }
func (*controlRunWindow) Hide()       {}
func (w *controlRunWindow) PollEvents() (present.Events, error) {
	n := w.polls.Add(1)
	if at := w.escAt.Load(); at > 0 && n >= at {
		return present.Events{Keys: keyEvents(present.KeyEscape)}, nil
	}
	return present.Events{}, nil
}
func (w *controlRunWindow) StateChanged(s Snapshot) {
	if w.connected.Load() && s.OSDVisible {
		w.osdShown.Store(true)
	}
}

// End to end through Run: hello, status at ~10 Hz with the OSD hidden,
// volume reaching the audio owner, and the exit event as the last line.
func TestRunControlledStatusAndExit(t *testing.T) {
	path := controlSocketPath(t)
	srv, err := ListenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	a := &fakeControlAudio{}
	w := &controlRunWindow{}
	c := dialControl(t, path)
	result := make(chan error, 1)
	go func() {
		r := fakeControlSource{audio: a}
		caps := Capabilities{Control: r, Plan: r.Plan, ControlWindow: w, StateObserver: w}
		_, err := RunControlled(context.Background(), w, r, caps, config.Default(), nil, srv)
		result <- err
	}()
	c.next("hello")
	first := c.next("status")
	w.connected.Store(true)
	start := time.Now()
	for range 5 {
		c.next("status")
	}
	if el := time.Since(start); el < 300*time.Millisecond || el > 2*time.Second {
		t.Fatalf("5 statuses took %s, want about 500 ms", el)
	}
	if first["fph"] != "5/2" || first["duration"] != 120.0 {
		t.Fatalf("status %v", first)
	}
	c.send(`{"cmd":"volume","level":0.4,"id":"v"}`)
	if r := c.next("reply"); r["id"] != "v" || r["ok"] != true {
		t.Fatalf("volume reply %v", r)
	}
	if st := c.next("status"); st["volume"] != .4 {
		t.Fatalf("status after volume %v", st)
	}
	if math.Float64frombits(a.gain.Load()) != .4 {
		t.Fatalf("gain %g", math.Float64frombits(a.gain.Load()))
	}
	c.send(`{"cmd":"quit"}`)
	x := c.next("exit")
	if x["reason"] != "quit" || x["error"] != "" {
		t.Fatalf("exit %v", x)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	srv.Close()
	c.conn.SetReadDeadline(time.Now().Add(time.Second))
	if rest, err := c.r.ReadBytes('\n'); err == nil {
		t.Fatalf("line after exit: %s", rest)
	}
	if w.osdShown.Load() {
		t.Fatal("bitmap OSD shown while a client was connected")
	}
}

func TestExitReasons(t *testing.T) {
	live := context.Background()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		err  error
		want string
	}{
		{live, nil, "quit"},
		{gone, nil, "signal"},
		{live, errString("player output changed: display changed; restart to re-probe"), "output_changed"},
		{live, errString("player: GPU DEVICE LOST"), "error"},
	} {
		if got := exitReason(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%v -> %s, want %s", tc.err, got, tc.want)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// play --kms (Diag.OSDWithClient): the shell's overlay cannot be seen on a
// text VT, so the player's own OSD stays while a client is connected.
func TestRunControlledKeepsOSDWithClientInDirectMode(t *testing.T) {
	path := controlSocketPath(t)
	srv, err := ListenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	w := &controlRunWindow{}
	c := dialControl(t, path)
	cfg := config.Default()
	cfg.Diag.OSDWithClient = true
	result := make(chan error, 1)
	go func() {
		r := fakeControlSource{audio: &fakeControlAudio{}}
		caps := Capabilities{Control: r, Plan: r.Plan, ControlWindow: w, StateObserver: w}
		_, err := RunControlled(context.Background(), w, r, caps, cfg, nil, srv)
		result <- err
	}()
	c.next("hello")
	c.next("status")
	w.connected.Store(true)
	for range 3 {
		c.next("status")
	}
	c.send(`{"cmd":"quit"}`)
	c.next("exit")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if !w.osdShown.Load() {
		t.Fatal("OSD hidden with a client in direct mode")
	}
}

func TestControlRebaseAudioOffset(t *testing.T) {
	m := NewModel(config.Default())
	a := &fakeControlAudio{offset: -.15, base: -.2, device: "BT"}
	env := &controlEnv{audio: a}
	value := -.15
	if _, err := m.controlCommand(&control.Request{Cmd: "audio_offset_base", Name: "BT", To: &value}, env); err != nil {
		t.Fatal(err)
	}
	if a.base != value || a.offset != value {
		t.Fatalf("rebase changed total: %+v", a)
	}
	for _, name := range []string{""} {
		if _, err := m.controlCommand(&control.Request{Cmd: "audio_offset_base", Name: name, To: &value}, env); err == nil {
			t.Fatal("wrong device accepted")
		}
	}
}
