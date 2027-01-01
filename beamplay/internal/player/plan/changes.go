package plan

import "fmt"

// RenderPlanChange says what of the render thread's per-variant state
// differs between the playing file and a loaded one ("" nothing): the
// source rate and VFR (clock speed), the cadence (fph, CRT Hz, flashes,
// beam), the picture rectangle (its clip frame), and the light budget's
// inputs (scanline and mask transmission, tube white, which follows the
// source primaries). Nothing differing, the render thread keeps all it has
// and the swap is invisible to it; otherwise it adopts the loader's plans
// over black before the new file's first picture.
func RenderPlanChange(cur, next []Variant, curMeta, nextMeta Metadata) string {
	if curMeta.FrameRate != nextMeta.FrameRate {
		return fmt.Sprintf("frame rate %s vs %s", curMeta.FrameRate, nextMeta.FrameRate)
	}
	if TrueVFR(curMeta) != TrueVFR(nextMeta) {
		return fmt.Sprintf("variable frame rate %t vs %t", TrueVFR(curMeta), TrueVFR(nextMeta))
	}
	if len(cur) != len(next) {
		return "variants"
	}
	for i := range cur {
		a, b := &cur[i], &next[i]
		switch {
		case a.Plan != b.Plan || a.FPH != b.FPH:
			return fmt.Sprintf("cadence fph %s vs %s", a.FPH, b.FPH)
		case a.Setup.Rect != b.Setup.Rect || a.Setup.PictureFrame() != b.Setup.PictureFrame():
			return fmt.Sprintf("picture %dx%d vs %dx%d", curMeta.Width, curMeta.Height, nextMeta.Width, nextMeta.Height)
		case a.ScanTransmission != b.ScanTransmission || a.White != b.White || a.MaskType != b.MaskType ||
			a.MaskTransmission != b.MaskTransmission || a.MaskStripe != b.MaskStripe || a.MaskCell != b.MaskCell:
			return fmt.Sprintf("light budget (primaries %s vs %s)", curMeta.Color.Primaries, nextMeta.Color.Primaries)
		}
	}
	return ""
}

// TextureLayoutChanged: the picture owner's media-sized textures (tube-line
// images, blur targets, look-signal scratch) differ between the setups.
func TextureLayoutChanged(a, b []PictureSetup) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.Rect != y.Rect || x.Window != y.Window || x.Lines != y.Lines || x.NativeWidth() != y.NativeWidth() || x.Scanlines != y.Scanlines || x.Signal.On != y.Signal.On || (x.Deflicker > 0) != (y.Deflicker > 0) ||
			x.UsesGlassTextures() != y.UsesGlassTextures() ||
			(x.FineDiffusionSigma > 0) != (y.FineDiffusionSigma > 0) || (x.SpotSkirt > 0) != (y.SpotSkirt > 0) {
			return true
		}
	}
	return false
}

// UsesGlassTextures reports whether the eighth-resolution buffers are needed.
func (s PictureSetup) UsesGlassTextures() bool {
	return s.Glass.Halation || s.Glass.Diffusion > 0 && s.FineDiffusionSigma == 0
}
