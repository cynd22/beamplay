package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/picture"
	"context"
	"unsafe"
)

// drawPicture supplies picture's draw with the player-owned slot and live tuning.
// It runs once per source frame; the refresh loop does not call it.
func drawPicture(ctx context.Context, d *gpu.Device, field, halo *gpu.Texture, lk *picture.LookTextures, spec pictureSetup, specIndex int, native, blur *gpu.Texture, frame unsafe.Pointer, overlay *gpu.Overlay, tune *TuneValues) error {
	var knobs picture.Tune
	var tuned *picture.Tune
	if tune != nil {
		knobs = picture.Tune{BeamSigma: tune.BeamSigma, BeamBloom: tune.BeamBloom, BeamHSigma: tune.BeamHSigma}
		tuned = &knobs
	}
	return picture.Draw(ctx, d, field, halo, lk, spec, specIndex, native, blur, frame, overlay, tuned)
}
