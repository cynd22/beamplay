package picture

import (
	"beamplay/internal/testenv"
	"context"
	"runtime"
	"testing"

	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
)

// The live-tuned path (drawPicture's tune override) is clamped too.
func TestDrawPictureClampsTunedHorizontalSigma(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "t6_scanlines_480p.mkv")
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatalf("headless fixture: %v", err)
	}
	defer dec.Close()
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	const w, h = 1920, 1080
	plan, err := planVariant(c, dec.Metadata(), w, h)
	if err != nil {
		t.Fatal(err)
	}
	spec := plan.Setup
	spec.HScale = 9 // as a 320-wide source on 4K
	var all []*gpu.Texture
	alloc := func(tw, th int) *gpu.Texture {
		x, err := d.NewTexture(tw, th, 16)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, x)
		return x
	}
	defer func() {
		d.Finish()
		for _, x := range all {
			x.Close()
		}
	}()
	native := alloc(spec.NativeWidth(), spec.Lines)
	blur := alloc(BlurWidth(spec, native.Width), native.Height)
	lk, err := NewLookTextures(d, []pictureSetup{spec}, []*gpu.Texture{native}, w, h)
	defer lk.Close()
	if err != nil {
		t.Fatal(err)
	}
	slot := &pictureSlot{texture: alloc(w, h)}
	tune := &TuneValues{BeamSigma: c.BeamSigma, BeamBloom: c.BeamBloom, BeamHSigma: 2}
	if err := drawPicture(context.Background(), d, slot, lk, spec, 0, native, blur, f.AVFrame(), nil, tune); err != nil {
		t.Fatalf("tuned H SOFTNESS 2.0 at ratio 9: %v", err)
	}
	// tuned bloom with the auto spot takes the brightness-dependent
	// horizontal pre-pass.
	tune = &TuneValues{BeamSigma: .42, BeamBloom: .12, BeamHSigma: config.BeamHSigmaAuto}
	if err := drawPicture(context.Background(), d, slot, lk, spec, 0, native, blur, f.AVFrame(), nil, tune); err != nil {
		t.Fatalf("tuned bloom with the auto spot: %v", err)
	}
}
