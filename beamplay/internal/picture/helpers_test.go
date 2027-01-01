package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/player/plan"
	"context"
	"unsafe"
)

type pictureSetup = plan.PictureSetup
type variantPlan = plan.Variant
type TuneValues = Tune
type pictureSlot struct{ texture, halo *gpu.Texture }

func planVariant(c config.Config, m media.Metadata, w, h int) (plan.Variant, error) {
	dw, dh, sar := m.DisplayGeometry()
	rates := make([]plan.Rate, len(m.RateSet))
	for i, r := range m.RateSet {
		rates[i] = plan.Rate(r)
	}
	return plan.BuildVariant(c, plan.Metadata{Width: dw, Height: dh, SAR: plan.Rate(sar), FrameRate: plan.Rate(m.FrameRate), RateSet: rates, Color: plan.Color{Primaries: m.Color.Primaries}, Cadence: string(m.Cadence), DecodePath: m.DecodePath}, w, h)
}
func textureLayoutChanged(a, b []pictureSetup) bool { return plan.TextureLayoutChanged(a, b) }
func subtitleSize(s pictureSetup) (int, int)        { return plan.SubtitleSize(s) }
func debandParams(c config.Config) gpu.Deband       { return gpu.Deband(plan.DebandParams(c)) }
func drawPicture(ctx context.Context, d *gpu.Device, slot *pictureSlot, lk *LookTextures, spec pictureSetup, i int, native, blur *gpu.Texture, frame unsafe.Pointer, overlay *gpu.Overlay, tune *Tune) error {
	return Draw(ctx, d, slot.texture, slot.halo, lk, spec, i, native, blur, frame, overlay, tune)
}
