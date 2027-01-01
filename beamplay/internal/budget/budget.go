// Package budget enforces the headroom ceiling in BUILD_SPEC §4.5.
package budget

import (
	"errors"
	"math"
)

const Headroom = 0.95

type Request struct {
	WhiteNits, PeakNits, Gain, MaskTransmission, ScanlineTransmission float64
	// WhiteLuminance is the luminance of the field's white (tube colour: a
	// 9300 K white has its max channel at 1 and Y < 1). 0 means 1.
	WhiteLuminance float64
	// Steady light stacks on the flash, so it is reserved under the ceiling:
	// SteadyNits fixed nits (black lift) plus SteadyFraction x white
	// (halation). Both 0 = the original budget exactly.
	SteadyNits, SteadyFraction float64
	// HaloStrobe: the SteadyFraction light (halation) flashes with the beam
	// instead (halo.glsl): same average, but its peak is up to
	// StrobeFactor x the steady reserve, and that peak is what stacks on the
	// flash. See StrobeFactor.
	HaloStrobe bool
	// HaloMask (halation_mask, 0-1): the halo carries this share of the
	// grille, divided by its mean so its average is unchanged; where a
	// channel's stripe is open it is up to MaskFactor x the unmasked halo,
	// and that peak is reserved too. 0 (or MaskTransmission 1) = unmasked.
	//
	// Spill-only halation (halation_spill) needs no term: the spill is at
	// most the halo, so the reserve still bounds it. It cannot shrink in
	// general: a dim pixel can flash at the full slot (its flash is short,
	// not lower) while its bright surroundings spill nearly the whole halo
	// onto it.
	HaloMask float64
}

// MaskFactor is the masked halo's most over the unmasked halo:
// 1 / mix(1, maskTransmission, mask), the grille's open stripe over the
// mean the halo is normalised by (halo.glsl halo_mask_weight). A relative
// 1e-6 covers the shader's float32 maths, so the ceiling holds exactly.
func MaskFactor(maskTransmission, mask float64) float64 {
	if !(mask > 0) {
		return 1
	}
	return (1 + 1e-6) / (1 - mask*(1-maskTransmission))
}

// StrobeFactor is the strobed halo's peak over its average-matching steady
// height R: the halo flashes for the energy-weighted flash length of the
// light it scatters (f x fph x gain refreshes, f its field level), at
// R x level / (f x gain). The halo level is blur(f)/scanT and the shader's
// f is blur(max f^2)/blur(f) >= blur(f) (Cauchy-Schwarz), so the peak is at
// most R / (scanT x gain). (A one-refresh flash would cost fph x R; the
// beam's flashes are that short only for the dimmest light, and the halo
// is lit for as long as its sources are.)
func StrobeFactor(scanlineTransmission, gain float64) float64 {
	return 1 / (scanlineTransmission * gain)
}

type Result struct {
	WhiteNits, SlotNits, CeilingNits float64
	// ReserveNits is SteadyFraction x WhiteNits: the most halation may add
	// per channel (slot + SteadyNits + ReserveNits <= ceiling).
	ReserveNits float64
	// HaloPeakNits is the most the halo may add per channel at any instant:
	// ReserveNits steady, ReserveNits x StrobeFactor strobed, times
	// MaskFactor (slot + SteadyNits + HaloPeakNits <= ceiling).
	HaloPeakNits float64
	Lowered      bool
}

func positive(x float64) bool { return x > 0 && !math.IsNaN(x) && !math.IsInf(x, 0) }
func Compute(r Request) (Result, error) {
	if r.WhiteNits < 0 || math.IsNaN(r.WhiteNits) || math.IsInf(r.WhiteNits, 0) || !positive(r.PeakNits) || !positive(r.Gain) || r.Gain > 1 || !positive(r.MaskTransmission) || r.MaskTransmission > 1 || !positive(r.ScanlineTransmission) || r.ScanlineTransmission > 1 {
		return Result{}, errors.New("budget: invalid brightness or transmission")
	}
	y := r.WhiteLuminance
	if y == 0 {
		y = 1
	}
	if !positive(y) || y > 1 || r.SteadyNits < 0 || math.IsNaN(r.SteadyNits) || math.IsInf(r.SteadyNits, 0) || r.SteadyFraction < 0 || math.IsNaN(r.SteadyFraction) || r.SteadyFraction > 1 || !(r.HaloMask >= 0 && r.HaloMask <= 1) {
		return Result{}, errors.New("budget: invalid white luminance or steady light")
	}
	transmission := r.Gain * r.MaskTransmission * r.ScanlineTransmission * y
	if !positive(transmission) {
		return Result{}, errors.New("budget: transmission underflow")
	}
	ceiling := Headroom * r.PeakNits
	if r.SteadyNits == 0 && r.SteadyFraction == 0 {
		slot := math.Min(r.WhiteNits/transmission, ceiling)
		white := math.Min(r.WhiteNits, slot*transmission)
		return Result{white, slot, ceiling, 0, 0, r.WhiteNits > ceiling*transmission}, nil
	}
	// slot + SteadyNits + factor x SteadyFraction x slot x transmission <= ceiling.
	factor := MaskFactor(r.MaskTransmission, r.HaloMask)
	if r.HaloStrobe {
		factor *= StrobeFactor(r.ScanlineTransmission, r.Gain)
	}
	available := ceiling - r.SteadyNits
	if !positive(available) {
		return Result{}, errors.New("budget: steady light exceeds the ceiling")
	}
	maxSlot := available / (1 + factor*r.SteadyFraction*transmission)
	slot := math.Min(r.WhiteNits/transmission, maxSlot)
	white := math.Min(r.WhiteNits, slot*transmission)
	reserve := r.SteadyFraction * white
	return Result{white, slot, ceiling, reserve, factor * reserve, r.WhiteNits > maxSlot*transmission}, nil
}

// Clamp is the physical-light ceiling reference. Non-finite light becomes
// black, with the violation still reported to diagnostics.
func Clamp(nits, peakNits float64) (float64, bool) {
	if !positive(peakNits) {
		return 0, true
	}
	ceiling := Headroom * peakNits
	if math.IsNaN(nits) || math.IsInf(nits, 0) {
		return 0, true
	}
	if nits > ceiling {
		return ceiling, true
	}
	if nits < 0 {
		return 0, true
	}
	return nits, false
}

type Mapping string

const (
	PQRelative    Mapping = "pq-relative"
	PQAbsolute    Mapping = "pq-absolute"
	SCRGBRelative Mapping = "scrgb-relative"
)

// Encode isolates the two unconfirmed KWin mapping hypotheses. Desired nits
// are physical panel light: relative PQ precompensates R/203, scRGB uses R.
func Encode(nits, referenceNits float64, mapping Mapping) (float64, error) {
	if nits < 0 || math.IsNaN(nits) || math.IsInf(nits, 0) || !positive(referenceNits) {
		return 0, errors.New("budget: invalid luminance")
	}
	switch mapping {
	case PQRelative:
		return PQEncode(nits * 203 / referenceNits), nil
	case PQAbsolute:
		return PQEncode(nits), nil
	case SCRGBRelative:
		return nits / referenceNits, nil
	default:
		return 0, errors.New("budget: unknown output mapping")
	}
}

// ST 2084 is absolute in 10,000-nit units. Constants are exact rational
// fractions from the standard, not a gamma approximation.
func PQEncode(nits float64) float64 {
	if !(nits > 0) {
		return 0
	}
	const m1 = 2610.0 / 16384
	const m2 = 2523.0 / 32
	const c1 = 3424.0 / 4096
	const c2 = 2413.0 / 128
	const c3 = 2392.0 / 128
	y := math.Pow(math.Min(nits, 10000)/10000, m1)
	return math.Pow((c1+c2*y)/(1+c3*y), m2)
}
func PQDecode(code float64) float64 {
	if !(code > 0) {
		return 0
	}
	const m1 = 2610.0 / 16384
	const m2 = 2523.0 / 32
	const c1 = 3424.0 / 4096
	const c2 = 2413.0 / 128
	const c3 = 2392.0 / 128
	y := math.Pow(math.Min(code, 1), 1/m2)
	return 10000 * math.Pow(math.Max(y-c1, 0)/(c2-c3*y), 1/m1)
}
