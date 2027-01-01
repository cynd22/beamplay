package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// debandSource is a control source whose renderer reports a deband failure.
type debandSource struct {
	fakeControlSource
	failure string
}

func (s debandSource) DebandFailure() string { return s.failure }

func sourceStatusJSON(t *testing.T, l *controlLoop, m *Model) map[string]any {
	t.Helper()
	var env controlEnv
	l.fill(&env)
	s := m.state()
	var v map[string]any
	if err := json.Unmarshal(control.Line(m.controlStatus(&s, &env, time.Now())), &v); err != nil {
		t.Fatal(err)
	}
	src, ok := v["source"].(map[string]any)
	if !ok {
		t.Fatalf("status without source: %v", v)
	}
	return src
}

// answerLook plays the picture owner for look request i: the set is the
// requested config.
func answerLook(fl *fakeLooker, i int) *lookSet {
	req := fl.reqs[i]
	set := &lookSet{path: req.path, cfgs: []config.Config{req.cfg}}
	fl.events <- LookEvent{Seq: req.seq, Set: set}
	return set
}

// The source command lays the fixes over the look on screen through the
// live look path (a request, a reply once the picture owner reports, a
// seek generation), keeps tuning, and shows in status; it survives a shader
// switch and an in-place load; null drops a key back to the shader's value.
func TestControlSourceLayer(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	ld := &fakeLoader{events: make(chan LoadEvent, 4)}
	l.loader = ld
	m := NewModel(lookLaunch())
	m.tune = newTuneState([]config.Config{m.Config})
	m.MediaPTS, m.SeekGeneration, m.mediaGeneration = 10, 2, 2
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	if st := sourceStatusJSON(t, l, &m); st["deband"] != false || st["deflicker"] != 0.0 || len(st["set"].([]any)) != 0 || st["deband_error"] != "" || st["deband_threshold"] != 48.0 {
		t.Fatalf("launch source %v", st)
	}
	m.tune.step(15, 0, time.Now()) // WHITE NITS up: tuning survives a source change

	c.send(`{"cmd":"source","deband":true,"deband_threshold":64,"deflicker":0.5,"id":"S"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	req := fl.reqs[0]
	if !req.cfg.Deband || req.cfg.DebandThreshold != 64 || req.cfg.Deflicker != .5 || req.path != "" || req.cfg.WhiteNits != m.Config.WhiteNits {
		t.Fatalf("source request %+v", req.cfg)
	}
	if m.SeekGeneration != 2 || len(m.source) != 0 {
		t.Fatal("source applied before the picture owner reported")
	}
	answerLook(fl, 0)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "S" || r["ok"] != true {
		t.Fatalf("source reply %v", r)
	}
	if m.SeekGeneration != 3 || m.SeekSeconds != 10 {
		t.Fatalf("no re-seek: gen %d at %g", m.SeekGeneration, m.SeekSeconds)
	}
	if s := m.state(); !s.TuneActive || s.WhiteNits != 130 {
		t.Fatalf("tuning lost on a source change: %+v", s)
	}
	if m.tune.base[0].Deband {
		t.Fatal("tuning's base carries the source layer (a saved shader would set deband)")
	}
	st := sourceStatusJSON(t, l, &m)
	if st["deband"] != true || st["deband_threshold"] != 64.0 || st["deflicker"] != 0.5 || st["deband_grain"] != 32.0 {
		t.Fatalf("status source %v", st)
	}
	if set := st["set"].([]any); len(set) != 3 || set[0] != "deband" || set[1] != "deband_threshold" || set[2] != "deflicker" {
		t.Fatalf("status set %v", set)
	}

	// A shader switch keeps the layer: a shader that sets deband = false
	// and deflicker = 0.2 still plays with the layer's values.
	path := writePreset(t, "plain.toml", "white_nits = 150\ndeband = false\ndeflicker = 0.2\ndeband_grain = 8\n")
	c.send(`{"cmd":"look","path":"` + path + `","id":"L"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 2 })
	if c2 := fl.reqs[1].cfg; !c2.Deband || c2.DebandThreshold != 64 || c2.Deflicker != .5 || c2.WhiteNits != 150 || c2.DebandGrain != 8 {
		t.Fatalf("look under the source layer %+v", c2)
	}
	answerLook(fl, 1)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "L" || r["ok"] != true {
		t.Fatalf("look reply %v", r)
	}
	if m.tune.base[0].Deband || m.tune.base[0].Deflicker != .2 {
		t.Fatalf("tuning base is not the shader: %+v", m.tune.base[0])
	}

	// An in-place load keeps the look and so the layer.
	c.send(`{"cmd":"load","path":"/media/ep2.mkv","id":"ld"}`)
	stepUntil(t, l, &m, func() bool { return len(ld.reqs) == 1 })
	c.send(`{"cmd":"source","deband":false,"id":"busy"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["ok"] != false || r["error"] != "source: a load is in progress" {
		t.Fatalf("source during load: %v", r)
	}
	ld.events <- LoadEvent{Seq: 1, Phase: LoadOpened, File: "/media/ep2.mkv"}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "ld" || r["ok"] != true {
		t.Fatalf("load reply %v", r)
	}
	ld.events <- LoadEvent{Seq: 1, Phase: LoadSwapped, File: "/media/ep2.mkv", Duration: 300}
	stepRead(t, l, &m, c, "loaded")
	if st := sourceStatusJSON(t, l, &m); st["deband"] != true || st["deflicker"] != 0.5 {
		t.Fatalf("layer lost on load: %v", st)
	}

	// null drops a key: back to the shader's own value (deflicker 0.2).
	c.send(`{"cmd":"source","deflicker":null,"id":"N"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 3 })
	if c3 := fl.reqs[2].cfg; c3.Deflicker != .2 || !c3.Deband {
		t.Fatalf("null did not drop deflicker: %+v", c3)
	}
	answerLook(fl, 2)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "N" || r["ok"] != true {
		t.Fatalf("null reply %v", r)
	}
	if _, ok := m.source["deflicker"]; ok || m.lookPath != path {
		t.Fatalf("source %v path %q", m.source, m.lookPath)
	}
	// The same values again: ok at once, nothing to switch.
	c.send(`{"cmd":"source","deband":true,"id":"same"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "same" || r["ok"] != true || len(fl.reqs) != 3 {
		t.Fatalf("same source: %v (requests %d)", r, len(fl.reqs))
	}
}

// Bad values are refused like config values, with the key, and change
// nothing; so are commands without a key, A/B and compare runs, and a
// player that cannot switch looks.
func TestControlSourceRefusals(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	m := NewModel(lookLaunch())
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	send := func(line string) map[string]any {
		t.Helper()
		c.send(line)
		return stepRead(t, l, &m, c, "reply")
	}
	for _, tc := range []struct{ line, err string }{
		{`{"cmd":"source"}`, "source needs one of deband"},
		{`{"cmd":"source","deband":"yes"}`, "source: deband must be a bool or a number"},
		{`{"cmd":"source","deband":2}`, "source: deband: "},
		{`{"cmd":"source","deflicker":true}`, "source: deflicker: "},
		{`{"cmd":"source","deflicker":1.5}`, "deflicker must be 0-1"},
		{`{"cmd":"source","deband_iterations":2.5}`, "source: deband_iterations: "},
		{`{"cmd":"source","deband_iterations":9}`, "deband_iterations must be 1-4"},
		{`{"cmd":"source","deband_threshold":-1}`, "deband_threshold 0-256"},
	} {
		if r := send(tc.line); r["ok"] != false || !strings.Contains(r["error"].(string), tc.err) {
			t.Errorf("%s: %v", tc.line, r)
		}
	}
	if len(fl.reqs) != 0 || len(m.source) != 0 || m.SeekGeneration != 0 {
		t.Fatal("a refused source changed something")
	}
	m.compare = &compareState{names: []string{"a", "b"}, white: []float64{1, 2}}
	if r := send(`{"cmd":"source","deband":true}`); r["ok"] != false || !strings.HasPrefix(r["error"].(string), "comparing presets") {
		t.Fatalf("compare: %v", r)
	}
	m.compare, m.ab = nil, &ABSession{}
	if r := send(`{"cmd":"source","deband":true}`); r["ok"] != false || r["error"] != "the A/B test owns the look" {
		t.Fatalf("A/B: %v", r)
	}
	m.ab, l.looker = nil, nil
	if r := send(`{"cmd":"source","deband":true}`); r["ok"] != false || r["error"] != "source unavailable" {
		t.Fatalf("no switcher: %v", r)
	}
}

// A source command while a look is being prepared waits for it, then goes
// over the new shader; two waiting ones merge into one switch, both
// answered. A look while a source change is prepared is refused as a
// second look is.
func TestControlSourceWaitsForLook(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	m := NewModel(lookLaunch())
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	path := writePreset(t, "warm.toml", "white_nits = 150\n")
	c.send(`{"cmd":"look","path":"` + path + `","id":"L"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	c.send(`{"cmd":"source","deband":true,"id":"a"}`)
	c.send(`{"cmd":"source","deflicker":0.4,"id":"b"}`)
	stepUntil(t, l, &m, func() bool { return l.queued != nil && len(l.queued.waiters) == 2 })
	c.send(`{"cmd":"source","deflicker":3,"id":"bad"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "bad" || r["ok"] != false {
		t.Fatalf("bad queued source: %v", r)
	}
	answerLook(fl, 0)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "L" || r["ok"] != true {
		t.Fatalf("look reply %v", r)
	}
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 2 })
	if c2 := fl.reqs[1].cfg; c2.WhiteNits != 150 || !c2.Deband || c2.Deflicker != .4 || fl.reqs[1].path != path {
		t.Fatalf("merged source over the new look: %+v", c2)
	}
	if r := func() map[string]any {
		c.send(`{"cmd":"look","path":"` + path + `","id":"L2"}`)
		return stepRead(t, l, &m, c, "reply")
	}(); r["ok"] != false || r["error"] != "look: another look is being prepared" {
		t.Fatalf("look during a source change: %v", r)
	}
	answerLook(fl, 1)
	got := map[any]any{}
	for range 2 {
		r := stepRead(t, l, &m, c, "reply")
		got[r["id"]] = r["ok"]
	}
	if got["a"] != true || got["b"] != true {
		t.Fatalf("merged replies %v", got)
	}
	if m.source.String() != "deband=true,deflicker=0.4" || l.queued != nil || l.look != nil {
		t.Fatalf("source %q", m.source.String())
	}
}

// Status reports the renderer's deband failure while the deband is on.
func TestControlSourceDebandFailure(t *testing.T) {
	_, l, _, _, _ := newTestControl(t)
	l.debandError = debandSource{failure: "shader"}.DebandFailure
	m := NewModel(lookLaunch())
	if st := sourceStatusJSON(t, l, &m); st["deband_error"] != "" {
		t.Fatalf("failure shown with deband off: %v", st)
	}
	on := m.Config
	on.Deband = true
	m.look = &lookSet{cfgs: []config.Config{on}}
	if st := sourceStatusJSON(t, l, &m); st["deband"] != true || st["deband_error"] != "shader" {
		t.Fatalf("failure not shown: %v", st)
	}
	// The edge sends a status at once.
	var env controlEnv
	l.fill(&env)
	s := m.state()
	failed := m.controlStatus(&s, &env, time.Now()).Edge()
	l.debandError = debandSource{}.DebandFailure
	l.fill(&env)
	if m.controlStatus(&s, &env, time.Now()).Edge() == failed {
		t.Fatal("a cleared failure is no status edge")
	}
}

// The renderer publishes a failure once it changes and clears it.
func TestRendererDebandFailure(t *testing.T) {
	r := &NativeRenderer{}
	if r.DebandFailure() != "" {
		t.Fatal("failure before any")
	}
	r.publishDeband("", "skipped")
	if r.DebandFailure() != "skipped" {
		t.Fatal("not published")
	}
	r.publishDeband("skipped", "")
	if r.DebandFailure() != "" {
		t.Fatal("not cleared")
	}
}

// play --source starts with the layer: the model knows it and the look
// without it (tuning saves that one).
func TestSourceOrigin(t *testing.T) {
	launch := lookLaunch()
	src, err := config.ParseSource("deband=true,deflicker=0.3")
	if err != nil {
		t.Fatal(err)
	}
	on, err := src.Apply(launch)
	if err != nil {
		t.Fatal(err)
	}
	r := &NativeRenderer{Config: on, Source: src, SourceBase: launch}
	m := NewModel(on)
	m.attachSource(r)
	if m.lookBase().Deband || !m.lookConfig().Deband || m.sourceStatus("").Set != 1|1<<5 {
		t.Fatalf("base %+v set %b", m.lookBase(), m.sourceStatus("").Set)
	}
}

// play --source with no --look (the UI's start on My config with a folder
// fix): the launch layer is not part of the config under later looks. After
// a shader switch, dropping the layer's key falls back to the shader's
// (here config.toml's) value, and a tuned shader saved with `tune` save
// holds no source key.
func TestSourceLaunchLayerStaysOffLookBase(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	launch := lookLaunch() // config.toml: deband and deflicker off
	src, err := config.ParseSource("deband=true,deflicker=0.3")
	if err != nil {
		t.Fatal(err)
	}
	on, err := src.Apply(launch)
	if err != nil {
		t.Fatal(err)
	}
	r := &NativeRenderer{Config: on, Source: src, SourceBase: launch}
	m := NewModel(on) // run(): the launch config holds the layer
	m.attachSource(r)
	if m.lookUser == nil || m.lookUser.Deband || m.lookUser.Deflicker != 0 {
		t.Fatalf("config under looks %+v", m.lookUser)
	}
	m.tune = newTuneState([]config.Config{*m.lookRaw})
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	path := writePreset(t, "warm.toml", "white_nits = 150\n")
	c.send(`{"cmd":"look","path":"` + path + `","id":"L"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	if c1 := fl.reqs[0].cfg; !c1.Deband || c1.Deflicker != .3 || c1.WhiteNits != 150 {
		t.Fatalf("new shader without the layer over it %+v", c1)
	}
	answerLook(fl, 0)
	stepRead(t, l, &m, c, "reply")
	if m.lookRaw.Deband || m.tune.base[0].Deband || m.tune.base[0].Deflicker != 0 {
		t.Fatalf("launch layer in the look base: raw deband %v, tuning base %+v", m.lookRaw.Deband, m.tune.base[0])
	}
	shader := filepath.Join(xdg, "beamplay", "shaders", "tuned.toml")
	env := controlEnv{started: true, now: time.Now()}
	if _, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save", Path: shader}, &env); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(shader)
	for _, k := range config.SourceKeys {
		if strings.Contains("\n"+string(b), "\n"+k+" =") {
			t.Errorf("saved shader sets %s:\n%s", k, b)
		}
	}
	c.send(`{"cmd":"source","deband":null,"deflicker":null,"id":"N"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 2 })
	answerLook(fl, 1)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "N" || r["ok"] != true {
		t.Fatalf("source reply %v", r)
	}
	if lc := m.lookConfig(); lc.Deband || lc.Deflicker != 0 || lc.WhiteNits != 150 {
		t.Fatalf("layer dropped, look %+v", lc)
	}
}
