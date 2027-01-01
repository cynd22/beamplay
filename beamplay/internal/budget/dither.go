package budget

import (
	"errors"
	"math"
)

// DitherPQ follows output.glsl's unsigned hash after PQ encode. The final cap
// preserves BUILD_SPEC §4.5's physical headroom even when positive noise and
// nearest quantization would otherwise brighten a pixel already at the ceiling.
// The cap lies on the 16-bit PNG grid below a safe 10-bit output code, so both
// PNG rounding and a later 10-bit swapchain conversion preserve the ceiling.
func DitherPQ(code float64, x, y, seed uint32, peakNits, referenceNits float64, mapping Mapping) (float64, error) {
	if code < 0 || code > 1 || math.IsNaN(code) || math.IsInf(code, 0) || !positive(peakNits) || !positive(referenceNits) || (mapping != PQRelative && mapping != PQAbsolute) {
		return 0, errors.New("budget: invalid PQ dither input")
	}
	ceiling := Headroom * peakNits
	cap, _ := Encode(ceiling, referenceNits, mapping)
	physical := func(c float64) float64 {
		n := PQDecode(c)
		if mapping == PQRelative {
			n *= referenceNits / 203
		}
		return n
	}
	// The decode check handles exact grid boundaries where pow roundoff could
	// otherwise floor an encoded ceiling to one unsafe code above it.
	level10 := math.Floor(cap * 1023)
	for level10 > 0 && physical(level10/1023) > ceiling {
		level10--
	}
	cap = math.Floor(level10/1023*65535) / 65535
	for cap > 0 && physical(cap) > ceiling {
		cap = (math.Round(cap*65535) - 1) / 65535
	}
	h := x*1664525 + y*1013904223 + seed*747796405
	h ^= h >> 16
	h *= 2246822519
	h ^= h >> 13
	code += (float64(h&65535)/65535 - .5) / 1023
	return math.Max(0, math.Min(code, cap)), nil
}
