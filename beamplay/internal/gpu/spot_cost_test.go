package gpu

import (
	"beamplay/internal/look"
	"beamplay/internal/media"
	"os"
	"runtime"
	"testing"
	"time"
)

// gpuCost is the wall time per call (after a compile run), with the GPU
// drained before and after n calls.
func gpuCost(t *testing.T, d *Device, f func() error) float64 {
	t.Helper()
	if err := f(); err != nil {
		t.Fatal(err)
	}
	d.Finish()
	const n = 30
	t0 := time.Now()
	for range n {
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	d.Finish()
	return float64(time.Since(t0).Microseconds()) / 1000 / n
}

// Pass costs on the 4K panel, 480 lines in a 2880-px 4:3 picture (pitch
// 4.5). Per source frame: render + horizontal spot + scanline pass for the
// old default (panel-wide picture, sharp), the round spot at panel width
// (pre-pass blur) and Rec. 601's 720 samples (in-pass Gaussian). Per
// refresh: the beam pass with a steady and a strobed halo.
func TestSpotAndHaloCost4K(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("set BEAMPLAY_COST_TESTS=1 to measure GPU cost")
	}
	if testing.Short() {
		t.Skip("timing")
	}
	d := device(t)
	dec, err := media.Open("../../../phase0/clips/t6_scanlines_480p.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestDecoder(d, dec)
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFrame(d, frame)
	const W, H, pw, lines, left = 3840, 2160, 2880, 480, 480
	field := texture(t, d, W, H, 16)
	wide, blur, sd := texture(t, d, pw, lines, 16), texture(t, d, pw, lines, 16), texture(t, d, 720, lines, 16)
	render := func(x *Texture) error { return d.RenderAVFrame(x, frame.AVFrame(), 0, 0, x.Width, x.Height) }
	scan := func(src *Texture, h float32) error {
		return d.ScanlineSpot(field, src, left, 0, pw, 4.5, .32, .32, h, [4]float32{})
	}
	old := gpuCost(t, d, func() error {
		if err := render(wide); err != nil {
			return err
		}
		return scan(wide, 0)
	})
	round := gpuCost(t, d, func() error {
		if err := render(wide); err != nil {
			return err
		}
		if err := d.BlurHorizontal(blur, wide, 1.44); err != nil {
			return err
		}
		return scan(blur, 0)
	})
	inPass := gpuCost(t, d, func() error {
		if err := render(sd); err != nil {
			return err
		}
		return scan(sd, .36)
	})
	honest := gpuCost(t, d, func() error {
		if err := render(sd); err != nil {
			return err
		}
		if err := d.BlurHorizontal(blur, sd, .36); err != nil {
			return err
		}
		return scan(blur, 0)
	})
	t.Logf("720 samples reconstructed inside the 4K scanline pass instead: %.3f ms", inPass)
	sharpSD := gpuCost(t, d, func() error {
		if err := render(sd); err != nil {
			return err
		}
		return scan(sd, 0)
	})
	// Beam bloom (sigma 0.42, dark 0.30) at 720 samples: the vertical spot
	// with the fixed (white) horizontal blur previously, and with the
	// brightness-dependent horizontal spot after it.
	bloom := func(h func() error) func() error {
		return func() error {
			if err := render(sd); err != nil {
				return err
			}
			if err := h(); err != nil {
				return err
			}
			return d.ScanlineSpot(field, blur, left, 0, pw, 4.5, .42, .30, 0, [4]float32{})
		}
	}
	bloomFixed := gpuCost(t, d, bloom(func() error { return d.BlurHorizontal(blur, sd, .4725) }))
	bloomRound := gpuCost(t, d, bloom(func() error { return d.BlurHorizontalSpot(blur, sd, .4725, .42, .30) }))
	t.Logf("per source frame, 720 samples + bloom 0.42/0.30: fixed horizontal spot %.3f ms | round horizontal spot %.3f ms", bloomFixed, bloomRound)
	runtime.KeepAlive(frame)
	t.Logf("per source frame: old sharp 2880 %.3f ms | round spot 2880 (pre-pass) %.3f ms | 720 samples + round spot %.3f ms | 720 sharp %.3f ms", old, round, honest, sharpSD)

	// Per refresh: three 4K fields, mask, encode, halo steady vs strobed.
	f0, f1, f2, out := texture(t, d, W, H, 16), texture(t, d, W, H, 16), texture(t, d, W, H, 16), texture(t, d, W, H, 16)
	for _, f := range []*Texture{f0, f1, f2} {
		f.Clear(.4, .4, .4, 1)
	}
	lw, lh := W/look.Downsample, H/look.Downsample
	h0, h1, h2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	for _, h := range []*Texture{h0, h1, h2} {
		h.Clear(.3, .3, .3, .2)
	}
	p := RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Phase: .3, Mask: true, MaskSize: 3, MaskStrength: .7, MaskCut: .7, SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
		PhosphorDecay: .25, HaloNits: 20, HaloShape: .5, Halos: [3]*Texture{h0, h1, h2}}
	refresh := func() error { return d.Refresh(out, f0, f1, f2, p) }
	steady := gpuCost(t, d, refresh)
	p.HaloPeakNits = 28
	strobed := gpuCost(t, d, refresh)
	// halation_mask 0.4 (the default): the grille is already evaluated.
	p.HaloMask = .4
	strobedMasked := gpuCost(t, d, refresh)
	p.HaloPeakNits = 0
	steadyMasked := gpuCost(t, d, refresh)
	p.HaloNits, p.HaloPeakNits, p.HaloMask, p.Halos = 0, 0, 0, [3]*Texture{}
	none := gpuCost(t, d, refresh)
	t.Logf("per refresh (wall incl. submit): no halo %.3f ms | steady halo %.3f ms | strobed halo %.3f ms | steady masked %.3f ms | strobed masked %.3f ms", none, steady, strobed, steadyMasked, strobedMasked)

	// Per source frame glass at 4K: steady blob vs strobed ring (the most work).
	scratch := texture(t, d, W, H, 16)
	scratch.Clear(.4, .4, .4, 1)
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	g := Glass{Halation: true, HalationSigma: look.BlurSigma(.06, H), ScanTransmission: .72}
	blob := gpuCost(t, d, func() error { return d.ApplyGlass(field, scratch, halo, low0, low1, low2, g) })
	glass := func() error { return d.ApplyGlass(field, scratch, halo, low0, low1, low2, g) }
	g.HalationStrobe = true
	sblob := gpuCost(t, d, glass)
	g.HalationRing, g.HalationStrobe = true, false
	ring := gpuCost(t, d, glass)
	g.HalationStrobe = true
	sring := gpuCost(t, d, glass)
	t.Logf("glass per source frame: steady blob %.3f ms | strobed blob %.3f | steady ring %.3f | strobed ring %.3f ms", blob, sblob, ring, sring)
	// spill (one more low-res pass) and the disc, at radius 0.05.
	g.HalationSigma, g.HalationSpill = look.BlurSigma(.05, H), true
	sringSpill := gpuCost(t, d, glass)
	g.HalationRing, g.HalationDisc = false, true
	sdiscSpill := gpuCost(t, d, glass)
	g.HalationDisc = false
	sblobSpill := gpuCost(t, d, glass)
	t.Logf("glass per source frame, strobed + spill: blob %.3f | ring %.3f | disc %.3f ms", sblobSpill, sringSpill, sdiscSpill)
}
