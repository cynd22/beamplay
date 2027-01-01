package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"path/filepath"
	"testing"
	"time"
)

// Accepted tune steps should remain saveable as a shader: the key schema
// demands beam_bloom < beam_sigma - 0.05, but the tuning clamp uses <=.
func TestTuneAcceptedBloomTuningCanBeSaved(t *testing.T) {
	cfg := config.Default()
	m := NewModel(cfg)
	m.tune = newTuneState([]config.Config{cfg})
	now := time.Unix(100, 0)
	env := controlEnv{started: true, now: now}
	for range 14 {
		actions, err := m.controlCommand(&control.Request{Cmd: "tune", Code: f(3)}, &env)
		if err != nil {
			t.Fatalf("bloom-up command refused: %v", err)
		}
		m.applyActions(actions, now) // separate polls, so steps cannot collapse into one another between polls
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	path := filepath.Join(xdg, "beamplay", "shaders", "tuned.toml")
	_, err := m.controlCommand(&control.Request{Cmd: "tune", Action: "save", Path: path, Name: "Tuned bloom"}, &env)
	if err != nil {
		m.tune.vals[0].Apply(&cfg)
		t.Fatalf("accepted tune steps created an unsaveable shader: width=%g bloom=%g: %v", cfg.BeamSigma, cfg.BeamBloom, err)
	}
}

// Width reductions must also leave every accepted value valid for saving.
func TestTuneBloomValidAfterWidthReduction(t *testing.T) {
	cfg := config.Default()
	cfg.BeamSigma, cfg.BeamBloom = .45, .25
	state := newTuneState([]config.Config{cfg})
	for range 20 {
		state.step(2, 0, time.Unix(100, 0))
		got := cfg
		state.vals[0].Apply(&got)
		if err := got.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}
