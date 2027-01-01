package player

import (
	"beamplay/internal/config"
	"strings"
	"testing"
	"time"
)

// H SOFTNESS steps AUTO (the round-spot default) -> 0 -> 0.05 and back.
func TestTuneHSoftnessAuto(t *testing.T) {
	c := config.Default()
	m := NewModel(c)
	m.tune = newTuneState([]config.Config{c})
	now := time.Now()
	m.applyTune(6, now) // down from AUTO: stays AUTO
	if s := m.Snapshot(); s.Tune.BeamHSigma != config.BeamHSigmaAuto || !strings.Contains(m.osdText(s), "H SOFTNESS AUTO") {
		t.Fatalf("%+v %q", s.Tune, m.osdText(s))
	}
	for _, want := range []float64{0, .05, .1} {
		m.applyTune(5, now)
		if got := m.Snapshot().Tune.BeamHSigma; got != want {
			t.Fatalf("up: %g, want %g", got, want)
		}
	}
	for _, want := range []float64{.05, 0, config.BeamHSigmaAuto, config.BeamHSigmaAuto} {
		m.applyTune(6, now)
		if got := m.Snapshot().Tune.BeamHSigma; got != want {
			t.Fatalf("down: %g, want %g", got, want)
		}
	}
}

func TestTuneKeysAdjustSaveAndReset(t *testing.T) {
	c := config.Default()
	c.BeamSigma, c.MaskSize, c.WhiteNits = .32, 3, 194
	m := NewModel(c)
	m.tune = newTuneState([]config.Config{c})
	now := time.Now()
	for i := 0; i < 3; i++ {
		m.applyTune(1, now) // Q: beam width up
	}
	m.applyTune(8, now)  // G: grille size down
	m.applyTune(15, now) // O: white up
	m.applyTune(3, now)  // W: bloom up 0.02
	s := m.Snapshot()
	if !s.TuneActive || s.Tune.BeamSigma < .379 || s.Tune.BeamSigma > .381 || s.Tune.MaskSize != 2 || s.WhiteNits != 200 || s.Tune.BeamBloom < .019 {
		t.Fatalf("tuned %+v white %g", s.Tune, s.WhiteNits)
	}
	if text := m.osdText(s); !strings.Contains(text, "BEAM BLOOM 0.02") {
		t.Fatalf("osd %q", text)
	}
	// Bloom never leaves the dark beam under 0.05 wide.
	for i := 0; i < 40; i++ {
		m.applyTune(3, now)
	}
	if v := m.Snapshot().Tune; v.BeamSigma-v.BeamBloom < .0499 {
		t.Fatalf("dark beam %g", v.BeamSigma-v.BeamBloom)
	}
	// X/Z: flash balance steps 0 -> 0.5 -> 1 and stops at both ends.
	for i, want := range []float64{.5, 1, 1, .5, 0, 0} {
		code := 17 // X: up
		if i >= 3 {
			code = 18 // Z: down
		}
		m.applyTune(code, now)
		if v := m.Snapshot().Tune.FlashBalance; v != want {
			t.Fatalf("flash balance step %d: %g, want %g", i, v, want)
		}
	}
	m.applyTune(17, now)
	if text := m.osdText(m.Snapshot()); !strings.Contains(text, "FLASH BALANCE 0.5") {
		t.Fatalf("osd %q", text)
	}
	m.applyTune(tuneReset, now) // Backspace
	if s := m.Snapshot(); s.TuneActive || s.WhiteNits != 194 || s.Tune.FlashBalance != 0 {
		t.Fatalf("reset: %+v", s)
	}
	// Tuned values form a valid config (what P saves).
	m.applyTune(1, now)
	cc := c
	m.tune.vals[0].Apply(&cc)
	if err := cc.Validate(); err != nil {
		t.Fatal(err)
	}
}
