package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

func TestFineDiffusionIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	for _, size := range [][2]int{{32, 20}, {35, 19}, {1, 7}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			w, h := size[0], size[1]
			im := referenceImage(w, h, false)
			field := uploadReferenceImage(t, d, im, 32)
			out := texture(t, d, w, h, 32)
			low, work := texture(t, d, (w+1)/2, (h+1)/2, 32), texture(t, d, (w+1)/2, (h+1)/2, 32)
			for _, sigma := range []float64{.5, 1.95, 4} {
				if err := d.ApplyFineDiffusion(out, field, low, work, .05, sigma); err != nil {
					t.Fatal(err)
				}
				compareReferenceImage(t, out, beamref.Diffusion(im, .05, sigma, look.FineDownsample), 8e-6)
			}
		})
	}
	t.Run("four-pixel-width", func(t *testing.T) {
		const w, h = 65, 49
		field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
		fill(t, field, func(x, y int) [3]float32 {
			if x == w/2 && y == h/2 {
				return [3]float32{1, .5, .125}
			}
			return [3]float32{}
		})
		low, work := texture(t, d, (w+1)/2, (h+1)/2, 32), texture(t, d, (w+1)/2, (h+1)/2, 32)
		if err := d.ApplyFineDiffusion(out, field, low, work, .05, 2); err != nil {
			t.Fatal(err)
		}
		narrow, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		lw, lh := (w+7)/8, (h+7)/8
		a, b, c := texture(t, d, lw, lh, 32), texture(t, d, lw, lh, 32), texture(t, d, lw, lh, 32)
		if err := d.ApplyGlass(out, field, nil, a, b, c, Glass{Diffusion: .05, DiffusionSigma: look.BlurSigma(look.DiffusionRadius, 2160)}); err != nil {
			t.Fatal(err)
		}
		original, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		near, far := ((h/2)*w+w/2+4)*4, ((h/2)*w+w/2+16)*4
		if narrow[near] <= original[near] || narrow[far] >= original[far] {
			t.Fatalf("narrow glow near/far %g/%g, original %g/%g", narrow[near], narrow[far], original[near], original[far])
		}
	})
}

func TestSpotSkirtIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	for _, tc := range []struct {
		name   string
		w, h   int
		frame  [4]float32
		inside [4]int
	}{
		{"coloured-edge", 19, 17, [4]float32{1.4, 1.5, 18.3, 16.2}, [4]int{1, 1, 18, 16}},
		{"corner-impulse", 15, 13, [4]float32{}, [4]int{0, 0, 15, 13}},
		{"flat-single-column", 1, 7, [4]float32{}, [4]int{0, 0, 1, 7}},
	} {
		for _, bits := range []int{16, 32} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, bits), func(t *testing.T) {
				im := referenceImage(tc.w, tc.h, false)
				switch tc.name {
				case "corner-impulse":
					clear(im.Pixels)
					im.Pixels[0] = beamref.RGB{1, .5, .125}
				case "flat-single-column":
					for i := range im.Pixels {
						im.Pixels[i] = beamref.RGB{1, .5, .125}
					}
				}
				src := uploadReferenceImage(t, d, im, bits)
				in, err := src.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for i := range im.Pixels {
					for c := range 3 {
						im.Pixels[i][c] = float64(in[4*i+c])
					}
				}
				out, tmp := texture(t, d, tc.w, tc.h, bits), texture(t, d, tc.w, tc.h, bits)
				if err := d.ApplySpotSkirt(out, src, tmp, tc.frame, .1); err != nil {
					t.Fatal(err)
				}
				tol := 2e-6
				if bits == 16 {
					tol = 2e-3
				}
				compareReferenceImage(t, out, beamref.SpotSkirt(im, tc.inside, .1), tol)
				got, err := out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for c := range 3 {
					var inSum, outSum float64
					var peak float32
					for i := c; i < len(in); i += 4 {
						inSum += float64(in[i])
						outSum += float64(got[i])
						peak = max(peak, in[i])
					}
					if math.Abs(inSum-outSum) > tol*max(1, inSum) {
						t.Fatalf("channel %d light sum %g, want %g", c, outSum, inSum)
					}
					for i := c; i < len(in); i += 4 {
						if float64(got[i]-peak) > tol {
							t.Fatalf("channel %d exceeded input maximum %g", c, peak)
						}
					}
				}
			})
		}
	}
}

func TestSpotSkirtOffEqualsAbsent(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	for _, bits := range []int{16, 32} {
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			const w, h = 27, 19
			field := uploadReferenceImage(t, d, referenceImage(w, h, false), bits)
			out, tmp := texture(t, d, w, h, bits), texture(t, d, w, h, bits)
			absent, err := field.Readback()
			if err != nil {
				t.Fatal(err)
			}
			// Exercise the actual shader with a different blurred input at
			// zero weight. Draw skips both dispatches when the skirt is off.
			if err := d.ApplySpotSkirt(out, field, tmp, [4]float32{2.4, 1.6, 23, 17}, 0); err != nil {
				t.Fatal(err)
			}
			got, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range absent {
				if math.Float32bits(got[i]) != math.Float32bits(v) {
					t.Fatalf("component %d with the skirt off = %g, absent = %g", i, got[i], v)
				}
			}
		})
	}
}

func TestNearGlowAndSkirtBudget(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, peak, lift = 97, 73, 400, .2
	const strength, haloMask = .5, .4
	const pitch, sigma = 4.5, .32
	scanT := signal.Transmission(pitch, sigma)
	stripe, cell := look.MaskGeometry(look.MaskRGB, 3, 0, 0)
	maskT := look.MaskTransmission(look.MaskRGB, 3, strength, stripe, cell, nil)
	b, err := budget.Compute(budget.Request{WhiteNits: 1000, PeakNits: peak, Gain: 1, MaskTransmission: maskT, ScanlineTransmission: scanT,
		SteadyNits: lift, SteadyFraction: .025, HaloStrobe: true, HaloMask: haloMask})
	if err != nil || !b.Lowered || b.SlotNits+lift+b.HaloPeakNits > b.CeilingNits+1e-10 {
		t.Fatalf("budget failed to reserve peak: %+v %v", b, err)
	}
	src := texture(t, d, 43, 16, 32)
	fill(t, src, func(x, y int) [3]float32 {
		if (x/7+y/3)%3 == 0 {
			return [3]float32{1, .2, .5}
		}
		return [3]float32{.05, .9, 1}
	})
	field, skirt, work, fine := texture(t, d, w, h, 16), texture(t, d, w, h, 16), texture(t, d, w, h, 16), texture(t, d, w, h, 16)
	if err := d.ScanlineRect(field, src, 4, 0, w-8, pitch, sigma); err != nil {
		t.Fatal(err)
	}
	frame := [4]float32{4, 1, w - 4, h - 1}
	lo, tmp := texture(t, d, (w+1)/2, (h+1)/2, 16), texture(t, d, (w+1)/2, (h+1)/2, 16)
	lw, lh := (w+7)/8, (h+7)/8
	halo := texture(t, d, lw, lh, 16)
	low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	out := texture(t, d, w, h, 32)
	for _, tc := range []struct {
		name        string
		skirt, fine bool
	}{{"diffusion", false, true}, {"skirt", true, false}, {"both", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			result := field
			if tc.skirt {
				if err := d.ApplySpotSkirt(skirt, field, work, frame, .1); err != nil {
					t.Fatal(err)
				}
				result = skirt
			}
			g := Glass{Halation: true, HalationSigma: 1, HalationSpill: true, HalationStrobe: true, ScanTransmission: scanT}
			if err := d.ApplyGlass(result, nil, halo, low0, low1, low2, g); err != nil {
				t.Fatal(err)
			}
			if tc.fine {
				if err := d.ApplyFineDiffusion(fine, result, lo, tmp, .5, 1.95); err != nil {
					t.Fatal(err)
				}
				result = fine
			}
			p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, PhosphorDecay: .25, Mask: true, MaskSize: 3, MaskStrength: strength, MaskCut: strength,
				MaskType: look.MaskRGB, MaskStripe: float32(stripe), MaskCell: float32(cell), SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 270,
				AbsolutePQ: true, Encode: true, Dither: true, CountClamps: true, Picture: frame, BlackLift: lift, HaloShape: .2, HaloMask: haloMask,
				HaloNits: float32(b.ReserveNits), HaloPeakNits: float32(b.HaloPeakNits), Halos: [3]*Texture{halo, halo, halo}}
			maxCode := 0.0
			for tick := range uint64(5) {
				p.Phase, p.TemporalSeed = float32(clock.Phase(tick, clock.New(5, 2))), uint32(tick)
				if err := d.Refresh(out, result, result, result, p); err != nil {
					t.Fatal(err)
				}
				pixels, err := out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; i < len(pixels); i += 4 {
					x, y := (i/4)%w, i/(4*w)
					for _, code := range pixels[i : i+3] {
						if (x < 4 || x >= w-4 || y < 1 || y >= h-1) && code != 0 {
							t.Fatalf("bar at (%d,%d) has light %g", x, y, code)
						}
						assertPhysicalCeiling(t, float64(code), p, tc.name)
						maxCode = max(maxCode, float64(code))
					}
				}
			}
			d.Finish()
			if got := d.PollClamps(); got.ClampedPixels != 0 || budget.PQDecode(maxCode) < 200 {
				t.Fatalf("clamps %+v, brightest pixel %.3f nits", got, budget.PQDecode(maxCode))
			}
		})
	}
}
