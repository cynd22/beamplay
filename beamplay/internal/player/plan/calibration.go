package plan

import (
	"beamplay/internal/clock"
	"fmt"
	"math"
)

// CalibrationCadence fixes the calibration cadence to the same whole refresh ratios
// as 96/120 Hz playback on a 240 Hz panel. The measured tube rate may vary
// only within the normal planner's speed tolerance of the requested rate.
func CalibrationCadence(panelHz, crtHz float64) (clock.PlanResult, error) {
	var ratio clock.Rational
	switch crtHz {
	case 96:
		ratio = clock.New(5, 2)
	case 120:
		ratio = clock.New(2, 1)
	default:
		return clock.PlanResult{}, errDecayRate
	}
	actual := panelHz / ratio.Float64()
	if math.IsNaN(actual) || math.IsInf(actual, 0) ||
		ratio.Num < 2*ratio.Den || math.Abs(actual/crtHz-1) > clock.SpeedTolerance ||
		actual < 96*(1-clock.SpeedTolerance) {
		return clock.PlanResult{}, errDecayRate
	}
	return clock.PlanResult{FPH: ratio, CRTHz: actual, Speed: 1, Beam: true, Reason: "decay calibration: frames by timestamp"}, nil
}

var errDecayRate = fmt.Errorf("decay calibration needs a 96 or 120 Hz request on a panel near 240 Hz, with tube rate >=96 Hz within planner tolerance and at least two refreshes per cycle")
