package look_test

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"math"
	"runtime"
	"testing"
)

// Fractional stripe coverage preserves white balance and budget transmission.
func TestFractionalMask(t *testing.T) {
	c := config.Default()
	c.MaskSize, c.MaskStrength, c.MaskCut = 1.5, .7, .7
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	// A size-1.5 tile has MG, half MG/half G, G.
	t.Run("pixel_coverage", func(t *testing.T) {
		want := [3]float64{.5, .5, .5}
		if got := look.MaskPattern(look.MaskMG, 1.5, 0, 0, 1, 0); got != want {
			t.Fatalf("pixel crossing the stripe boundary: CPU %v, want %v", got, want)
		}
	})
	t.Run("transmission", func(t *testing.T) {
		// Each channel covers half the repeating tile.
		actual := 1 - .7/2
		got := look.MaskTransmission(look.MaskMG, 1.5, .7, 0, 0, nil)
		if math.Abs(got-actual) > 1e-12 {
			t.Fatalf("budget transmission %.9f, exact tile luminance %.9f", got, actual)
		}
	})
}

func TestFractionalMaskGPU(t *testing.T) {
	testenv.RequireGPU(t)
	c := config.Default()
	c.MaskSize, c.MaskStrength, c.MaskCut = 1.5, .7, .7
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	field, err := d.NewTexture(120, 24, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer field.Close()
	out, err := d.NewTexture(120, 24, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	field.Clear(1, 1, 1, 1)
	err = d.Refresh(out, field, field, field, gpu.RefreshParameters{
		Gain: 1, Mask: true, MaskSize: 1.5, MaskStrength: .7, MaskCut: .7,
	})
	if err != nil {
		t.Fatal(err)
	}
	px, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("mirror", func(t *testing.T) {
		for x := range 120 {
			m := look.MaskPattern(look.MaskMG, 1.5, 0, 0, x, 0)
			for ch := range 3 {
				want := 1 + (m[ch]-1)*.7
				if got := float64(px[x*4+ch]); math.IsNaN(got) || math.Abs(got-want) > 1e-6 {
					t.Fatalf("column %d channel %d: GPU %g, CPU mirror %g", x, ch, got, want)
				}
			}
		}
	})
	t.Run("budget", func(t *testing.T) {
		var mean [3]float64
		for i := 0; i < len(px); i += 4 {
			for ch := range 3 {
				mean[ch] += float64(px[i+ch]) / (120 * 24)
			}
		}
		actual := mean[0]*look.Luma2020[0] + mean[1]*look.Luma2020[1] + mean[2]*look.Luma2020[2]
		want := look.MaskTransmission(look.MaskMG, 1.5, .7, 0, 0, nil)
		if math.Abs(actual-want) > 1e-6 {
			t.Fatalf("white-channel means %v; measured luminance transmission %.9f, budget %.9f", mean, actual, want)
		}
	})
}
