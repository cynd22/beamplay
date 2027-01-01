// Package beamref is the linear-light CPU reference for the Blur Busters
// and Timothy Lottes beam simulator (BUILD_SPEC §4.3).
package beamref

import "math"

type RGB [3]float64

// History is ordered current, previous CRT cycle, two cycles ago. The current
// field starts one cycle ahead of the phase window, preserving upstream's
// top-edge seam fix; the ring rotates at CRT-cycle boundaries.
type History [3]RGB

func Overlap(aStart, aEnd, bStart, bEnd float64) float64 {
	return math.Max(0, math.Min(aEnd, bEnd)-math.Max(aStart, bStart))
}

// PhotonBudget clips energy length to one CRT cycle. It does not clip field
// images: negative wide-gamut channels simply cannot emit negative photons.
func PhotonBudget(brightness, fph, gain float64) float64 {
	if !(brightness > 0) || !(gain > 0) || !(fph >= 2) {
		return 0
	}
	return math.Min(brightness*fph*gain, fph)
}

// Emit is a direct port of getPixelFromSimulatedCRT without upstream's sRGB
// decode/encode and LCD inversion slew. tubePosition is top=0, bottom=1;
// phase is computed independently from integer MSC, never accumulated here.
func Emit(history History, phase, tubePosition, fph, gain float64) RGB {
	return EmitSoft(history, phase, tubePosition, fph, gain, 0)
}

func rampIntegral(x, w float64) float64 {
	switch {
	case x <= -w/2:
		return 0
	case x >= w/2:
		return x
	}
	q := x + w/2
	return q * q / (2 * w)
}

// WindowLight is the light of [a,b] in refresh window [s,s+1] whose edges
// ramp over width w (refreshes). Consecutive windows tile, but EmitShaped
// can drop light after a field leaves its three-cycle history.
// w=0 is upstream's exact hard-edged Overlap.
func WindowLight(a, b, s, w float64) float64 {
	if w <= 0 {
		return Overlap(a, b, s, s+1)
	}
	// Wholly outside the ramped window is exactly 0 (as in beam.glsl).
	if b <= a || b <= s-w/2 || a >= s+1+w/2 {
		return 0
	}
	return (rampIntegral(b-s, w) - rampIntegral(a-s, w)) - (rampIntegral(b-s-1, w) - rampIntegral(a-s-1, w))
}

// EmitSoft is Emit with refresh-window edges softened over w refreshes.
func EmitSoft(history History, phase, tubePosition, fph, gain, w float64) RGB {
	return EmitShaped(history, phase, tubePosition, fph, gain, w, 0)
}

// EmitPhosphor mirrors the shader's decay path: each flash holds at full
// strength for e-tau then decays exponentially with time constant tau
// (refreshes); flashes shorter than tau are a fainter decay. Hard windows;
// finite history truncates tails, and the one-slot per-refresh cap discards
// tails overlapping the next flash. Flat white at gain 1, tau .25 loses
// ~1.5% at fph 2 and ~1.2% at 2.5 averaged over rows (worst ~4.6% / ~2.1%).
// With tau <= 0 it falls back to Emit, as the shader does with decay off.
func EmitPhosphor(history History, phase, tubePosition, fph, gain, tau float64) RGB {
	if tau <= 0 {
		return Emit(history, phase, tubePosition, fph, gain)
	}
	var out RGB
	if !(fph >= 2) || !(tau > 0) || math.IsInf(fph, 0) || math.IsNaN(phase) || math.IsNaN(tubePosition) || math.IsNaN(gain) {
		return out
	}
	s := phase * fph
	tubeFrame := tubePosition * fph
	tail := func(a, t1 float64) float64 {
		lo, hi := math.Max(s, t1), s+1
		if hi <= lo {
			return 0
		}
		return a * tau * (math.Exp(-(lo-t1)/tau) - math.Exp(-(hi-t1)/tau))
	}
	for ch := 0; ch < 3; ch++ {
		for age := 0; age < 3; age++ {
			t := tubeFrame + float64(1-age)*fph
			e := PhotonBudget(history[age][ch], fph, gain)
			switch {
			case e <= 0:
			case e >= tau:
				out[ch] += Overlap(t, t+e-tau, s, s+1) + tail(1, t+e-tau)
			default:
				out[ch] += tail(e/tau, t)
			}
		}
		out[ch] = math.Min(out[ch], 1)
	}
	return out
}

// EmitShaped adds a minimum flash length: a pixel whose photon budget e is
// shorter than minFlash refreshes emits for minFlash at intensity e/minFlash
// (capped at one cycle). Minimum length preserves energy; softened windows
// can lose the end of a long flash on bottom rows. minFlash 0 is EmitSoft.
func EmitShaped(history History, phase, tubePosition, fph, gain, w, minFlash float64) RGB {
	var out RGB
	if !(fph >= 2) || math.IsInf(fph, 0) || math.IsNaN(phase) || math.IsNaN(tubePosition) || math.IsNaN(gain) {
		return out
	}
	fStart := phase * fph
	tubeFrame := tubePosition * fph
	for ch := 0; ch < 3; ch++ {
		for age := 0; age < 3; age++ {
			start := tubeFrame + float64(1-age)*fph
			energy := PhotonBudget(history[age][ch], fph, gain)
			if energy <= 0 {
				continue
			}
			length := math.Min(math.Max(energy, minFlash), fph)
			out[ch] += energy / length * WindowLight(start, start+length, fStart, w)
		}
	}
	return out
}

// flashLight is the shader's flash_light: the light of one flash of energy e
// (slot-refreshes) starting at t that lands in the refresh window [s, s+1],
// in whichever shape is enabled (decay tau, else min flash and soften w).
func flashLight(t, e, s, fph, w, minFlash, tau float64) float64 {
	if e <= 0 {
		return 0
	}
	if tau > 0 {
		tail := func(a, t1 float64) float64 {
			lo, hi := math.Max(s, t1), s+1
			if hi <= lo {
				return 0
			}
			return a * tau * (math.Exp(-(lo-t1)/tau) - math.Exp(-(hi-t1)/tau))
		}
		if e >= tau {
			return Overlap(t, t+e-tau, s, s+1) + tail(1, t+e-tau)
		}
		return tail(e/tau, t)
	}
	length := math.Min(math.Max(e, minFlash), fph)
	return e / length * WindowLight(t, t+length, s, w)
}

// EmitBalanced is the beam with the colour-balanced flash (flash_balance,
// beam.glsl): within one field, a channel of energy e is given the time
// profile of a flash of energy e' = e + balance x (eMax - e), eMax being the
// field's brightest channel at this pixel, scaled by e/e'. At balance 1 all
// three channels start, hold and fade together (no colour fringe on tracked
// motion); each channel keeps its energy e, and no channel exceeds its
// share e/e' <= 1 of a slot per field. A grey pixel (e = eMax) is unchanged
// bit for bit. balance <= 0 is exactly EmitPhosphor (tau > 0) or EmitShaped.
func EmitBalanced(history History, phase, tubePosition, fph, gain, w, minFlash, tau, balance float64) RGB {
	if !(balance > 0) {
		if tau > 0 {
			return EmitPhosphor(history, phase, tubePosition, fph, gain, tau)
		}
		return EmitShaped(history, phase, tubePosition, fph, gain, w, minFlash)
	}
	var out RGB
	if !(fph >= 2) || math.IsInf(fph, 0) || math.IsNaN(phase) || math.IsNaN(tubePosition) || math.IsNaN(gain) {
		return out
	}
	s := phase * fph
	tubeFrame := tubePosition * fph
	for age := 0; age < 3; age++ {
		t := tubeFrame + float64(1-age)*fph
		var e RGB
		for ch := range e {
			e[ch] = PhotonBudget(history[age][ch], fph, gain)
		}
		eMax := math.Max(e[0], math.Max(e[1], e[2]))
		for ch := range e {
			if e[ch] <= 0 {
				continue
			}
			shaped := eMax
			if balance < 1 {
				shaped = e[ch] + balance*(eMax-e[ch])
			}
			light := flashLight(t, shaped, s, fph, w, minFlash, tau)
			if shaped != e[ch] {
				light *= e[ch] / shaped
			}
			out[ch] += light
		}
	}
	if tau > 0 {
		for ch := range out {
			out[ch] = math.Min(out[ch], 1)
		}
	}
	return out
}
