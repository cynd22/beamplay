package clock

import (
	"errors"
	"math"
)

// SpeedTolerance bounds the planner's relative speed error, including its
// existing floating-point allowance.
const SpeedTolerance = 0.005 + 1e-12

type PlanResult struct {
	FPH          Rational
	Flashes      int
	CRTHz, Speed float64
	Beam         bool
	Reason       string
}

func finitePositive(x float64) bool { return x > 0 && !math.IsInf(x, 0) && !math.IsNaN(x) }

// Plan fixes the ratio from the nominal mode; only rates float with measurement.
// A zero target selects TIMING.md's content defaults. No acceptable ratio means
// sample-and-hold, rather than silently changing playback speed too far.
func Plan(source Rational, measuredHz, nominalHz, targetCRTHz float64) (PlanResult, error) {
	if !source.Valid() || !finitePositive(source.Float64()) || !finitePositive(measuredHz) || !finitePositive(nominalHz) || targetCRTHz < 0 || math.IsNaN(targetCRTHz) || math.IsInf(targetCRTHz, 0) {
		return PlanResult{}, errors.New("clock: invalid planner rate")
	}
	f := source.Float64()
	off := PlanResult{Speed: 1, Reason: "no cadence within ±0.5% with fph ≥2 and denominator ≤5"}
	// A source just above half the measured rate can still fit at fph 2
	// by slowing down within the permitted speed error.
	if f*(1-SpeedTolerance) > measuredHz/2 {
		off.Reason = "source exceeds half panel refresh"
		return off, nil
	}
	n := nominalSource(source).Float64()
	if targetCRTHz == 0 {
		switch {
		case n <= 24.1:
			// 96 Hz (4 flashes, fph 5/2 at 240 Hz) is flicker-free at
			// about 250 nits where 72 Hz flickered, and its seams
			// move on their own (120 Hz's fixed fph-2 seam was visible).
			targetCRTHz = 96
		case n <= 25.1:
			// 4 flashes like film's 96: 50 Hz would flicker like 72 did.
			targetCRTHz = 100
		case n <= 30.1:
			// 30p content (checked on a 480p DVD source): 120 Hz is clearly
			// steadier than 60 Hz, and 72 Hz with pulldown flickers strongly.
			targetCRTHz = 120
		default:
			targetCRTHz = n
		}
	}
	bestDistance, bestSpeed := math.Inf(1), math.Inf(1)
	var best PlanResult
	// The limit bounds malformed media rates and keeps planner work out of the
	// render loop. Real video rates require far fewer than 1024 flashes.
	maxK := math.Min(1024, math.Ceil(nominalHz/(2*n))+1)
	for k := 1; float64(k) <= maxK; k++ {
		desired := nominalHz / (n * float64(k))
		for den := uint64(1); den <= 5; den++ {
			center := math.Round(desired * float64(den))
			if center > float64(uint64(1)<<53) {
				continue
			}
			for delta := -1; delta <= 1; delta++ {
				numerator := center + float64(delta)
				if numerator < 2*float64(den) {
					continue
				}
				ratio := New(uint64(numerator), den)
				crt := measuredHz / ratio.Float64()
				speed := crt / (f * float64(k))
				if math.Abs(speed-1) > SpeedTolerance {
					continue
				}
				distance := math.Abs(crt - targetCRTHz)
				speedError := math.Abs(speed - 1)
				better := distance < bestDistance-1e-10 || (math.Abs(distance-bestDistance) < 1e-10 && (speedError < bestSpeed-1e-10 || (math.Abs(speedError-bestSpeed) < 1e-10 && (!best.Beam || ratio.Den < best.FPH.Den))))
				if better {
					best = PlanResult{FPH: ratio, Flashes: k, CRTHz: crt, Speed: speed, Beam: true}
					bestDistance, bestSpeed = distance, speedError
				}
			}
		}
	}
	if !best.Beam {
		return off, nil
	}
	return best, nil
}

func nominalSource(source Rational) Rational {
	f := source.Float64()
	n := math.Round(f)
	if n >= 1 && math.Abs(n-f)/f < 0.0015 {
		return New(uint64(n), 1)
	}
	return source
}

type Cadence struct {
	Source, PlayedAs, FPH Rational
	Flashes               int
	CRTHz, Speed          float64
}

// TableCadences reproduces TIMING.md's reference generator, including its
// longer-denominator explanatory rows. Runtime Plan enforces the spec's ≤5.
func TableCadences(source Rational, panelHz uint64) []Cadence {
	if !source.Valid() || panelHz == 0 {
		return nil
	}
	n := nominalSource(source)
	var rows []Cadence
	for k := uint64(1); k <= 6; k++ {
		crt := n.Float64() * float64(k)
		if crt < 45 || crt > float64(panelHz)/2 {
			continue
		}
		rows = append(rows, Cadence{source, n, New(panelHz*n.Den, n.Num*k), int(k), crt, n.Float64() / source.Float64()})
	}
	return rows
}
