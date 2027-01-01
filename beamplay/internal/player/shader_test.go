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

// shaderUser is config.toml (with flags) as play reads it: user keys of its
// own and look keys a shader may leave alone.
func shaderUser() config.Config {
	c := lookLaunch()
	c.MaskType, c.Halation = "rgb", .1
	return c
}

// shaderLaunch starts a model on a shader layered over shaderUser, as play
// --look does: the user config under it is the base of every live look.
func shaderLaunch(t *testing.T, shader string) Model {
	t.Helper()
	user := shaderUser()
	c, err := config.Layer(user, shader)
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(config.ForLaunch(c))
	m.lookPath, m.lookUser = "/shaders/launch.toml", &user
	m.tune = newTuneState([]config.Config{m.Config})
	return m
}

// The look command layers a shader over the user's config with the same
// rule as play --look, and decides live vs restart on the layered result:
// a shader differing from the running look only in user keys switches (a
// no-op here), keys the shader leaves alone come from config.toml, not from
// defaults, and a real fixed-key difference still needs a restart.
func TestLookLayersOverUserConfig(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	launchShader := "white_nits = 140\nmask_strength = 0.6\n"
	m := shaderLaunch(t, launchShader)
	if m.Config.MaskType != "rgb" || m.Config.WhiteNits != 140 || m.Config.Output != "DP-1" {
		t.Fatalf("launch %+v", m.Config)
	}
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	look := func(id, path string) map[string]any {
		t.Helper()
		c.send(`{"cmd":"look","path":"` + path + `","id":"` + id + `"}`)
		return stepRead(t, l, &m, c, "reply")
	}
	// Same look keys, every user key different: nothing to switch.
	userOnly := writePreset(t, "user-only.toml", launchShader+"output = \"HDMI-A-1\"\npresent_queue = 6\nwidth = 640\nfullscreen = false\npeak_nits = 1000\nnominal_hz = 60\nvolume = 0.2\naudio_lang = \"fra\"\n")
	if r := look("u", userOnly); r["ok"] != true {
		t.Fatalf("user keys only: %v", r)
	}
	if len(fl.reqs) != 0 || m.lookPath != userOnly {
		t.Fatalf("user keys only switched: %d requests, look %q", len(fl.reqs), m.lookPath)
	}
	// A look-key change switches live; unset keys come from config.toml
	// (mask_type rgb, halation, mask_strength 0.7 = the config's default),
	// user keys are the running player's.
	warm := writePreset(t, "warm.toml", "white_nits = 150\noutput = \"HDMI-A-1\"\npresent_queue = 6\n")
	c.send(`{"cmd":"look","path":"` + warm + `","id":"w"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	got := fl.reqs[0].cfg
	if got.WhiteNits != 150 || got.MaskType != "rgb" || got.Halation != .1 || got.MaskStrength != .7 {
		t.Fatalf("look keys not layered over the config: %+v", got)
	}
	if got.Output != "DP-1" || got.PresentQueue != 3 || got.PeakNits != 400 || !got.Fullscreen || got.Width != 1280 || got.AudioLang != "#1" {
		t.Fatalf("user keys not the running ones: %+v", got)
	}
	fl.events <- LookEvent{Seq: 1, Set: &lookSet{path: warm, cfgs: []config.Config{got}}}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "w" || r["ok"] != true {
		t.Fatalf("warm: %v", r)
	}
	// A fixed key that differs after layering still needs a restart.
	fixed := writePreset(t, "fixed.toml", "pq_mapping = \"relative\"\nwidth = 300\n")
	if r := look("f", fixed); r["ok"] != false || r["error"] != "needs restart: pq_mapping" {
		t.Fatalf("fixed: %v", r)
	}
}

// statusTune is status `tune` and `tuned` as the client reads them.
func statusTune(t *testing.T, m *Model) (map[string]any, bool) {
	t.Helper()
	s := m.state()
	var v map[string]any
	if err := json.Unmarshal(control.Line(m.controlStatus(&s, &controlEnv{}, time.Now())), &v); err != nil {
		t.Fatal(err)
	}
	return v["tune"].(map[string]any), v["tuned"].(bool)
}

// Status carries the exact effective knob values, and tuned only while one
// differs from the active shader.
func TestStatusTuneValues(t *testing.T) {
	m := shaderLaunch(t, "white_nits = 140\nbeam_sigma = 0.3\nmask_size = 3\nblack_lift = 0.5\n")
	tune, tuned := statusTune(t, &m)
	want := map[string]float64{"beam_sigma": .3, "beam_bloom": 0, "beam_h_sigma": -1, "mask_size": 3, "mask_strength": .7, "phosphor_decay": 0, "black_lift": .5, "white_nits": 140, "flash_balance": 0}
	for k, v := range want {
		if tune[k] != v {
			t.Errorf("%s = %v, want %v", k, tune[k], v)
		}
	}
	if len(tune) != 9 || tuned {
		t.Fatalf("tune %v tuned %t", tune, tuned)
	}
	now := time.Now()
	m.applyTune(1, now)  // beam width up .02
	m.applyTune(1, now)  // and again
	m.applyTune(15, now) // white up 10
	m.applyTune(14, now) // black lift down .1
	tune, tuned = statusTune(t, &m)
	v := m.tune.vals[0]
	if tune["beam_sigma"] != v.BeamSigma || tune["white_nits"] != 150.0 || tune["black_lift"] != v.BlackLift || !tuned {
		t.Fatalf("after steps: %v tuned %t (values %+v)", tune, tuned, v)
	}
	if v.BeamSigma < .339 || v.BeamSigma > .341 || v.BlackLift < .399 || v.BlackLift > .401 {
		t.Fatalf("steps %+v", v)
	}
	// Back to the shader's values: not tuned.
	m.applyTune(16, now)
	m.applyTune(2, now)
	m.applyTune(2, now)
	m.applyTune(13, now)
	if tune, tuned = statusTune(t, &m); tuned || tune["white_nits"] != 140.0 {
		t.Fatalf("stepped back: %v tuned %t", tune, tuned)
	}
}

// tune save with a path writes the effective look (shader + tuning, look
// keys only) under the custom shaders dir; the file loads back through the
// look command's loader (and so play --look's rule) with the same values.
func TestTuneSaveShaderRoundTrip(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	dir := filepath.Join(xdg, "beamplay", "shaders")
	m := shaderLaunch(t, "white_nits = 140\nmask_strength = 0.6\nhalation = 0.05\n")
	now := time.Now()
	for _, code := range []int{1, 3, 7, 15, 11, 5} { // width, bloom, grille size, white, decay, h softness
		m.applyTune(code, now)
	}
	env := controlEnv{started: true, now: now}
	path := filepath.Join(dir, "my look.toml")
	if _, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save", Path: path, Name: "My look"}, &env); err != nil {
		t.Fatal(err)
	}
	if env.replyPath != path {
		t.Fatalf("reply path %q", env.replyPath)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "# name: My look\n") || strings.Contains(string(b), "output") || strings.Contains(string(b), "present_queue") {
		t.Fatalf("saved:\n%s", b)
	}
	effective := m.tune.base[0]
	m.tune.vals[0].Apply(&effective)
	// Reload over a different config (another output, other look keys).
	other := shaderUser()
	other.MaskType, other.Halation, other.Output = "mg", 0, "DP-3"
	got, err := lookPreset(path, other, other)
	if err != nil {
		t.Fatal(err)
	}
	if tuneFrom(got) != m.tune.vals[0] {
		t.Fatalf("knobs %+v, saved %+v", tuneFrom(got), m.tune.vals[0])
	}
	gv, ev := config.Values(got), config.Values(effective)
	for k, v := range gv {
		if !config.IsUserKey(k) && ev[k] != v {
			t.Errorf("%s = %v after reload, effective %v", k, v, ev[k])
		}
	}
	if got.Output != "DP-3" {
		t.Errorf("output %q", got.Output)
	}
	// Without a path: the old tune-DATE save path (code), no file here.
	if code, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save"}, &controlEnv{started: true}); err != nil || code != (modelActions{tuneCode: tuneSave}) {
		t.Fatalf("plain save %+v %v", code, err)
	}
}

// Save paths outside the custom shaders dir are refused, and nothing is
// written.
func TestTuneSaveShaderPathRefusal(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	dir := filepath.Join(xdg, "beamplay", "shaders")
	outside := t.TempDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	m := shaderLaunch(t, "white_nits = 140\n")
	for _, p := range []string{
		"rel/x.toml",
		filepath.Join(outside, "x.toml"),
		filepath.Join(dir, "..", "x.toml"),
		filepath.Join(xdg, "beamplay", "config.toml"),
		filepath.Join(dir, "x.txt"),
		filepath.Join(dir, "escape", "x.toml"),
		filepath.Join(dir, "missing", "x.toml"),
		dir + "-other/x.toml",
	} {
		env := controlEnv{started: true, now: time.Now()}
		if _, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save", Path: p}, &env); err == nil || env.replyPath != "" {
			t.Errorf("%s accepted", p)
		}
	}
	if e, _ := os.ReadDir(outside); len(e) != 0 {
		t.Fatal("wrote outside the shaders dir")
	}
	if _, err := os.Stat(filepath.Join(xdg, "beamplay", "config.toml")); !os.IsNotExist(err) {
		t.Fatal("wrote config.toml")
	}
	// Not started: refused too.
	if _, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save", Path: filepath.Join(dir, "ok.toml")}, &controlEnv{}); err == nil {
		t.Fatal("saved before the first frame")
	}
}

// Over the socket the reply carries the path.
func TestTuneSaveShaderReply(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	_, l, _, _, sock := newTestControl(t)
	m := shaderLaunch(t, "white_nits = 140\n")
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	path := filepath.Join(xdg, "beamplay", "shaders", "a.toml")
	c.send(`{"cmd":"tune","action":"save","path":"` + path + `","name":"A","id":"s"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "s" || r["ok"] != true || r["path"] != path {
		t.Fatalf("reply %v", r)
	}
	c.send(`{"cmd":"tune","action":"save","path":"/tmp/x.toml","id":"x"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["ok"] != false || r["path"] != nil {
		t.Fatalf("refusal %v", r)
	}
}
