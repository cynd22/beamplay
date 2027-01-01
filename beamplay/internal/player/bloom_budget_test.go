package player

import (
	"math"
	"testing"

	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/signal"
)

// The budget's scanline transmission is the light a white field keeps under
// the bloom model: white lines draw at sigma_bright (beam_sigma), whatever
// beam_bloom does to darker lines, so the 0.95 x peak ceiling stays exact
// when bloom widens bright lines. Also logs how far max white rises with
// sigma_bright 0.42 over 0.32 under slot 8's settings (peak 400 assumed).
func TestBloomBudgetUsesWhiteSpot(t *testing.T) {
	meta := media.Metadata{Width: 720, Height: 480, FrameRate: media.Rate{Num: 24000, Den: 1001}, SAR: media.Rate{Num: 8, Den: 9}}
	slot8 := func(sigma, bloom float64) config.Config {
		c := config.Default()
		c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
		c.WhiteNits, c.ScanlineFit, c.TubeLines, c.BlackLift, c.MaskSize, c.MaskStrength = 230, "fill", 480, .2, 3, .5
		c.Halation, c.HalationRadius, c.HalationShape, c.HalationKernel, c.HalationSpill, c.HalationMask, c.HalationStrobe, c.Diffusion = .025, .05, .2, "ring", true, .4, true, .05
		c.BeamSigma, c.BeamBloom = sigma, bloom
		return c
	}
	maxWhite := func(c config.Config) (float64, variantPlan) {
		v, err := planVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		r := budget.Request{WhiteNits: 1e4, PeakNits: c.PeakNits, Gain: c.Gain, MaskTransmission: v.maskTransmission, ScanlineTransmission: v.scanTransmission, WhiteLuminance: v.white,
			SteadyNits: c.BlackLift, SteadyFraction: c.Halation, HaloStrobe: c.HalationStrobe, HaloMask: c.HalationMask}
		b, err := budget.Compute(r)
		if err != nil {
			t.Fatal(err)
		}
		return b.WhiteNits, v
	}
	for _, sb := range [][2]float64{{.32, 0}, {.42, .12}, {.46, .18}} {
		_, v := maxWhite(slot8(sb[0], sb[1]))
		pitch := v.setup.Rect.Pitch
		// White light per row under the bloom model, averaged over a
		// period of rows (64 x pitch covers fractional pitches).
		rows := int(math.Round(pitch * 64))
		total := 0.0
		for row := range rows {
			lo := float64(row) / pitch
			hi := lo + 1/pitch
			for l := math.Floor(lo) - 3; l <= math.Floor(hi)+3; l++ {
				light := signal.SpotLight(1, lo, hi, l+.5, pitch, sb[0], sb[0]-sb[1])
				// White draws exactly the profile Transmission sums.
				if w := signal.Weight(lo, hi, l+.5, pitch, sb[0]); math.Abs(light-w) > 1e-12 {
					t.Fatalf("white spot %g != white profile %g", light, w)
				}
				total += light
			}
		}
		if model := total / float64(rows); math.Abs(v.scanTransmission-model) > 2e-3 {
			t.Fatalf("sigma %g bloom %g: budget transmission %g, bloom model's white %g", sb[0], sb[1], v.scanTransmission, model)
		}
	}
	w32, v32 := maxWhite(slot8(.32, 0))
	w42, v42 := maxWhite(slot8(.42, .12))
	w46, v46 := maxWhite(slot8(.46, .18))
	t.Logf("slot 8 max white: sigma 0.32 %.1f nits (scan T %.4f) | 0.42/bloom 0.12 %.1f nits (T %.4f, %+.1f%%) | 0.46/bloom 0.18 %.1f nits (T %.4f, %+.1f%%)",
		w32, v32.scanTransmission, w42, v42.scanTransmission, 100*(w42/w32-1), w46, v46.scanTransmission, 100*(w46/w32-1))
	if w42 <= w32 {
		t.Fatalf("wider white lines should raise max white: %g vs %g", w42, w32)
	}
}
