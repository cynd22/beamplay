package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Unlike TestQmlSliderTargetSurvivesControlPoll, apply every UI step
// separately: no request can collapse into another. The UI still sends one step too few from the shipped .25 bloom.
func TestBloomSliderBloomZeroWithEveryStepApplied(t *testing.T) {
	tests, err := filepath.Abs(filepath.Join("..", "..", "ui", "tests"))
	if err != nil {
		t.Fatal(err)
	}
	python := `
import json, sys
sys.path.insert(0, sys.argv[1])
from test_overlay import Base
b = Base()
b.setUp()
try:
    b.s.connect_()
    b.s.set_status(tune={"beam_sigma": 0.45, "beam_bloom": 0.25})
    b.ov.set_tune(True)
    b.ov.tuneTo(1, 0.0)
    print(json.dumps(b.s.cmds("tune")))
finally:
    b.tearDown()
`
	data, err := exec.Command("python3", "-I", "-c", python, tests).CombinedOutput()
	if err != nil {
		t.Fatalf("capture UI commands: %v\n%s", err, data)
	}
	var requests []control.Request
	if err := json.Unmarshal(data, &requests); err != nil {
		t.Fatalf("decode UI commands: %v\n%s", err, data)
	}
	cfg := config.Default()
	cfg.BeamSigma, cfg.BeamBloom = .45, .25
	m := NewModel(cfg)
	m.tune = newTuneState([]config.Config{cfg})
	now := time.Unix(100, 0)
	for _, req := range requests {
		actions, err := m.controlCommand(&req, &controlEnv{started: true, now: now})
		if err != nil {
			t.Fatal(err)
		}
		m.applyActions(actions, now)
	}
	if got := m.Snapshot().Tune.BeamBloom; got != 0 {
		t.Fatalf("slider target 0 from .25 sent %d steps; real player ends at %g even with every step applied", len(requests), got)
	}
}
