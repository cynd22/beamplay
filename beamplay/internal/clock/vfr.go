package clock

import (
	"errors"
	"math"
)

// PlanVFR follows BUILD_SPEC §4.6's timestamp policy. A mixed 24/30 source
// uses a fixed CRT grid (60 Hz unless overridden) and original timestamps,
// with no speed resample. Unknown VFR uses the same timestamp policy.
func PlanVFR(rates []Rational, measuredHz, nominalHz, targetCRTHz float64) (PlanResult, error) {
	for _, rate := range rates {
		if !rate.Valid() {
			return PlanResult{}, errors.New("clock: invalid VFR rate")
		}
		if rate.Float64() > measuredHz/2 {
			return PlanResult{Speed: 1, Reason: "VFR: source exceeds half panel refresh"}, nil
		}
	}
	if !finitePositive(measuredHz) || !finitePositive(nominalHz) {
		return PlanResult{}, errors.New("clock: invalid planner rate")
	}
	if targetCRTHz == 0 {
		targetCRTHz = 60
	}
	if !finitePositive(targetCRTHz) {
		return PlanResult{}, errors.New("clock: invalid VFR CRT rate")
	}
	// Choose the tube grid directly: VFR has no synthetic fixed-rate
	// source to round or resample. Rates still follow measured timing.
	result := PlanResult{Speed: 1, Reason: "VFR: no tube grid within ±0.5% with fph ≥2 and denominator ≤5"}
	best := math.Inf(1)
	for den := uint64(1); den <= 5; den++ {
		num := math.Round(nominalHz / targetCRTHz * float64(den))
		if num < 2*float64(den) || num > float64(uint64(1)<<53) {
			continue
		}
		ratio := New(uint64(num), den)
		distance := math.Abs(nominalHz/ratio.Float64()/targetCRTHz - 1)
		if distance <= SpeedTolerance && distance < best {
			result = PlanResult{FPH: ratio, CRTHz: measuredHz / ratio.Float64(), Speed: 1, Beam: true, Reason: "VFR: cadence by timestamp"}
			best = distance
		}
	}
	return result, nil
}

// PlanPulldown runs the CRT at exactly targetHz (snapped to an exact
// refresh ratio) with real-time playback: source frames change at beam-pass
// boundaries by timestamp, so they get uneven whole numbers of passes (e.g.
// 2,3,2,3,2 for 30p at 72 Hz), like NTSC 3:2 pulldown on a 60 Hz TV.
func PlanPulldown(targetHz, measuredHz, nominalHz float64) (PlanResult, error) {
	if !finitePositive(targetHz) || targetHz < 20 || targetHz > nominalHz/2 {
		return PlanResult{}, errors.New("clock: pulldown needs a CRT rate between 20 Hz and half the panel rate")
	}
	hz := uint64(math.Round(targetHz))
	result, err := Plan(New(hz, 1), measuredHz, nominalHz, float64(hz))
	if err != nil {
		return result, err
	}
	result.Speed = 1
	result.Flashes = 0
	result.Reason = "pulldown: frames by timestamp"
	return result, nil
}
