package beamref

import (
	"beamplay/internal/budget"
	"math"
)

// PictureLight describes the light after the grille: the glass adds steady
// black lift to each channel, independently of the grille's transmission.
// Bars have no light at all (BUILD_SPEC §4.2; output.glsl's picture contract).
func PictureLight(masked RGB, slot, lift float64, inside bool) RGB {
	var nits RGB
	if inside {
		for c := range nits {
			nits[c] = masked[c]*slot + lift
		}
	}
	return nits
}

// Output is the §4.5 output calibration. The reference uses budget's ST 2084
// functions, but independently chooses the highest safe integer 10-bit code.
type Output struct {
	Peak, Reference  float64
	Absolute, Dither bool
	Seed             uint32
}

func (o Output) scale() float64 {
	if o.Absolute {
		return 1
	}
	return 203 / o.Reference
}

// Ceiling10 finds the last code whose decoded physical light is safe. A
// decode search avoids depending on the shader's encode/floor/epsilon recipe.
func (o Output) Ceiling10() int {
	lo, hi := 0, 1023
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if budget.PQDecode(float64(mid)/1023)/o.scale() <= .95*o.Peak {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// Dither is the documented spatial/temporal unsigned hash, uniformly mapped
// to [-half, half] of one 10-bit step. Integer wrapping is explicit here.
// Seeds are 16-bit refresh seeds at the public Refresh boundary.
func Dither(x, y int, seed uint32) float64 {
	h := (uint64(uint32(x))*1664525 + uint64(uint32(y))*1013904223 + uint64(seed&65535)*747796405) & 0xffffffff
	h = ((h ^ (h / 65536)) * 2246822519) & 0xffffffff
	h ^= h / 8192
	return (float64(h%65536)/65535 - .5) / 1023
}

// Code replaces non-finite physical light with zero before the physical
// clamp, then encodes and dithers it like ordinary black (shader standard).
func (o Output) Code(nits float64, x, y int) float64 {
	if math.IsNaN(nits) || math.IsInf(nits, 0) {
		nits = 0
	}
	nits = math.Max(0, math.Min(nits, .95*o.Peak))
	code := budget.PQEncode(nits * o.scale())
	if o.Dither {
		code += Dither(x, y, o.Seed)
	}
	return math.Max(0, math.Min(code, float64(o.Ceiling10())/1023))
}
