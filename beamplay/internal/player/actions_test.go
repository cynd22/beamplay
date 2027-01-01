package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These expected results pin the pre-extraction OR batch rule, including
// requests that combine to a third action and requests that combine to no-op.
func TestControlPollIntentOrdering(t *testing.T) {
	for _, tc := range []struct {
		name       string
		requests   []control.Request
		preset     int
		bloom      float64
		generation uint64
		quit       bool
	}{
		{"preset before tune despite request order", []control.Request{{Cmd: "tune", Code: f(3)}, {Cmd: "preset", Index: control.Line(1)}}, 1, .02, 1, false},
		{"presets OR to third", []control.Request{{Cmd: "preset", Index: control.Line(0)}, {Cmd: "preset", Index: control.Line(1)}}, 2, 0, 1, false},
		{"tune codes OR to bloom", []control.Request{{Cmd: "tune", Code: f(1)}, {Cmd: "tune", Code: f(2)}}, 0, .02, 0, false},
		{"invalid merged tune is no-op", []control.Request{{Cmd: "tune", Code: f(17)}, {Cmd: "tune", Action: "reset"}}, 0, 0, 0, false},
		{"seek then deferred preset reanchors", []control.Request{{Cmd: "preset", Index: control.Line(1)}, {Cmd: "seek", To: f(80)}}, 1, 0, 2, false},
		{"quit still applies deferred actions", []control.Request{{Cmd: "tune", Code: f(3)}, {Cmd: "quit"}}, 0, .02, 0, true},
		{"failed requests add no intents", []control.Request{{Cmd: "preset", Index: control.Line(9)}, {Cmd: "tune", Code: f(21)}}, 0, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(config.Default())
			m.MediaPTS = 30
			base := config.Default()
			base.BeamBloom = 0
			m.compare = &compareState{names: []string{"a", "b", "c"}}
			m.tune = newTuneState([]config.Config{base, base, base})
			cc := &controlConn{out: make(chan []byte, 256)}
			srv := &ControlServer{in: make(chan controlMsg, 64)}
			l := &controlLoop{srv: srv, cur: cc}
			for _, req := range tc.requests {
				srv.in <- controlMsg{kind: controlCommand, conn: cc, req: req}
			}
			// A connected UI suppresses both plain preset/tune keys and audio nudges.
			e := present.Events{Keys: keyEvents('3', 'q', '='), Escape: true}
			now := time.Unix(100, 0)
			tick := l.step(&m, &e, true, now)
			if keyBindings(&e) != (keyActions{}) {
				t.Fatal("UI did not suppress builtins")
			}
			if m.compare.current != 0 || m.tune.vals[0].BeamBloom != 0 {
				t.Fatal("actions ran while draining commands")
			}
			for range tc.requests {
				var reply control.Reply
				if err := json.Unmarshal(<-cc.out, &reply); err != nil || reply.Ev != "reply" {
					t.Fatalf("reply before actions: %+v %v", reply, err)
				}
			}
			m.applyActions(tick.actions, now)
			if m.compare.current != tc.preset || m.tune.vals[tc.preset].BeamBloom != tc.bloom || m.SeekGeneration != tc.generation || m.Safety.Quit != tc.quit {
				t.Fatalf("preset=%d bloom=%g gen=%d quit=%v", m.compare.current, m.tune.vals[tc.preset].BeamBloom, m.SeekGeneration, m.Safety.Quit)
			}
			if tc.generation > 0 && m.SeekSeconds != 30 {
				t.Fatalf("deferred preset did not reanchor to media: %g", m.SeekSeconds)
			}
		})
	}
}

func TestControlPollIntentLimitAndDisconnect(t *testing.T) {
	m := NewModel(config.Default())
	m.compare = &compareState{names: []string{"a", "b", "c"}}
	cc := &controlConn{out: make(chan []byte, 256)}
	srv := &ControlServer{in: make(chan controlMsg, 64)}
	l := &controlLoop{srv: srv, cur: cc}
	for range controlMaxPerTick {
		srv.in <- controlMsg{kind: controlCommand, conn: cc, req: control.Request{Cmd: "preset", Index: control.Line(0)}}
	}
	srv.in <- controlMsg{kind: controlCommand, conn: cc, req: control.Request{Cmd: "preset", Index: control.Line(1)}}
	e := present.Events{}
	tick := l.step(&m, &e, true, time.Now())
	if tick.actions.presetNumber != 1 || len(srv.in) != 1 {
		t.Fatalf("first poll: %+v, queued %d", tick, len(srv.in))
	}
	// A disconnect in the next poll restores keys. Combine those keys with
	// already accepted socket intents using the original OR rule.
	srv.in <- controlMsg{kind: controlDisconnect, conn: cc}
	e.Keys = keyEvents('1')
	tick = l.step(&m, &e, true, time.Now())
	a := keyBindings(&e).intents()
	a.merge(tick.actions)
	if !tick.disconnected || l.connected() || a.presetNumber != 3 {
		t.Fatalf("disconnect: %+v %+v", tick, a)
	}
	m.applyActions(a, time.Now())
	if m.compare.current != 2 {
		t.Fatal(m.compare.current)
	}
}

// A shader save with an explicit path is immediate; it observes tuning
// before this poll's deferred actions, even if a nudge came first.
func TestControlPollShaderSaveBeforeDeferredTune(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	m := shaderLaunch(t, "white_nits = 140\n")
	cc := &controlConn{out: make(chan []byte, 256)}
	srv := &ControlServer{in: make(chan controlMsg, 64)}
	l := &controlLoop{srv: srv, cur: cc}
	path := filepath.Join(xdg, "beamplay", "shaders", "saved.toml")
	for _, req := range []control.Request{{Cmd: "tune", Code: f(15)}, {Cmd: "tune", Action: "save", Path: path}} {
		srv.in <- controlMsg{kind: controlCommand, conn: cc, req: req}
	}
	e := present.Events{}
	now := time.Unix(100, 0)
	tick := l.step(&m, &e, true, now)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := config.Layer(shaderUser(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	if saved.WhiteNits != 140 {
		t.Fatalf("save saw deferred nudge: %g", saved.WhiteNits)
	}
	m.applyActions(tick.actions, now)
	if m.tune.vals[0].WhiteNits != 150 {
		t.Fatal(m.tune.vals[0])
	}
}

// The protocol's subtitle representation must retain the renderer's off,
// embedded-index and sidecar encoding without importing that renderer.
func TestControlSubtitleEncodingMatchesRenderer(t *testing.T) {
	for _, i := range []int{subs.SidecarTrack, -3, -1, 0, 1, 1048576} {
		want, err := subs.TrackIndex(i).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		got, err := control.SubtitleIndex(i).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("track %d: %s want %s", i, got, want)
		}
	}
}
