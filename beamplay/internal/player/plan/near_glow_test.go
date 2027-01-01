package plan

import (
	"beamplay/internal/config"
	"beamplay/internal/look"
	"math"
	"strings"
	"testing"
)

func TestNearGlowPlanning(t *testing.T) {
	const old = "diffusion = 0.05\n"
	setup := func(values string) PictureSetup {
		t.Helper()
		c, err := config.Read(strings.NewReader(values))
		if err != nil {
			t.Fatal(err)
		}
		meta := Metadata{Width: 720, Height: 480, SAR: Rate{8, 9}, FrameRate: Rate{24, 1}}
		c.TubeLines, c.ScanlineFit, c.NominalHz, c.ReferenceNits, c.PeakNits = 480, "fill", 240, 270, 400
		v, err := BuildVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		return v.Setup
	}
	plain := setup("")
	original := setup(old)
	explicit := setup(old + "diffusion_radius = 0\nspot_skirt = 0\n")
	dormant := setup("diffusion_radius = 0.0018\n")
	fine := setup(old + "diffusion_radius = 0.0018\n")
	wider := setup(old + "diffusion_radius = 0.004\n")
	skirt := setup(old + "spot_skirt = 0.02\n")
	if original != explicit || dormant != plain || original.Glass.DiffusionSigma != look.BlurSigma(.008, 2160) {
		t.Fatal("an off control changed the original picture plan")
	}
	if math.Abs(fine.FineDiffusionSigma*look.FineDownsample-3.888) > 1e-12 || fine.UsesGlassTextures() || skirt.SpotSkirt != .02 {
		t.Fatalf("fine sigma = %g, eighth-grid buffers = %t, skirt weight = %g", fine.FineDiffusionSigma, fine.UsesGlassTextures(), skirt.SpotSkirt)
	}
	for _, tc := range []struct {
		from, to PictureSetup
		changed  bool
	}{{original, fine, true}, {plain, skirt, true}, {skirt, original, true}, {fine, wider, false}, {plain, dormant, false}} {
		if got := TextureLayoutChanged([]PictureSetup{tc.from}, []PictureSetup{tc.to}); got != tc.changed {
			t.Fatalf("texture change = %t, want %t for %+v to %+v", got, tc.changed, tc.from, tc.to)
		}
	}
}

func TestNearGlowConfigBounds(t *testing.T) {
	for _, input := range []string{
		"diffusion_radius = 0\nspot_skirt = 0\n",
		"diffusion_radius = 0.001\nspot_skirt = 0.1\n",
		"diffusion_radius = 0.008\nspot_skirt = 0.02\n",
	} {
		if _, err := config.Read(strings.NewReader(input)); err != nil {
			t.Fatalf("%q: %v", input, err)
		}
	}
	for _, input := range []string{
		"diffusion_radius = -0.001", "diffusion_radius = 0.0009", "diffusion_radius = 0.0081", "diffusion_radius = NaN",
		"spot_skirt = -0.01", "spot_skirt = 0.101", "spot_skirt = Inf",
	} {
		if _, err := config.Read(strings.NewReader(input + "\n")); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}
