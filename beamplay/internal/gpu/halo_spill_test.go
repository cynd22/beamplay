package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

type haloKernel struct {
	name       string
	ring, disc bool
	radius     float64 // low-res texels: the Gaussian's sigma, the ring's / disc's radius
}

var haloKernels = []haloKernel{{"gauss", false, false, 4}, {"ring", true, false, 6}, {"disc", false, true, 6}}

func (k haloKernel) glass(spill, strobe bool, scanT float64) Glass {
	return Glass{Halation: true, HalationSigma: k.radius, HalationRing: k.ring, HalationDisc: k.disc, HalationSpill: spill, HalationStrobe: strobe, ScanTransmission: scanT}
}

// brightDisc is a bright disc (radius rad px, level v) on black at (cx, cy).
func brightDisc(cx, cy, rad int, v float32) func(x, y int) [3]float32 {
	return func(x, y int) [3]float32 {
		if dx, dy := x-cx, y-cy; dx*dx+dy*dy <= rad*rad {
			return [3]float32{v, v, v}
		}
		return [3]float32{}
	}
}

// halation_spill: a flat field spills nothing, a large bright disc gets no
// halo over itself, and the dark around it glows; without spill the disc
// is veiled by the full halo (the old "pasted-on" look). Every kernel.
// BEAMPLAY_HALO_PNG=dir writes each halo (low-res, 4x) as a PNG.
func TestHalationSpillOnlyOutsideBrightAreas(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, scanT = 512, 512, .8
	const lw, lh = w / 8, h / 8
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	at := func(hp []float32, x, y int) float64 { return float64(hp[(y*lw+x)*4]) }
	for _, k := range haloKernels {
		// Flat: nothing spills.
		field.Clear(scanT, scanT, scanT, 1)
		if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, k.glass(true, true, scanT)); err != nil {
			t.Fatal(err)
		}
		hp, _ := halo.Readback()
		for i, v := range hp {
			if i%4 != 3 && math.Abs(float64(v)) > 2e-3 {
				t.Fatalf("%s: flat field spills %g at %d", k.name, v, i/4)
			}
		}
		// A disc of radius 20 texels at the centre (white through scanlines).
		fill(t, field, brightDisc(w/2, h/2, 160, scanT))
		for _, spill := range []bool{false, true} {
			if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, k.glass(spill, false, scanT)); err != nil {
				t.Fatal(err)
			}
			hp, _ := halo.Readback()
			centre, edgeIn, outside, far := at(hp, lw/2, lh/2), at(hp, lw/2+17, lh/2), at(hp, lw/2+23, lh/2), at(hp, 1, 1)
			if far > 2e-3 {
				t.Fatalf("%s spill=%t: far corner %g", k.name, spill, far)
			}
			if spill {
				if centre > 2e-3 || edgeIn > 2e-3 || !(outside > .03) {
					t.Fatalf("%s spill: centre %g, inside the edge %g (want 0), outside %g (want a glow)", k.name, centre, edgeIn, outside)
				}
			} else if math.Abs(centre-1) > 5e-3 || !(outside > .03) {
				t.Fatalf("%s: centre %g (want the full veil 1), outside %g", k.name, centre, outside)
			}
			t.Logf("%s spill=%t: centre %.3f, 3 texels inside the edge %.3f, 3 outside %.3f", k.name, spill, centre, edgeIn, outside)
			if dir := os.Getenv("BEAMPLAY_HALO_PNG"); dir != "" {
				name := "halo-disc-" + k.name
				if spill {
					name += "-spill"
				}
				writeHaloPNG(t, filepath.Join(dir, name+".png"), hp, lw, lh, .5)
			}
		}
	}
}

// The strobe's height bound (level x max rgb / alpha <= 1 / scanT) holds
// with spill for every kernel, on a random field.
func TestHalationSpillStrobeBound(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, scanT = 256, 160, .72
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	fill(t, field, func(x, y int) [3]float32 {
		v := float32(math.Mod(float64(x*7919+y*104729)*.618, 1))
		if (x/24+y/16)%3 == 0 {
			return [3]float32{}
		}
		return [3]float32{v * scanT, v * v * scanT, scanT * float32((x/8)%2)}
	})
	for _, k := range haloKernels {
		if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, k.glass(true, true, scanT)); err != nil {
			t.Fatal(err)
		}
		hp, _ := halo.Readback()
		worst, lit := 0.0, 0
		for i := 0; i < len(hp); i += 4 {
			m := math.Max(float64(hp[i]), math.Max(float64(hp[i+1]), float64(hp[i+2])))
			if m < 1e-3 {
				continue
			}
			lit++
			for c := range 3 {
				u := math.Min(math.Max(float64(hp[i+c]), 0), 1)
				worst = math.Max(worst, u*m/float64(hp[i+3]))
			}
		}
		if worst > 1/scanT*1.01 || lit == 0 {
			t.Fatalf("%s: height ratio %g > 1/scanT %g (%d lit texels)", k.name, worst, 1/scanT, lit)
		}
		t.Logf("%s spill: worst strobe height / R = %.3f (bound %.3f), %d lit texels", k.name, worst, 1/scanT, lit)
	}
}

// The disc kernel on the GPU: a one-texel highlight's halo sums to its
// light, is non-negative and nearly flat inside its radius.
func TestDiscKernelOnGPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, radius = 768, 768, 12.0
	const lw, lh = w / 8, h / 8
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	fill(t, field, func(x, y int) [3]float32 {
		if x/8 == lw/2 && y/8 == lh/2 {
			return [3]float32{1, 1, 1}
		}
		return [3]float32{}
	})
	g := Glass{Halation: true, HalationSigma: radius, HalationDisc: true, ScanTransmission: 1}
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
		t.Fatal(err)
	}
	hp, _ := halo.Readback()
	var sum float64
	prof := make([]float64, 24)
	for y := range lh {
		for x := range lw {
			v := float64(hp[(y*lw+x)*4])
			if v < 0 {
				t.Fatalf("negative %g", v)
			}
			sum += v
			if y == lh/2 && x >= lw/2 && x-lw/2 < len(prof) {
				prof[x-lw/2] = v
			}
		}
	}
	if math.Abs(sum-1) > .01 {
		t.Fatalf("a one-texel highlight's disc sums to %g, want 1", sum)
	}
	for r := 0; r <= 7; r++ {
		if v := prof[r] / prof[0]; v < .75 || v > 1.1 {
			t.Fatalf("disc profile %v not flat at %d", prof, r)
		}
	}
	if prof[16] > .15*prof[0] {
		t.Fatalf("disc profile %v has no edge", prof)
	}
	t.Logf("disc profile / centre: %.2f", func() []float64 {
		out := make([]float64, len(prof))
		for i, v := range prof {
			out[i] = v / prof[0]
		}
		return out
	}())
	if dir := os.Getenv("BEAMPLAY_HALO_PNG"); dir != "" {
		writeHaloPNG(t, filepath.Join(dir, "halo-point-disc.png"), hp, lw, lh, 2*prof[int(radius/2)])
	}
}

// halation_mask: 0 leaves the halo uniform (R x level); 1 carries the
// whole highlight grille, normalised so its mean stays R x level; in
// between it is the mix. The open stripe reaches budget.MaskFactor x.
func TestHalationMaskBlendLimits(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, s, reserve = 64, 16, .7, 20.0
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	field.Clear(0, 0, 0, 1)
	halo := texture(t, d, w/8, h/8, 16)
	halo.Clear(.5, .5, .5, 1)
	level := .5 * (.5 + .5*.5)
	maskT := look.MaskTransmission(look.MaskMG, 2, s, 0, 0, nil)
	for _, hm := range []float64{0, .4, 1} {
		p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 2, MaskStrength: s, MaskCut: .2, PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true,
			HaloNits: reserve, HaloShape: .5, HaloMask: float32(hm), Halos: [3]*Texture{halo, halo, halo}}
		if err := d.Refresh(out, field, field, field, p); err != nil {
			t.Fatal(err)
		}
		px, _ := out.Readback()
		var mean [3]float64
		hi := 0.0
		for y := range h {
			for x := range w {
				m := look.MaskPattern(look.MaskMG, 2, 0, 0, x, y)
				for c := range 3 {
					got := budget.PQDecode(float64(px[(y*w+x)*4+c]))
					g := 1 + (m[c]-1)*s
					want := reserve * level * (1 - hm + hm*g) / (1 - hm*(1-maskT))
					if math.Abs(got-want) > .012*want+.02 {
						t.Fatalf("mask %g px %d,%d ch %d: %g nits, want %g", hm, x, y, c, got, want)
					}
					mean[c] += got / (w * h)
					hi = math.Max(hi, got)
				}
			}
		}
		for c := range 3 {
			if math.Abs(mean[c]-reserve*level) > .012*reserve*level {
				t.Fatalf("mask %g ch %d: mean %g, want %g (energy-preserving)", hm, c, mean[c], reserve*level)
			}
		}
		if f := budget.MaskFactor(maskT, hm); hi > reserve*level*f*1.012 {
			t.Fatalf("mask %g: peak %g over %g x", hm, hi, f)
		}
		t.Logf("halation_mask %.1f: halo %.2f..%.2f nits per channel, mean %.2f", hm, reserve*level*(1-hm*s)/(1-hm*(1-maskT)), hi, mean[0])
	}
	// Mask off: the halo is not masked whatever halation_mask says.
	p := RefreshParameters{Gain: 1, PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true, HaloNits: reserve, HaloShape: .5, HaloMask: 1, Halos: [3]*Texture{halo, halo, halo}}
	if err := d.Refresh(out, field, field, field, p); err != nil {
		t.Fatal(err)
	}
	px, _ := out.Readback()
	if v := budget.PQDecode(float64(px[0])); math.Abs(v-reserve*level) > .012*reserve*level {
		t.Fatalf("mask off: %g", v)
	}
	p.HaloMask = 1.5
	if err := d.Refresh(out, field, field, field, p); err == nil {
		t.Fatal("halo mask 1.5 accepted")
	}
}

// The whole chain at its worst: strobed, spill-only, fully masked ring and
// disc halation around white with dark holes, beam on over a cycle, at
// the budget's slot: no clamp and nothing over 0.95 x peak.
func TestHalationSpillMaskStrobeCeiling(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, scanT, peak = 256, 128, 1.0, 400.0
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	src := texture(t, d, w, h, 32)
	// White with dark holes of every size: the holes collect the most
	// spill, and a lit pixel alone in a hole flashes at the full slot under
	// it (the worst case the reserve covers).
	fill(t, src, func(x, y int) [3]float32 {
		if (x/16)%3 == 1 && (y/16)%3 == 1 {
			if x%16 == 8 && y%16 == 8 {
				return [3]float32{1, 1, 1}
			}
			return [3]float32{}
		}
		if x%64 < 3 && y%32 < 3 {
			return [3]float32{}
		}
		return [3]float32{1, 1, 1}
	})
	stripe, cell := look.MaskGeometry(look.MaskRGB, 2, 0, 0)
	maskT := look.MaskTransmission(look.MaskRGB, 2, .7, stripe, cell, nil)
	fph := clock.New(3, 1)
	for _, k := range haloKernels[1:] {
		for _, gain := range []float64{1, .6} {
			b, err := budget.Compute(budget.Request{WhiteNits: 2000, PeakNits: peak, Gain: gain, MaskTransmission: maskT, ScanlineTransmission: scanT, SteadyNits: .2, SteadyFraction: .04, HaloStrobe: true, HaloMask: 1})
			if err != nil {
				t.Fatal(err)
			}
			g := k.glass(true, true, scanT)
			g.Diffusion, g.DiffusionSigma = .05, 1
			if err := d.ApplyGlass(field, src, halo, low0, low1, low2, g); err != nil {
				t.Fatal(err)
			}
			maxNits := 0.0
			for m := range int(fph.Num) {
				p := RefreshParameters{Gain: float32(gain), Beam: true, FPH: float32(fph.Float64()), Phase: float32(clock.Phase(uint64(m), fph)), Mask: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7,
					MaskType: look.MaskRGB, MaskStripe: float32(stripe), MaskCell: float32(cell), SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true, CountClamps: true,
					BlackLift: .2, PhosphorDecay: .25, HaloNits: float32(b.ReserveNits), HaloShape: .5, HaloPeakNits: float32(b.HaloPeakNits), HaloMask: 1, Halos: [3]*Texture{halo, halo, halo}}
				if err := d.Refresh(out, field, field, field, p); err != nil {
					t.Fatal(err)
				}
				d.Finish()
				if fb := d.PollClamps(); fb.ClampedPixels != 0 {
					t.Fatalf("%s gain %g refresh %d: clamps %+v", k.name, gain, m, fb)
				}
				px, _ := out.Readback()
				for i, c := range px {
					if i%4 != 3 {
						maxNits = math.Max(maxNits, budget.PQDecode(float64(c)))
					}
				}
			}
			if maxNits > .95*peak+1e-9 {
				t.Fatalf("%s gain %g: max %g nits", k.name, gain, maxNits)
			}
			t.Logf("%s gain %g: slot %.1f, halo reserve %.2f peak %.2f, max output %.1f (ceiling %.0f)", k.name, gain, b.SlotNits, b.ReserveNits, b.HaloPeakNits, maxNits, .95*peak)
		}
	}
}

// BEAMPLAY_HALO_PNG=dir: the composite a viewer sees, a large bright disc
// (moon) and a small highlight next to dark sky, through an RGB grille, for
// each kernel with and without spill (halation 0.025, mask 0.4, steady,
// radius 5 % of the height). Display-referred: nits / 100, gamma 2.2.
func TestHalationCompositePNG(t *testing.T) {
	testenv.SkipNumericRace(t)
	dir := os.Getenv("BEAMPLAY_HALO_PNG")
	if dir == "" {
		t.Skip("set BEAMPLAY_HALO_PNG=dir")
	}
	d := device(t)
	const w, h, peak = 960, 540, 1000.0
	field, scratch, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	lw, lh := w/8, (h+7)/8
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	disc, spot := brightDisc(w/2-140, h/2, 110, 1), brightDisc(w/2+220, h/2-60, 6, 1)
	fill(t, field, func(x, y int) [3]float32 {
		if v := disc(x, y); v[0] > 0 {
			return [3]float32{.9, .9, .8}
		}
		return spot(x, y)
	})
	stripe, cell := look.MaskGeometry(look.MaskRGB, 1, 0, 0)
	maskT := look.MaskTransmission(look.MaskRGB, 1, .7, stripe, cell, nil)
	b, err := budget.Compute(budget.Request{WhiteNits: 150, PeakNits: peak, Gain: 1, MaskTransmission: maskT, ScanlineTransmission: 1, SteadyFraction: .025, HaloMask: .4})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range haloKernels {
		k.radius = look.BlurSigma(.05, h)
		if !k.ring && !k.disc {
			k.radius = look.BlurSigma(.025, h)
		}
		for _, spill := range []bool{false, true} {
			if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, k.glass(spill, false, 1)); err != nil {
				t.Fatal(err)
			}
			p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 1, MaskStrength: .7, MaskCut: .7, MaskType: look.MaskRGB, MaskStripe: float32(stripe), MaskCell: float32(cell), SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true,
				HaloNits: float32(b.ReserveNits), HaloShape: .5, HaloMask: .4, Halos: [3]*Texture{halo, halo, halo}}
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			px, _ := out.Readback()
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					var c [3]uint8
					for ch := range 3 {
						v := budget.PQDecode(float64(px[(y*w+x)*4+ch])) / 100
						c[ch] = uint8(255 * math.Pow(math.Min(math.Max(v, 0), 1), 1/2.2))
					}
					img.Set(x, y, color.RGBA{c[0], c[1], c[2], 255})
				}
			}
			name := "composite-" + k.name
			if spill {
				name += "-spill"
			}
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
}
