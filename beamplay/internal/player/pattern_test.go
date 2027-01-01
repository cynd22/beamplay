package player

import (
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func TestPatternDecayExactCadence(t *testing.T) {
	for _, scene := range []calibration.DecayScene{"field", "horizontal", "vertical"} {
		for _, panel := range []float64{239.998, 240, 240.002} {
			for _, hz := range []float64{96, 120} {
				r := PatternRenderer{Config: config.Default(), DecayScene: scene}
				r.Config.NominalHz, r.Config.CRTHz = panel, hz
				want := clock.New(5, 2)
				if hz == 120 {
					want = clock.New(2, 1)
				}
				if err := r.prepareDecay(); err != nil || r.Pattern.FPH != want || r.decayHz != panel/want.Float64() {
					t.Fatalf("%s %g/%g: %s, %v", scene, panel, hz, r.Pattern.FPH, err)
				}
			}
		}
	}
	for _, panel := range []float64{60, 120, 144, 0, math.NaN(), math.Inf(1)} {
		r := PatternRenderer{Config: config.Default(), DecayScene: "field"}
		r.Config.NominalHz, r.Config.CRTHz = panel, 96
		if err := r.prepareDecay(); err == nil {
			t.Fatalf("accepted %g", panel)
		}
	}
}

func TestPatternCriticalStatusSurvivesFullMailbox(t *testing.T) {
	r := &PatternRenderer{}
	ch := make(chan Status, 1)
	ch <- Status{Message: "old"}
	r.firstFrameSeen.Store(true)
	r.report(ch, Status{Message: "fatal durable", Fatal: true})
	s := r.CriticalStatus()
	if !s.Fatal || !s.FramePresented || s.Message != "fatal durable" {
		t.Fatalf("critical status %+v", s)
	}
}
func TestPatternCriticalStatusNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	r := &PatternRenderer{}
	r.firstFrameSeen.Store(true)
	if n := testing.AllocsPerRun(1000, func() { _ = r.CriticalStatus() }); n != 0 {
		t.Fatal(n)
	}
}

func TestSafeT4AllowsQualifiedBeamAtPreviewCeiling(t *testing.T) {
	r := PatternRenderer{Pattern: calibration.Spec{Name: "t4", PeakNits: 400, FPH: clock.New(4, 1)}}
	if !r.BeamAllowed() || r.SlotNits() != 80 {
		t.Fatalf("safe T4 allowed=%t ceiling=%g", r.BeamAllowed(), r.SlotNits())
	}
	m := NewModel(config.Default())
	m.MediaReady, m.BeamAllowed = true, r.BeamAllowed()
	if m.Snapshot().Beam {
		t.Fatal("startup beam enabled")
	}
	m.Events(present.Events{Keys: keyEvents('b')})
	if m.Snapshot().Beam {
		t.Fatal("unqualified B enabled beam")
	}
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true, TargetMSC: 123})
	if !m.Snapshot().Beam {
		t.Fatal("qualified safe T4 B refused")
	}
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true, TargetMSC: 124})
	if m.Snapshot().Beam {
		t.Fatal("second B failed to disable beam")
	}
	r.Optical = true
	if r.SlotNits() != 380 {
		t.Fatal("optical ceiling", r.SlotNits())
	}
	r.Pattern.PeakNits = 50
	r.Optical = false
	if r.SlotNits() != 47.5 {
		t.Fatal("safe preview exceeds physical headroom")
	}
	r.Config.WhiteNits = 40
	if r.SlotNits() != 40 {
		t.Fatal("gentle preview ignores requested ceiling")
	}
	for _, name := range []string{"t1", "t2"} {
		r.Pattern.Name = name
		if r.BeamAllowed() {
			t.Fatal(name, "allows beam")
		}
	}
}
func TestPatternRefreshParametersNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	r := PatternRenderer{Pattern: calibration.Spec{Name: "t4", PeakNits: 400, FPH: clock.New(4, 1)}}
	var allowed bool
	var nits, phase float64
	if n := testing.AllocsPerRun(1000, func() { allowed = r.BeamAllowed(); nits = r.SlotNits(); phase = r.PatternPhase(123) }); n != 0 {
		t.Fatal(n)
	}
	if !allowed || nits != 80 || phase != .75 {
		t.Fatal(allowed, nits, phase)
	}
}

func TestModelCountsMatchAnswers(t *testing.T) {
	m := NewModel(config.Default())
	m.Events(present.Events{Keys: keyEvents(present.KeyLeft)})
	m.Events(present.Events{Keys: keyEvents(present.KeyRight)})
	m.Events(present.Events{Keys: keyEvents(present.KeyRight)})
	m.Events(present.Events{Keys: keyEvents(' ')})
	if got := m.Snapshot().Answers; got != [3]uint64{1, 2, 1} {
		t.Fatalf("answers %v", got)
	}
}
