package player

import (
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestDecayStepsKeepHistoryAndSafety(t *testing.T) {
	m := NewModel(config.Default())
	m.decay = &decayState{scene: "horizontal", index: 3}
	m.MediaReady, m.BeamAllowed = true, true
	if m.Snapshot().Beam {
		t.Fatal("beam started on")
	}
	m.Events(present.Events{Keys: keyEvents('b')})
	if m.Snapshot().Beam {
		t.Fatal("unqualified B armed beam")
	}
	m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true, TargetMSC: 100})
	m.SeekGeneration, m.SeekSeconds, m.MediaPTS = 23, 7, 42
	for i, tau := range calibration.DecaySteps {
		m.selectDecay(i + 1)
		s := m.Snapshot()
		if s.DecayValue != tau || !s.Beam || s.Blank || s.SeekGeneration != 23 || s.SeekSeconds != 7 || s.Variant != 0 {
			t.Fatalf("key %d disrupted playback: %+v", i+1, s)
		}
		if !strings.Contains(m.osdText(s), "DECAY") {
			t.Fatal("value label missing")
		}
	}
	m.selectDecay(9)
	if m.Snapshot().DecayValue != .5 {
		t.Fatal("out of range key changed value")
	}
	m.Events(present.Events{Keys: keyEvents(present.KeyEscape, 'b'), TimingReady: true})
	if !m.Safety.Quit {
		t.Fatal("Esc failed")
	}
}

func TestDecayDisabledLeavesNormalSnapshotAlone(t *testing.T) {
	m := NewModel(config.Default())
	m.selectDecay(2)
	if s := m.Snapshot(); s.DecayScene != "" || s.DecayValue != 0 {
		t.Fatalf("calibration leaked: %+v", s)
	}
	if (&NativeRenderer{}).DecayCalibration() != "" || (&PatternRenderer{}).DecayCalibration() != "" {
		t.Fatal("normal renderer opted into calibration")
	}
}

func TestDecayClipOverridesOnlyDecayUniform(t *testing.T) {
	c := config.Default()
	c.PeakNits, c.ReferenceNits, c.WhiteNits = 400, 270, 80
	c.Mask, c.Scanlines, c.Halation = false, false, 0
	c.PhosphorDecay = .25
	c.NominalHz, c.CRTHz = 240, 96
	r := &NativeRenderer{Config: c, DecaySweep: true}
	l := renderLoop{r: r, p: &pictureState{}, fph: clock.New(5, 2), plan: clock.PlanResult{Beam: true, CRTHz: 96, FPH: clock.New(5, 2)}}
	s := Snapshot{Beam: true, TimingReady: true, WhiteNits: 80, DecayScene: "clip"}
	var slot float32
	for i, tau := range calibration.DecaySteps {
		s.DecayValue = tau
		_, _, _, ok := l.beam(&s, 3, &c, &c, 1)
		if !ok || !l.params.Beam || l.params.PhosphorDecay != float32(tau) || l.params.BlackLift != float32(c.BlackLift) {
			t.Fatalf("tau=%g uniforms=%+v", tau, l.params)
		}
		if i == 0 {
			slot = l.params.SlotNits
		} else if l.params.SlotNits != slot {
			t.Fatal("step changed slot brightness")
		}
	}
	l.plan.CRTHz = 48
	if _, _, _, ok := l.beam(&s, 3, &c, &c, 1); !ok || l.params.Beam {
		t.Fatal("low tube rate enabled beam")
	}
	l.plan.CRTHz = 96
	r.DecaySweep = false
	if _, _, _, ok := l.beam(&s, 3, &c, &c, 1); !ok || l.params.PhosphorDecay != .25 {
		t.Fatal("ordinary playback inherited calibration decay")
	}
}

func TestDecayClipPlanBelow96RefusesBeam(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.CRTHz = 240, 96
	r := &NativeRenderer{Config: c, DecaySweep: true}
	l := renderLoop{r: r, p: &pictureState{}, cfgs: []config.Config{c}, setup: make(chan []pictureSetup, 1)}
	l.replan(renderPlanUpdate{variants: []variantPlan{{plan: clock.PlanResult{Beam: true, CRTHz: 72, FPH: clock.New(10, 3)}, info: PlanInfo{Beam: true}, fph: clock.New(10, 3)}}})
	if l.plan.Beam || r.Plan().Beam || !strings.Contains(l.playingMessage, "INVALID TUBE CADENCE") {
		t.Fatalf("low-rate plan survived: %+v", l.plan)
	}
}

func TestDecayClipMeasuredCadence(t *testing.T) {
	meta := media.Metadata{Width: 720, Height: 480, SAR: media.Rate{Num: 1, Den: 1}, FrameRate: media.Rate{Num: 24, Den: 1}}
	for _, panel := range []float64{239.998, 240, 240.002} {
		for _, hz := range []float64{96, 120} {
			t.Run(fmt.Sprintf("%g/%g", panel, hz), func(t *testing.T) {
				c := config.Default()
				c.NominalHz, c.CRTHz, c.Pulldown = panel, hz, true
				c.PeakNits, c.ReferenceNits = 400, 270
				// Even an inherited slew cannot alter the calibration cadence.
				c.FPHSlew = .001
				want := clock.New(5, 2)
				if hz == 120 {
					want = clock.New(2, 1)
				}
				for _, vfr := range []bool{false, true} {
					m := meta
					if vfr {
						m.Cadence = media.Variable
					}
					vs, err := planVariantsWithDecay([]config.Config{c}, m, 1920, 1080, true)
					if err != nil {
						t.Fatal(err)
					}
					r := &NativeRenderer{Config: c, DecaySweep: true}
					l := renderLoop{r: r, p: &pictureState{}, cfgs: []config.Config{c}, setup: make(chan []pictureSetup, 1)}
					l.replan(renderPlanUpdate{variants: vs})
					if !l.plan.Beam || l.fph != want || l.plan.CRTHz != panel/want.Float64() || l.plan.Speed != 1 || l.plan.Flashes != 0 {
						t.Fatalf("plan %+v, fph %s", l.plan, l.fph)
					}
					s := Snapshot{Beam: true, TimingReady: true, DecayValue: .25}
					if _, _, _, ok := l.beam(&s, 3, &c, &c, 1); !ok || !l.params.Beam {
						t.Fatal("measured cadence refused")
					}
					l.fph = clock.New(10, 3) // 72 Hz may never slip through the final gate.
					if _, _, _, ok := l.beam(&s, 3, &c, &c, 1); !ok || l.params.Beam {
						t.Fatal("wrong cadence enabled beam")
					}
				}
				if panel == 239.998 && hz == 120 {
					if _, err := planVariant(c, meta, 1920, 1080); err == nil {
						t.Fatal("ordinary playback's half-rate gate changed")
					}
				}
			})
		}
	}
}

func TestDecayClipRefusesInvalidPlans(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	for _, panel := range []float64{60, 120, 144, 0, math.NaN(), math.Inf(1)} {
		c := config.Default()
		c.NominalHz, c.CRTHz = panel, 96
		r := &NativeRenderer{Config: c, DecaySweep: true}
		l := renderLoop{r: r, p: &pictureState{}, cfgs: []config.Config{c}, setup: make(chan []pictureSetup, 1)}
		v := variantPlan{plan: clock.PlanResult{Beam: true, CRTHz: 96, FPH: clock.New(5, 2)}, info: PlanInfo{Beam: true}, fph: clock.New(5, 2)}
		l.replan(renderPlanUpdate{variants: []variantPlan{v}})
		if l.plan.Beam || r.Plan().Beam {
			t.Fatalf("panel %g allowed", panel)
		}
	}
	c := config.Default()
	c.NominalHz, c.CRTHz = 240, 96
	plan, _ := calibration.DecayPlan(240, 96)
	for _, rate := range []float64{72, 0, math.NaN(), math.Inf(1)} {
		bad := plan
		bad.CRTHz = rate
		if decayPlanAllowed(c, bad, bad.FPH) {
			t.Fatalf("accepted actual tube rate %g", rate)
		}
	}
	if n := testing.AllocsPerRun(1000, func() { _ = decayPlanAllowed(c, plan, plan.FPH) }); n != 0 {
		t.Fatal("gate allocates", n)
	}
}

func TestDecayTextKeepsRefusalReason(t *testing.T) {
	for _, tc := range []struct{ message, blocked, safety, want string }{
		{"DECAY CALIBRATION: INVALID TUBE CADENCE - BEAM REFUSED", "", "safe mode: beam off", "INVALID TUBE CADENCE"},
		{"MEDIA ERROR: decode failed - ESC QUITS", "", "safe mode: beam off", "MEDIA ERROR: decode failed"},
		{"MEDIA ERROR: decode failed - ESC QUITS", "", "HARDWARE TIMING OR CADENCE NOT READY", "MEDIA ERROR: decode failed"},
		{"playing", "OUTPUT CHANGED", "", "OUTPUT CHANGED"},
		{"playing", "", "missed present burst: beam disabled", "missed present burst"},
		{"", "", "", "B WHEN READY"},
	} {
		m := NewModel(config.Default())
		m.decay = &decayState{scene: "field"}
		m.Message, m.Blocked, m.Safety.Reason = tc.message, tc.blocked, tc.safety
		text := m.osdText(m.Snapshot())
		if !strings.Contains(text, tc.want) || !strings.Contains(text, "DECAY") {
			t.Fatalf("label %q missing %q", text, tc.want)
		}
	}
	m := NewModel(config.Default())
	m.Message = "MEDIA ERROR: decode failed - ESC QUITS"
	if text := m.decayText(Snapshot{Beam: true}); !strings.Contains(text, "BEAM OFF - MEDIA ERROR") {
		t.Fatalf("renderer withdrawal hidden by stale beam snapshot: %q", text)
	}
}
