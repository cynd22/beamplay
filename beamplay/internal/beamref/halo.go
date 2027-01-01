package beamref

import "math"

// HaloField is one already blurred sample: RGB is blur(field)/scanT and
// SourceEnergy is blur(max(field)^2)/scanT. Blur generation is a separate
// feature; this reference checks how the three samples are flashed and masked.
type HaloField struct {
	Light        RGB
	SourceEnergy float64
}

// Halo follows halo.glsl's documented energy contract. A field scatters R
// times its shaped level per cycle on average. Its energy-weighted source
// level determines the duration; height follows from energy / duration.
type Halo struct {
	Reserve, Shape, Peak    float64
	FPH, Gain, Phase        float64
	Beam                    bool
	Soften, MinFlash, Decay float64
}

// flashFraction integrates a unit-height flash over one refresh. With decay,
// its cumulative light is a linear hold followed by an exponential approach
// to the total energy. Subtracting cumulative values is independent of the
// shader's separate overlap and tail interval calculations.
func flashFraction(start, energy, window, soften, minFlash, decay, fph float64) float64 {
	if decay <= 0 {
		duration := math.Min(fph, math.Max(energy, minFlash))
		return energy / duration * WindowLight(start, start+duration, window, soften)
	}
	hold := math.Max(0, energy-decay)
	amplitude := math.Min(1, energy/decay)
	cumulative := func(t float64) float64 {
		t = math.Max(0, t-start)
		return math.Min(t, hold) + amplitude*decay*(-math.Expm1(-math.Max(0, t-hold)/decay))
	}
	return cumulative(window+1) - cumulative(window)
}

func (h Halo) level(v float64) float64 {
	v = math.Max(0, math.Min(1, v))
	return (1-h.Shape)*v*v + h.Shape*v
}

// Light returns physical nits before the halo mask. Samples are current,
// previous, two cycles ago, just like History. Position is the row centre
// divided by target height. A steady halo rolls with the field drawn there.
func (h Halo) Light(fields [3]HaloField, position float64) RGB {
	var out RGB
	if h.Reserve <= 0 {
		return out
	}
	if !h.Beam || h.Peak <= 0 {
		age := 0
		if h.Beam {
			age = 2
			if position*h.FPH < h.Phase*h.FPH+1 {
				age = 1
			}
		}
		for c := range out {
			out[c] = h.Reserve * h.level(fields[age].Light[c])
		}
		return out
	}
	for age, f := range fields {
		brightest := math.Max(f.Light[0], math.Max(f.Light[1], f.Light[2]))
		// halo.glsl documents a 0.001-nit average dark-area cutoff and
		// bounds flash lengths to [0.001, fph] refreshes.
		if brightest <= 0 || h.Reserve*h.level(brightest) < .001 {
			continue
		}
		duration := math.Max(.001, math.Min(h.FPH, f.SourceEnergy/brightest*h.FPH*h.Gain))
		fraction := flashFraction((position+float64(1-age))*h.FPH, duration, h.Phase*h.FPH, h.Soften, h.MinFlash, h.Decay, h.FPH)
		for c := range out {
			average := h.Reserve * h.level(f.Light[c])
			height := math.Min(h.Peak, average*h.FPH/duration)
			out[c] += height * fraction
		}
	}
	return out
}

// MaskHalo carries a share of the highlight grille, dividing by its mean
// transmission to preserve average light. The peak applies after summing
// history and weighting (overlapping decay tails must remain safe).
func MaskHalo(light RGB, pattern RGB, patternMean, strength, share, peak float64) RGB {
	strength = math.Max(0, math.Min(1, strength))
	share = math.Max(0, math.Min(1, share))
	for c := range light {
		removed := share * strength
		light[c] *= (1 - removed*(1-pattern[c])) / (1 - removed*(1-patternMean))
		if peak > 0 {
			light[c] = math.Min(light[c], peak)
		}
	}
	return light
}
