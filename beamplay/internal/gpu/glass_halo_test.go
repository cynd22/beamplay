package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func TestGlassHaloProfile(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const (
		n         = 144 // low-resolution texels
		size      = n * look.Downsample
		thickness = 6.0 // low-resolution texels
		panelMM   = 600
		scanT     = .8
	)
	k := look.NewGlassHaloKernel(thickness*panelMM/n, panelMM, size)
	field := texture(t, d, size, size, 32)
	colour := [3]float32{.8, .4, .2}
	for _, tc := range []struct {
		name       string
		bits       int
		x          int
		spill      bool
		pixelError float64
	}{
		{"centred", 32, n / 2, false, 1.5e-6},
		{"edge-spill", 16, 3, true, 8e-6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			halo := texture(t, d, n, n, tc.bits)
			low0, low1, low2 := texture(t, d, n, n, tc.bits), texture(t, d, n, n, tc.bits), texture(t, d, n, n, tc.bits)
			const cy = n / 2
			fill(t, field, func(x, y int) [3]float32 {
				if x/look.Downsample == tc.x && y/look.Downsample == cy {
					return colour
				}
				return [3]float32{}
			})
			g := Glass{Halation: true, HalationGlass: &k, HalationStrobe: true, HalationSpill: tc.spill, ScanTransmission: scanT}
			if err := d.ApplyGlass(field, nil, halo, low0, low1, low2, g); err != nil {
				t.Fatal(err)
			}
			got, err := halo.Readback()
			if err != nil {
				t.Fatal(err)
			}
			mass, brightest := 0.0, 0.0
			for y := range n {
				for x := range n {
					i := (y*n + x) * 4
					v := float64(got[i])
					mass += v
					brightest = max(brightest, v)
					want := beamref.GlassHalo(thickness, x, y, tc.x, cy, n, n) / scanT
					if tc.spill && x == tc.x && y == cy {
						want = 0
					}
					for c, level := range [4]float64{.8, .4, .2, .8 * .8} {
						if v := float64(got[i+c]); math.Abs(v-want*level) > tc.pixelError {
							t.Fatalf("(%d, %d) channel %d: GPU %g CPU %g", x, y, c, v, want*level)
						}
					}
				}
			}
			gap := float64(got[(cy*n+tc.x+4)*4])
			if brightest < .0005 || gap > brightest*.01 {
				t.Fatalf("dark gap %g, ring peak %g", gap, brightest)
			}
			if tc.spill {
				if mass < .5 || mass > .8 {
					t.Fatalf("edge should lose part of the halo, retained %g", mass)
				}
			} else if math.Abs(mass-1) > 2e-5 {
				t.Fatalf("centred halo mass %g, want 1", mass)
			}
			t.Logf("halo mass %.5f, gap/ring %.5f", mass, gap/brightest)
		})
	}
}

func TestGlassHaloCeiling(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, peak, lift, haloMask = 384, 192, 400, .2, .4
	field, scratch, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo := texture(t, d, w/8, h/8, 16)
	low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	fill(t, scratch, func(x, y int) [3]float32 {
		if x >= 8 && x < w-8 && ((x/16+y/16)%3 != 1 || (x%16 == 8 && y%16 == 8)) {
			return [3]float32{1, 1, 1}
		}
		return [3]float32{}
	})
	k := look.NewGlassHaloKernel(13, 200, w)
	g := Glass{Diffusion: .05, DiffusionSigma: 1, Halation: true, HalationGlass: &k, HalationStrobe: true, HalationSpill: true, ScanTransmission: 1}
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
		t.Fatal(err)
	}
	hp, err := halo.Readback()
	if err != nil {
		t.Fatal(err)
	}
	lit := 0
	for i := 0; i < len(hp); i += 4 {
		m := max(float64(hp[i]), float64(hp[i+1]), float64(hp[i+2]))
		if m >= 1e-3 {
			lit++
			if alpha := float64(hp[i+3]); !(m*m <= alpha*1.01) {
				t.Fatalf("halo texel %d: source alpha %g too small for spill %g", i/4, alpha, m)
			}
		}
	}
	if lit == 0 {
		t.Fatal("glass halo contributed no spill")
	}
	stripe, cell := look.MaskGeometry(look.MaskRGB, 2, 0, 0)
	maskT := look.MaskTransmission(look.MaskRGB, 2, .7, stripe, cell, nil)
	fph := clock.New(5, 2)
	for _, gain := range []float64{1, .6} {
		b, err := budget.Compute(budget.Request{
			WhiteNits: 2000, PeakNits: peak, Gain: gain, MaskTransmission: maskT, ScanlineTransmission: 1,
			SteadyNits: lift, SteadyFraction: .025, HaloStrobe: true, HaloMask: haloMask,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !b.Lowered || b.HaloPeakNits <= 0 || b.SlotNits+lift+b.HaloPeakNits > .95*peak+1e-9 {
			t.Fatalf("unexpected budget %+v", b)
		}
		maxNits := 0.0
		for phase := range fph.Num {
			p := RefreshParameters{
				Gain: float32(gain), Beam: true, FPH: float32(fph.Float64()), Phase: float32(clock.Phase(phase, fph)), TemporalSeed: uint32(phase),
				Mask: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7, MaskType: look.MaskRGB, MaskStripe: float32(stripe), MaskCell: float32(cell),
				SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true, CountClamps: true,
				BlackLift: lift, PhosphorDecay: .25, HaloNits: float32(b.ReserveNits), HaloShape: .2, HaloPeakNits: float32(b.HaloPeakNits),
				HaloMask: haloMask, Halos: [3]*Texture{halo, halo, halo}, Picture: [4]float32{8, 0, w - 8, h},
			}
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			d.Finish()
			// The completed count accumulates across the phases of this loop.
			if fb := d.PollClamps(); fb.ClampedPixels != 0 || !fb.Valid || fb.Completed == 0 {
				t.Fatalf("gain %g phase %d: clamps %+v", gain, phase, fb)
			}
			px, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for i, c := range px {
				if i%4 == 3 {
					continue
				}
				x := i / 4 % w
				code := math.Round(float64(c)*1023) / 1023
				if x < 8 || x >= w-8 {
					if c != 0 {
						t.Fatalf("gain %g phase %d: nonzero bar code %g", gain, phase, c)
					}
				}
				if nits := budget.PQDecode(code); !(nits <= .95*peak) {
					t.Fatalf("gain %g phase %d: encoded %g nits", gain, phase, nits)
				} else {
					maxNits = max(maxNits, nits)
				}
			}
		}
		if maxNits < .8*b.SlotNits {
			t.Fatalf("gain %g: %g nits never approaches slot %g", gain, maxNits, b.SlotNits)
		}
		t.Logf("gain %g: slot %.3f, halo peak %.3f, maximum encoded %.3f nits", gain, b.SlotNits, b.HaloPeakNits, maxNits)
	}
}
