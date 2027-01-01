package gpu

import (
	"beamplay/internal/look"
	"os"
	"testing"
)

// Cost of the damper wires (per refresh) and SVM (per source frame) on the
// 4K panel: the WEGA 480 setup (4:3 tube 2880 px wide, 480 lines, 720
// samples, round spot with bloom), alternated off/on so drift cancels.
// Wall time per call with the GPU drained (gpuCost).
func TestDamperSVMCost4K(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("set BEAMPLAY_COST_TESTS=1 to measure GPU cost")
	}
	if testing.Short() {
		t.Skip("timing")
	}
	d := device(t)
	const W, H, pw, lines = 3840, 2160, 2880, 480
	sd, blur := texture(t, d, 720, lines, 32), texture(t, d, pw, lines, 16)
	pix := make([]float32, 720*lines*4)
	for i := range 720 * lines {
		v := float32(0.1)
		if (i%720)/40%2 == 1 {
			v = .8
		}
		pix[4*i], pix[4*i+1], pix[4*i+2], pix[4*i+3] = v, v, v, 1
	}
	if err := sd.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	pre := func(s SVM) func() error {
		return func() error { return d.BlurHorizontalSVM(blur, sd, .4725, .42, .30, s) }
	}
	f0, f1, f2, out := texture(t, d, W, H, 16), texture(t, d, W, H, 16), texture(t, d, W, H, 16), texture(t, d, W, H, 16)
	for _, f := range []*Texture{f0, f1, f2} {
		f.Clear(.4, .4, .4, 1)
	}
	lw, lh := W/look.Downsample, H/look.Downsample
	h0, h1, h2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	for _, h := range []*Texture{h0, h1, h2} {
		h.Clear(.3, .3, .3, .2)
	}
	p := RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Phase: .3, Mask: true, MaskSize: 2, MaskStrength: .5, MaskCut: .5, MaskType: look.MaskRGB, MaskStripe: 2, MaskCell: 4,
		SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
		PhosphorDecay: .25, BlackLift: .2, HaloNits: 10, HaloShape: .2, HaloPeakNits: 14, HaloMask: .4, Halos: [3]*Texture{h0, h1, h2}, Picture: [4]float32{480, 0, 3360, 2160}}
	refresh := func() error { return d.Refresh(out, f0, f1, f2, p) }
	var preOff, preOn, refOff, refOn float64
	const rounds = 4
	for range rounds {
		preOff += gpuCost(t, d, pre(SVM{})) / rounds
		preOn += gpuCost(t, d, pre(SVM{Strength: .3, Width: 2})) / rounds
		p.DamperRows, p.DamperStrength = [2]float32{}, 0
		refOff += gpuCost(t, d, refresh) / rounds
		p.DamperRows, p.DamperStrength = [2]float32{720, 1440}, look.DamperStrength
		refOn += gpuCost(t, d, refresh) / rounds
	}
	t.Logf("per source frame, horizontal spot pre-pass 720 -> 2880 x 480: svm off %.3f ms | svm 0.3 width 2 %.3f ms", preOff, preOn)
	t.Logf("per refresh, 4K beam pass (rgb grille, strobed masked halo): dampers off %.3f ms | 2 wires %.3f ms", refOff, refOn)
}
