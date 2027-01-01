package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"beamplay/shaders"
	"fmt"
	"math"
	"testing"
)

var referenceEmitters = signal.EmitterOffsets{
	X: [3]float32{.25, 0, -.25},
	Y: [3]float32{.18, -.18, .18},
}

func TestOffscreenEmitterOffsetsMatchCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const samples, lines, width, height = 12, 10, 29, 45
	src, horiz := texture(t, d, samples, lines, 32), texture(t, d, width, lines, 32)
	out := texture(t, d, width+6, height, 32)
	// White edges in both directions and a saturated row bordered by black.
	fill(t, src, func(x, y int) [3]float32 {
		if y == 5 {
			return [3]float32{1, 0, 0}
		}
		if y < 4 && x >= 3 && x < 8 {
			return [3]float32{.8, .8, .8}
		}
		return [3]float32{}
	})
	input := emitterReadback(t, src)
	x, y := [3]float32{.5, .125, -.5}, [3]float32{-.5, .18, .5}
	clip := [4]float32{4, 2, width + 2, height - 2}
	for _, tc := range []struct {
		name           string
		h, white, dark float32
		pitch          float32
	}{
		{"fixed", .54, .32, .32, 3},
		{"bloom", .62, .42, .28, 3.75},
		{"narrow", 1e-5, .32, .32, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := d.BlurHorizontalAtEmitters(horiz, src, tc.h, tc.white, tc.dark, SVM{}, x); err != nil {
				t.Fatal(err)
			}
			px := emitterReadback(t, horiz)
			for row := range lines {
				for col := range width {
					for c, shift := range x {
						centre := (float64(col)+.5+float64(shift))*samples/width - .5
						want := offsetGaussian(input[row*samples*4:(row+1)*samples*4], c, centre, tc.h, tc.white, tc.dark)
						checkEmitterLight(t, col, row, c, px[(row*width+col)*4+c], want, 2e-5)
					}
				}
			}
			// X was applied above. Y shifts the scanline integral using these
			// independently checked horizontal samples.
			if err := d.ScanlineAtEmitters(out, horiz, 3, 2, width, tc.pitch, tc.white, tc.dark, clip, signal.EmitterOffsets{Y: y}); err != nil {
				t.Fatal(err)
			}
			field := emitterReadback(t, out)
			if tc.name == "bloom" {
				// Red at this row boundary must gather lines 3 through 5.
				t.Logf("bloom boundary (4,17) red %.9g, pre-pass red in lines 3/4/5 %.9g / %.9g / %.9g",
					field[(17*out.Width+4)*4], px[(3*width+1)*4], px[(4*width+1)*4], px[(5*width+1)*4])
			}
			line := make([]float64, lines)
			for col := range out.Width {
				for c, shift := range y {
					if col >= 3 && col < 3+width {
						for k := range line {
							line[k] = float64(px[(k*width+col-3)*4+c])
						}
					}
					for row := range height {
						want := 0.0
						if col >= 4 && col < width+2 && row >= 2 && row < height-2 && float32(row-2)/tc.pitch < lines {
							want = signal.EmitterLineLight(line, float64(row-2), float64(shift), float64(tc.pitch), float64(tc.white), float64(tc.dark))
						}
						checkEmitterLight(t, col, row, c, field[(row*out.Width+col)*4+c], want, 2e-5)
					}
				}
			}
		})
	}
	t.Run("sharp", func(t *testing.T) {
		// With the horizontal pass disabled, X shifts the held source
		// samples at the scanline pass instead.
		clip := [4]float32{0, 0, 24, 40}
		if err := d.ScanlineAtEmitters(out, src, 0, 0, 24, 4, .32, .32, clip, signal.EmitterOffsets{X: x}); err != nil {
			t.Fatal(err)
		}
		result := emitterReadback(t, out)
		// Red lands exactly on the edge of source texels 2 and 3 here.
		t.Logf("sharp boundary (5,0) red %.9g, source red at columns 2/3 %.9g / %.9g",
			result[5*4], input[2*4], input[3*4])
		for col := range 24 {
			for c, shift := range x {
				sourceCol := min(int((float64(col)+.5+float64(shift))/2), samples-1)
				line := make([]float64, lines)
				for row := range line {
					line[row] = float64(input[(row*samples+sourceCol)*4+c])
				}
				for row := range 40 {
					want := signal.EmitterLineLight(line, float64(row), 0, 4, .32, .32)
					checkEmitterLight(t, col, row, c, result[(row*out.Width+col)*4+c], want, 2e-5)
				}
			}
		}
	})
}

// Evaluate the normalized point-Gaussian at an arbitrary source coordinate.
// Summing distances from the centre of the source grid avoids relying on the
// shader's offset or fractional-coordinate loop as the reference.
func offsetGaussian(row []float32, channel int, centre float64, horizontal, white, dark float32) float64 {
	width := len(row) / 4
	radius := int(math.Ceil(2.5 * float64(horizontal)))
	first := int(math.Floor(centre)) - radius
	last := first + 2*radius + 1
	distance2 := func(sample int) float64 {
		d := float64(sample) - centre
		return d * d
	}
	nearest2 := distance2(int(math.Round(centre)))
	light := 0.0
	for sample := first; sample <= last; sample++ {
		colour := float64(row[min(max(sample, 0), width-1)*4+channel])
		sigma := signal.HSpotSigma(colour, float64(horizontal), float64(white), float64(dark))
		gaussian := func(s int) float64 {
			return math.Exp((nearest2 - distance2(s)) / (2 * sigma * sigma))
		}
		sum := 0.0
		for k := first; k <= last; k++ {
			sum += gaussian(k)
		}
		light += colour * gaussian(sample) / sum
	}
	return light
}

func emitterReadback(t *testing.T, tx *Texture) []float32 {
	t.Helper()
	px, err := tx.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return px
}

func checkEmitterLight(t *testing.T, x, y, colour int, got float32, want, tolerance float64) {
	t.Helper()
	if !(math.Abs(float64(got)-want) <= tolerance) {
		t.Fatalf("(%d,%d) channel %d: light %.9g, want %.9g within %g", x, y, colour, got, want, tolerance)
	}
}

func TestOffscreenEmitterOffEqualsBuildWithoutFeature(t *testing.T) {
	testenv.SkipNumericRace(t)
	with := device(t)
	without, err := newWithHeader(Options{}, "#define BP_NO_PANEL_EMITTERS\n"+shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(without) })
	for _, bits := range []int{16, 32} {
		for _, lines := range []int{480, 576} {
			t.Run(fmt.Sprintf("float%d/%d", bits, lines), func(t *testing.T) {
				const w = 48
				pitch := float32(2.5)
				dark := float32(.42)
				if lines == 576 {
					pitch, dark = 2, .3
				}
				height := int(float32(lines)*pitch) + 4
				render := func(d *Device, builtIn bool) (spot, field, encoded []float32) {
					t.Helper()
					src := texture(t, d, 20, lines, 32)
					h := texture(t, d, 40, lines, bits)
					f, out := texture(t, d, w, height, bits), texture(t, d, w, height, bits)
					fill(t, src, func(x, y int) [3]float32 {
						return [3]float32{float32(x%7) / 6, float32((x+y)%19) / 18, float32(y%3) / 2}
					})
					clip := [4]float32{4, 2, 44, float32(height - 2)}
					if builtIn {
						if err := d.BlurHorizontalAtEmitters(h, src, .8, .42, dark, SVM{}, [3]float32{}); err != nil {
							t.Fatal(err)
						}
						if err := d.ScanlineAtEmitters(f, h, 4, 2, 40, pitch, .42, dark, clip, signal.EmitterOffsets{}); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := d.BlurHorizontalSpot(h, src, .8, .42, dark); err != nil {
							t.Fatal(err)
						}
						if err := d.ScanlineSpot(f, h, 4, 2, 40, pitch, .42, dark, 0, clip); err != nil {
							t.Fatal(err)
						}
					}
					p := RefreshParameters{Gain: 1, FPH: 2.5, Phase: .6, Beam: true, PhosphorDecay: .25,
						Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5, Picture: clip, BlackLift: .2,
						SlotNits: 250, PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true, TemporalSeed: 85}
					if err := d.Refresh(out, f, f, f, p); err != nil {
						t.Fatal(err)
					}
					return emitterReadback(t, h), emitterReadback(t, f), emitterReadback(t, out)
				}
				a, b, c := render(with, true)
				x, y, z := render(without, false)
				for _, stage := range []struct {
					name      string
					got, want []float32
				}{{"horizontal", a, x}, {"scanlines", b, y}, {"encoded", c, z}} {
					if i := firstBitDifference(stage.got, stage.want); i >= 0 {
						t.Fatalf("%s differs at float %d: %g vs %g", stage.name, i, stage.got[i], stage.want[i])
					}
				}
			})
		}
	}
}

func TestOffscreenEmitterBudgetAndBars(t *testing.T) {
	testenv.SkipNumericRace(t)
	const w, h, pitch, peak, lift, haloMask = 96, 64, 3.75, 400.0, .2, .4
	const sigma = .32
	scanT := signal.EmitterTransmission(pitch, sigma, referenceEmitters.Y, look.Luma2020)
	b, err := budget.Compute(budget.Request{WhiteNits: 1000, PeakNits: peak, Gain: 1, MaskTransmission: .75,
		ScanlineTransmission: scanT, SteadyNits: lift, SteadyFraction: .025, HaloStrobe: true, HaloMask: haloMask})
	if err != nil {
		t.Fatal(err)
	}
	if !b.Lowered || b.SlotNits+lift+b.HaloPeakNits > peak*budget.Headroom+1e-9 {
		t.Fatalf("invalid combined light budget %+v", b)
	}
	d := device(t)
	src, horiz := texture(t, d, 32, 16, 32), texture(t, d, 88, 16, 16)
	fill(t, src, func(x, y int) [3]float32 {
		if (x+y)%19 == 0 {
			return [3]float32{0, .5, 1}
		}
		if (x/3+y/2)%9 == 0 {
			return [3]float32{}
		}
		return [3]float32{1, 1, 1}
	})
	clip := [4]float32{4, 2, 92, 62}
	field, scratch, out := texture(t, d, w, h, 16), texture(t, d, w, h, 16), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	if err := d.BlurHorizontalAtEmitters(horiz, src, .6, sigma, sigma, SVM{}, referenceEmitters.X); err != nil {
		t.Fatal(err)
	}
	if err := d.ScanlineAtEmitters(scratch, horiz, 4, 2, 88, pitch, sigma, sigma, clip, signal.EmitterOffsets{Y: referenceEmitters.Y}); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, Glass{
		Diffusion: .05, DiffusionSigma: 1, Halation: true, HalationSigma: 3,
		HalationRing: true, HalationStrobe: true, HalationSpill: true, ScanTransmission: scanT,
	}); err != nil {
		t.Fatal(err)
	}
	maxCode := math.Floor(budget.PQEncode(peak*budget.Headroom)*1023) / 1023
	lit := false
	for _, beam := range []bool{false, true} {
		for m := range 5 {
			p := RefreshParameters{Gain: 1, Beam: beam, FPH: 2.5, Phase: float32(m) / 5, PhosphorDecay: .25,
				Encode: true, AbsolutePQ: true, Dither: true, TemporalSeed: uint32(m + 7), CountClamps: true,
				SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 203, Picture: clip, BlackLift: lift,
				Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5, HaloMask: haloMask, HaloNits: float32(b.ReserveNits),
				HaloPeakNits: float32(b.HaloPeakNits), HaloShape: .2, Halos: [3]*Texture{halo, halo, halo}}
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			px := emitterReadback(t, out)
			for i := range w * h {
				x, y := float32(i%w), float32(i/w)
				inside := x >= clip[0] && x < clip[2] && y >= clip[1] && y < clip[3]
				for c := range 3 {
					code := float64(px[i*4+c])
					if !(code >= 0 && code <= maxCode+1e-7) || (!inside && code != 0) {
						t.Fatalf("beam %t refresh %d pixel (%g,%g) channel %d: encoded %g", beam, m, x, y, c, code)
					}
					lit = lit || code > .2
				}
			}
		}
	}
	d.Finish()
	if fb := d.PollClamps(); !lit || fb.Completed != 10 || fb.ClampedPixels != 0 {
		t.Fatalf("expected light and zero budget violations across ten refreshes: lit %t, %+v", lit, fb)
	}
}
