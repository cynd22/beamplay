package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/player/plan"
)

// The native owners keep GPU-facing types here. All decisions are made by
// plan; these conversions leave the render/picture and protocol boundary intact.
// variantPlan is everything per refresh that depends on a variant's preset.
type variantPlan struct {
	plan             clock.PlanResult
	fph              clock.Rational
	setup            pictureSetup
	scanTransmission float64
	message          string
	info             PlanInfo
	// Mask (look items 5): type, geometry and the white transmission the
	// budget uses; whiteY is the tube white's luminance (item 4).
	maskType                int
	maskStripe, maskCell    float32
	maskTransmission, white float64
	// damperRows are the damper wires' centre rows on the panel (look.DamperRows).
	damperRows [2]float32
}

type pictureSetup = plan.PictureSetup

// maskPlan is the mask's mean white transmission (for the budget) and its
// RGB-family stripe/cell geometry (panel px), from the mask knobs of c.
type maskPlan struct {
	transmission float64
	stripe, cell float32
}

// Fail at compile time if the GPU blur limit and the pure planner diverge.
var _ [plan.MaxBlurSigma - gpu.MaxBlurSigma]struct{}
var _ [gpu.MaxBlurSigma - plan.MaxBlurSigma]struct{}

func planningMetadata(m media.Metadata) plan.Metadata {
	w, h, sar := m.DisplayGeometry()
	rates := make([]plan.Rate, len(m.RateSet))
	for i, r := range m.RateSet {
		rates[i] = plan.Rate(r)
	}
	return plan.Metadata{Width: w, Height: h, SAR: plan.Rate(sar), FrameRate: plan.Rate(m.FrameRate), RateSet: rates,
		Color: plan.Color{Primaries: m.Color.Primaries}, Cadence: string(m.Cadence), DecodePath: m.DecodePath}
}

func planVariant(c config.Config, m media.Metadata, w, h int) (variantPlan, error) {
	return planVariantWithDecay(c, m, w, h, false)
}
func planVariantWithDecay(c config.Config, m media.Metadata, w, h int, decay bool) (variantPlan, error) {
	v, err := plan.BuildVariantWithDecay(c, planningMetadata(m), w, h, decay)
	return nativeVariant(v), err
}
func nativeVariant(v plan.Variant) variantPlan {
	return variantPlan{plan: v.Plan, fph: v.FPH, setup: v.Setup, scanTransmission: v.ScanTransmission,
		message: v.Message, info: PlanInfo(v.Info), maskType: v.MaskType, maskStripe: v.MaskStripe, maskCell: v.MaskCell,
		maskTransmission: v.MaskTransmission, white: v.White, damperRows: v.DamperRows}
}
func planMask(v *variantPlan, c config.Config) maskPlan {
	m := plan.PlanMask(&plan.Variant{MaskType: v.maskType, Setup: v.setup}, c)
	return maskPlan{transmission: m.Transmission, stripe: m.Stripe, cell: m.Cell}
}
func trueVFR(m media.Metadata) bool {
	var detected plan.Rate
	if len(m.RateSet) == 1 {
		detected = plan.Rate(m.RateSet[0])
	}
	return plan.HasVariableRate(m.Cadence == media.Variable, plan.Rate(m.FrameRate), detected, len(m.RateSet))
}
func planLogLine(i, count int, c config.Config, m media.Metadata, v variantPlan) string {
	return plan.LogLine(i, count, c, planningMetadata(m), plan.Variant{Plan: v.plan, FPH: v.fph})
}
func subtitleSize(s pictureSetup) (int, int) { return plan.SubtitleSize(s) }
func planVariants(cfgs []config.Config, m media.Metadata, w, h int) ([]variantPlan, error) {
	return planVariantsWithDecay(cfgs, m, w, h, false)
}
func planVariantsWithDecay(cfgs []config.Config, m media.Metadata, w, h int, decay bool) ([]variantPlan, error) {
	vs, err := plan.BuildVariantsWithDecay(cfgs, planningMetadata(m), w, h, decay)
	if err != nil {
		return nil, err
	}
	out := make([]variantPlan, len(vs))
	for i, v := range vs {
		out[i] = nativeVariant(v)
	}
	return out, nil
}

func planningVariants(vs []variantPlan) []plan.Variant {
	out := make([]plan.Variant, len(vs))
	for i, v := range vs {
		out[i] = plan.Variant{Plan: v.plan, FPH: v.fph, Setup: v.setup, ScanTransmission: v.scanTransmission,
			White: v.white, MaskType: v.maskType, MaskTransmission: v.maskTransmission, MaskStripe: v.maskStripe, MaskCell: v.maskCell}
	}
	return out
}
func renderPlanChange(cur, next []variantPlan, curMeta, nextMeta media.Metadata) string {
	a, b := planningMetadata(curMeta), planningMetadata(nextMeta)
	// These dimensions appear in diagnostics, which have always named the
	// coded file size, even when its display geometry is rotated.
	a.Width, a.Height = curMeta.Width, curMeta.Height
	b.Width, b.Height = nextMeta.Width, nextMeta.Height
	return plan.RenderPlanChange(planningVariants(cur), planningVariants(next), a, b)
}
func textureLayoutChanged(a, b []pictureSetup) bool {
	// Keep the existing setup-copy allocation pattern during this extraction.
	conv := func(ss []pictureSetup) []plan.PictureSetup {
		out := make([]plan.PictureSetup, len(ss))
		for i, s := range ss {
			out[i] = s
		}
		return out
	}
	return plan.TextureLayoutChanged(conv(a), conv(b))
}
