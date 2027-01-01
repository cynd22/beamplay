// Package picture draws one decoded source frame. Player owns scheduling,
// slot publication, resource-owner goroutines and per-refresh presentation.
package picture

import (
	"beamplay/internal/gpu"
	"beamplay/internal/player/plan"
	"context"
	"unsafe"
)

// Draw runs one source frame's GPU passes into the field and its halo.
// Only the look-signal pass without scanlines leaves pixels outside the
// picture rectangle unwritten, so only its target is cleared first: the
// scanline pass writes every pixel (black outside the picture and the
// overscan clip), libplacebo's render fills its target's border black
// itself, the plain path's deflicker gain fills its bars (LookGain fill),
// and the diffusion compose rewrites the whole slot. Each skipped clear is
// a 66 MB write at 4K (TestDrawPictureClears pins this).
//
// With the deflicker on, the picture is rendered without its subtitles;
// deflick measures it, applies its gain and then draws them: the gain
// corrects the film's exposure, and the subtitles beamplay draws (steady
// in the source) stay steady and never enter the measurement.
func Draw(ctx context.Context, d *gpu.Device, fieldTexture, halo *gpu.Texture, lk *LookTextures, spec plan.PictureSetup, specIndex int, native, blur *gpu.Texture, frame unsafe.Pointer, overlay *gpu.Overlay, tune *Tune) error {
	// Both light mixes alternate between the scratch texture and output
	// slot. Start in scratch if exactly one mix is active.
	field := fieldTexture
	if (spec.Glass.Diffusion > 0) != (spec.SpotSkirt > 0) {
		field = lk.scratch
	}
	var err error
	dfl, subs := lk.deflickerOn(spec, specIndex), overlay
	if dfl {
		subs = nil // drawn by deflick, after the gain
	}
	if spec.Scanlines {
		wn := spec.Window
		err = RenderAV(ctx, d, native, frame, wn.Left, wn.Top, wn.Width, wn.Height, subs, gpu.Deband(spec.Deband))
		// Deflicker and the look signal pass (tube colour, S-video) first,
		// then the horizontal beam, then scanlines into the field.
		lineSource := native
		if err == nil && dfl {
			lineSource = lk.gained[specIndex]
			err = lk.deflick(ctx, d, lineSource, native, wn, 0, 0, false, spec, frame, overlay)
		}
		if err == nil && spec.Signal.On {
			src := lineSource
			lineSource = lk.signal[specIndex]
			err = d.LookSignal(lineSource, src, lk.yiq[specIndex], 0, 0, spec.Signal, spec.SourceWidth)
		}
		sigmaWhite, sigmaDark, hSigma, hSpot := spec.SigmaWhite, spec.SigmaDark, spec.HSigma, spec.HSpot
		if t := tune; t != nil {
			sigmaWhite, sigmaDark, hSigma, hSpot = t.BeamSigma, t.BeamSigma-t.BeamBloom, spec.NativeHSigma(t.BeamHSigma, t.BeamSigma), t.BeamHSigma < 0
		}
		// An explicit beam_h_sigma is video bandwidth (fixed); auto is the
		// beam's own spot, as wide as the vertical one at each brightness.
		hDark := sigmaWhite
		if hSpot {
			hDark = sigmaDark
		}
		offsets := spec.Emitters
		// The horizontal spot is a pre-pass at tube-line height; a narrower
		// tube_samples picture is resampled up to the panel width by it
		// (blur is then rect.Width wide; see Textures.BlurFor).
		if b := blur; err == nil && b != nil && hSigma > 0 && b.Width == BlurWidth(spec, lineSource.Width) && b.Height == lineSource.Height {
			if err = d.BlurHorizontalAtEmitters(b, lineSource, float32(hSigma), float32(sigmaWhite), float32(hDark), gpu.SVM(spec.SVM), offsets.X); err == nil {
				lineSource = b
				offsets.X = [3]float32{} // horizontal pass has already applied these
			}
		}
		if err == nil {
			rc := spec.Rect
			err = d.ScanlineAtEmitters(field, lineSource, float32(rc.Left), float32(rc.Top), float32(rc.Width), float32(rc.Pitch), float32(sigmaWhite), float32(sigmaDark),
				[4]float32{float32(rc.ClipLeft), float32(rc.ClipTop), float32(rc.ClipLeft + rc.ClipWidth), float32(rc.ClipTop + rc.ClipHeight)}, offsets)
		}
	} else if spec.Signal.On {
		pic := lk.signal[specIndex]
		field.Clear(0, 0, 0, 1) // the signal pass writes only the picture rectangle
		wn := spec.Window
		err = RenderAV(ctx, d, pic, frame, wn.Left, wn.Top, wn.Width, wn.Height, subs, gpu.Deband(spec.Deband))
		if err == nil && dfl {
			src := pic
			pic = lk.gained[specIndex]
			err = lk.deflick(ctx, d, pic, src, wn, 0, 0, false, spec, frame, overlay)
		}
		if err == nil {
			err = d.LookSignal(field, pic, lk.yiq[specIndex], spec.Rect.Left, spec.Rect.Top, spec.Signal, spec.SourceWidth)
		}
	} else if dfl {
		// The picture is rendered at its rect's size, then deflickered
		// into the field's rect; the gain pass writes the bars black too
		// (fill), so the field needs no clear.
		pic, wn := lk.gained[specIndex], spec.Window
		err = RenderAV(ctx, d, pic, frame, wn.Left, wn.Top, wn.Width, wn.Height, nil, gpu.Deband(spec.Deband))
		if err == nil {
			err = lk.deflick(ctx, d, field, pic, wn, spec.Rect.Left, spec.Rect.Top, true, spec, frame, overlay)
		}
	} else {
		wn := spec.Window
		err = RenderAV(ctx, d, field, frame, spec.Rect.Left+wn.Left, spec.Rect.Top+wn.Top, wn.Width, wn.Height, overlay, gpu.Deband(spec.Deband))
	}
	if err != nil {
		return err
	}
	if spec.SpotSkirt > 0 {
		target := lk.scratch
		if field == lk.scratch {
			target = fieldTexture
		}
		if err := d.ApplySpotSkirt(target, field, lk.skirt, spec.PictureFrame(), spec.SpotSkirt); err != nil {
			return err
		}
		field = target
	}
	glass := gpu.Glass(spec.Glass)
	if spec.FineDiffusionSigma > 0 {
		// The existing halo source is the field before glass diffusion.
		glass.Diffusion = 0
		if err := d.ApplyGlass(field, nil, halo, lk.low[0], lk.low[1], lk.low[2], glass); err != nil {
			return err
		}
		return d.ApplyFineDiffusion(fieldTexture, field, lk.fine[0], lk.fine[1], spec.Glass.Diffusion, spec.FineDiffusionSigma)
	}
	if lk.low[0] != nil {
		return d.ApplyGlass(fieldTexture, lk.scratch, halo, lk.low[0], lk.low[1], lk.low[2], glass)
	}
	return nil
}

// Tune holds only the live beam settings used while drawing a source frame.
type Tune struct{ BeamSigma, BeamBloom, BeamHSigma float64 }
