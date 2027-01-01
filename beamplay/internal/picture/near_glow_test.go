package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"runtime"
	"testing"
)

func TestDrawNearGlowAndSkirt(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	path := mediatest.DisplayBase(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Close()
	const w, h = 1121, 625
	for _, lines := range []int{0, 480, 576} {
		t.Run(fmt.Sprint(lines), func(t *testing.T) {
			alloc := func(width, height int) *gpu.Texture {
				t.Helper()
				tx, err := d.NewTexture(width, height, 16)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(tx.Close)
				return tx
			}
			field := alloc(w, h)
			lw, lh := (w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample
			halo := alloc(lw, lh)
			base := config.Default()
			base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
			base.TubeLines, base.ScanlineFit, base.Scanlines = lines, "fill", lines != 0
			draw := func(c config.Config) (raw, glow []float32, spec pictureSetup) {
				t.Helper()
				v, err := planVariant(c, dec.Metadata(), w, h)
				if err != nil {
					t.Fatal(err)
				}
				spec = v.Setup
				textures, err := NewTextures(d, []pictureSetup{spec}, w, h)
				defer textures.Close()
				if err != nil {
					t.Fatal(err)
				}
				lk := textures.Looks
				if (lk.fine[0] != nil) != (c.Diffusion > 0 && c.DiffusionRadius > 0) || (lk.skirt != nil) != (c.SpotSkirt > 0) {
					t.Fatal("optional texture allocation differs from enabled effects")
				}
				native := textures.Natives[0]
				if err := Draw(context.Background(), d, field, halo, lk, spec, 0, native, textures.BlurFor(spec, native), frame.AVFrame(), nil, nil); err != nil {
					t.Fatal(err)
				}
				if raw, err = field.Readback(); err != nil {
					t.Fatal(err)
				}
				if glow, err = halo.Readback(); err != nil {
					t.Fatal(err)
				}
				return raw, glow, spec
			}
			equalBits := func(a, b []float32) bool {
				for i := range a {
					if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
						return false
					}
				}
				return true
			}
			dry, _, spec := draw(base)
			dormant := base
			dormant.DiffusionRadius = .0018
			if got, _, _ := draw(dormant); !equalBits(got, dry) {
				t.Fatal("a width with diffusion off changed the picture")
			}

			// Reconstruct the pre-option graph from the raw field and the
			// original glass passes, which compile without the skirt shader.
			scratch, old := alloc(w, h), alloc(w, h)
			oldHalo, low0, low1, low2 := alloc(lw, lh), alloc(lw, lh), alloc(lw, lh), alloc(lw, lh)
			upload, err := d.NewTexture(w, h, 32)
			if err != nil {
				t.Fatal(err)
			}
			defer upload.Close()
			if err := upload.UploadRGBA(dry); err != nil {
				t.Fatal(err)
			}
			if err := d.LookGain(scratch, upload, 0, 0, 1, false); err != nil {
				t.Fatal(err)
			}
			base.Diffusion, base.Halation, base.HalationKernel = .05, .025, "ring"
			oldGlass := gpu.Glass(spec.Glass)
			oldGlass.Diffusion, oldGlass.Halation, oldGlass.HalationRing = .05, true, true
			if err := d.ApplyGlass(old, scratch, oldHalo, low0, low1, low2, oldGlass); err != nil {
				t.Fatal(err)
			}
			oldPixels, err := old.Readback()
			if err != nil {
				t.Fatal(err)
			}
			oldGlow, err := oldHalo.Readback()
			if err != nil {
				t.Fatal(err)
			}
			legacy, legacyGlow, _ := draw(base)
			if !equalBits(legacy, oldPixels) || !equalBits(legacyGlow, oldGlow) {
				t.Fatal("off switches changed the original glass graph")
			}
			fineCfg := base
			fineCfg.DiffusionRadius = .008
			fine, fineGlow, _ := draw(fineCfg)
			skirtOnly := base
			skirtOnly.Diffusion, skirtOnly.SpotSkirt = 0, .1
			skirt, _, _ := draw(skirtOnly)
			bothCfg := fineCfg
			bothCfg.SpotSkirt = .1
			both, _, _ := draw(bothCfg)
			if equalBits(fine, legacy) || !equalBits(fineGlow, legacyGlow) || equalBits(skirt, dry) || equalBits(both, skirt) || equalBits(both, fine) {
				t.Fatal("enabled near glow or skirt did not independently affect the picture as planned")
			}
		})
	}
}
