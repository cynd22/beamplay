package player

import (
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"fmt"
	"strings"
)

// DecaySource enables a calibration-only override of the refresh uniform.
// It never requests a seek, a look rebuild, a blank or a beam transition.
type DecaySource interface{ DecayCalibration() string }

type decayState struct {
	scene string
	index int
}

func (m *Model) selectDecay(k int) {
	if m.decay == nil {
		return
	}
	if k >= 1 && k <= len(calibration.DecaySteps) {
		m.decay.index = k - 1
	}
}

func (m *Model) decayApply(s *Snapshot) {
	if m.decay != nil {
		s.DecayScene = m.decay.scene
		s.DecayValue = calibration.DecaySteps[m.decay.index]
	}
}

func (m *Model) decayText(s Snapshot) string {
	mode := "BEAM OFF - B WHEN READY"
	if s.Beam {
		mode = "BEAM ON"
	}
	if !s.Beam || m.sticky() {
		reason := m.Message
		if m.Blocked != "" {
			reason = m.Blocked
		} else if !strings.HasPrefix(m.Message, "MEDIA ERROR") && m.Safety.Reason != "" && m.Safety.Reason != "safe mode: beam off" && m.Safety.Reason != "beam off" {
			reason = m.Safety.Reason
		}
		if reason != "" {
			mode = "BEAM OFF - " + reason
		}
	}
	return fmt.Sprintf("DECAY %.2F REFRESH  %s\n1:0 2:.10 3:.18 4:.25 5:.35 6:.50\n%s  ESC QUITS", s.DecayValue, s.DecayScene, mode)
}

func (r *NativeRenderer) DecayCalibration() string {
	if r.DecaySweep {
		return "clip"
	}
	return ""
}

func (r *PatternRenderer) DecayCalibration() string { return string(r.DecayScene) }

func (r *PatternRenderer) prepareDecay() error {
	plan, err := calibration.DecayPlan(r.Config.NominalHz, r.Config.CRTHz)
	if err == nil {
		r.Pattern.FPH = plan.FPH
		r.decayHz = plan.CRTHz
	}
	return err
}

// Check both the request and the adopted cadence: a stale or malformed plan
// must not enable the beam even when the display itself qualifies.
func decayPlanAllowed(c config.Config, plan clock.PlanResult, fph clock.Rational) bool {
	want, err := calibration.DecayPlan(c.NominalHz, c.CRTHz)
	return err == nil && plan.Beam && plan.FPH == want.FPH && fph == want.FPH && plan.CRTHz == want.CRTHz
}
