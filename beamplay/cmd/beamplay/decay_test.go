package main

import (
	"beamplay/internal/calibration"
	"beamplay/internal/config"
	"beamplay/internal/player"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareDecayEnforcesDedicatedMode(t *testing.T) {
	c := config.Default()
	c.Output, c.NominalHz, c.PeakNits, c.ReferenceNits = "DP-1", 240, 400, 270
	c.CRTHz, c.Beam, c.Diag.AutoBeam, c.MinFlash, c.SeamSoften = 48, true, true, .2, .2
	base := decayOptions{Config: c, Scene: "field", CRTHz: 96, White: 80}
	got, err := prepareDecay(base)
	if err != nil {
		t.Fatal(err)
	}
	if got.Beam || got.Diag.AutoBeam || got.CRTHz != 96 || got.FPHSlew != 0 || got.MinFlash != 0 || got.SeamSoften != 0 || got.PhosphorDecay != .25 || got.WhiteNits != 80 {
		t.Fatalf("unsafe options: %+v", got)
	}
	for _, change := range []func(*decayOptions){
		func(o *decayOptions) { o.CRTHz = 48 }, func(o *decayOptions) { o.CRTHz = math.NaN() },
		func(o *decayOptions) { o.Config.NominalHz = 165 }, func(o *decayOptions) { o.Scene = "blink" },
		func(o *decayOptions) { o.White = 100 }, func(o *decayOptions) { o.White = math.NaN() },
		func(o *decayOptions) { o.Start = math.Inf(1) }, func(o *decayOptions) { o.Clip = "/missing/decay-clip" },
	} {
		o := base
		change(&o)
		if _, err := prepareDecay(o); err == nil {
			t.Fatalf("bad options accepted: %+v", o)
		}
	}
	clip := filepath.Join(t.TempDir(), "clip.mkv")
	if err := os.WriteFile(clip, nil, 0600); err != nil {
		t.Fatal(err)
	}
	o := base
	o.Clip = clip
	o.Config.WhiteNits = 150
	got, err = prepareDecay(o)
	if err != nil || got.WhiteNits != 150 {
		t.Fatalf("clip brightness changed: %+v, %v", got, err)
	}
}

func TestPrepareDecayMeasuredPanel(t *testing.T) {
	c := config.Default()
	c.Output, c.PeakNits, c.ReferenceNits = "DP-1", 400, 270
	for _, panel := range []float64{239.998, 240, 240.002, 60, 120, 144, 0, math.NaN(), math.Inf(1)} {
		c.NominalHz = panel
		for _, hz := range []float64{96, 120} {
			_, err := prepareDecay(decayOptions{Config: c, Scene: "field", CRTHz: hz, White: 80})
			want := panel == 239.998 || panel == 240 || panel == 240.002
			if (err == nil) != want {
				t.Fatalf("%g/%g: %v", panel, hz, err)
			}
		}
	}
}

func TestDecayStepsLoggedWithMissLogClock(t *testing.T) {
	var buf strings.Builder
	p := newPresentLog(nil, &buf, true)
	s := player.Snapshot{DecayScene: "vertical", DecayValue: .25, MSC: 100, Beam: true}
	p.StateChanged(s)
	p.StateChanged(s) // no duplicate from the 1 ms poll
	for _, tau := range calibration.DecaySteps {
		s.DecayValue = tau
		p.StateChanged(s)
	}
	close(p.rows)
	<-p.done
	var steps []decayLogStep
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var row presentLogRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Event == "decay_step" {
			steps = append(steps, *row.Decay)
		}
	}
	if len(steps) != 1+len(calibration.DecaySteps) {
		t.Fatalf("steps %+v", steps)
	}
	for i, step := range steps {
		if step.Timestamp == "" || step.MonotonicNS <= 0 || step.Scene != "vertical" || step.TargetMSC != 100 || !step.Beam {
			t.Fatalf("incomplete step %+v", step)
		}
		if i > 0 && step.Value != calibration.DecaySteps[i-1] {
			t.Fatalf("wrong step %+v", step)
		}
	}
}
