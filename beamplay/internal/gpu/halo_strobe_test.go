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
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// A strobed halo flashes with the beam but keeps the steady halo's average
// light, never exceeds its peak, and actually varies refresh to refresh.
// The 1.5%/3% average allowances below are loose bounds, not measured error
// or 10-bit quantization: this target holds continuous FP32 PQ codes.
// TestHaloAverageToleranceAccounting checks the same inputs independently:
// max error is about 0.0019% without decay and 0.0375% with it on RADV.
// The latter is the omitted older exponential tail (CPU predicts 0.0371%);
// the remaining difference is FP32 PQ arithmetic. No cause requiring the
// full 1.5% or 3% was found; per-refresh reference checks use 1e-5 code units.
func TestStrobedHaloAverageAndPeak(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 32, 48
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	field.Clear(.6, .6, .6, 1)
	halo := texture(t, d, w/look.Downsample, h/look.Downsample, 32)
	// rgb = halo level, a/max(rgb) = 0.6: the flash lasts 0.6 x fph x gain.
	halo.Clear(.5, .3, .1, .3)
	const peak, reserve, haloPeak = 400.0, 20.0, 40.0
	level := func(u float64) float64 { return u * (u + .5*(1-u)) }
	for _, tc := range []struct {
		name         string
		fph          clock.Rational
		gain, decay  float32
		minFlash     float32
		wantVaries   bool
		energyRelTol float64
	}{
		{"fph3", clock.New(3, 1), 1, 0, 0, true, .015},
		{"fph5/2 gain .7", clock.New(5, 2), .7, 0, 0, true, .015},
		{"decay .25", clock.New(3, 1), 1, .25, 0, true, .03},
		{"min flash 2", clock.New(3, 1), 1, 0, 2, true, .015},
	} {
		p := RefreshParameters{Gain: tc.gain, Beam: true, FPH: float32(tc.fph.Float64()), SlotNits: 0, PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true,
			HaloNits: reserve, HaloShape: .5, HaloPeakNits: haloPeak, PhosphorDecay: tc.decay, MinFlash: tc.minFlash, Halos: [3]*Texture{halo, halo, halo}}
		n := int(tc.fph.Num)
		sum := make([][3]float64, h)
		lo, hi := math.Inf(1), 0.0
		for m := range n {
			p.Phase = float32(clock.Phase(uint64(m), tc.fph))
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			px, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for y := range h {
				for c := range 3 {
					v := budget.PQDecode(float64(px[(y*w+3)*4+c]))
					sum[y][c] += v
					if v > haloPeak*1.012+.05 {
						t.Fatalf("%s: %g nits over the peak %g", tc.name, v, haloPeak)
					}
					if c == 0 {
						lo, hi = math.Min(lo, v), math.Max(hi, v)
					}
				}
			}
		}
		for y := range h {
			for c, u := range []float64{.5, .3, .1} {
				avg := sum[y][c] / float64(n)
				want := reserve * level(u)
				if math.Abs(avg-want) > tc.energyRelTol*want+.05 {
					t.Fatalf("%s row %d ch %d: average %g nits, steady %g", tc.name, y, c, avg, want)
				}
			}
		}
		if tc.wantVaries && hi-lo < 1 {
			t.Fatalf("%s: halo does not flash (%g..%g)", tc.name, lo, hi)
		}
		t.Logf("%s: red %.2f..%.2f nits per refresh, steady %.2f", tc.name, lo, hi, reserve*level(.5))
	}
	// Beam off: steady (the halo of the field shown).
	p := RefreshParameters{Gain: 1, PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true, HaloNits: reserve, HaloShape: .5, HaloPeakNits: haloPeak, Halos: [3]*Texture{halo, halo, halo}}
	if err := d.Refresh(out, field, field, field, p); err != nil {
		t.Fatal(err)
	}
	px, _ := out.Readback()
	if v := budget.PQDecode(float64(px[0])); math.Abs(v-reserve*level(.5)) > .012*reserve+.05 {
		t.Fatalf("beam off %g", v)
	}
	p.HaloPeakNits = peak + 1
	if err := d.Refresh(out, field, field, field, p); err == nil {
		t.Fatal("halo peak over the display peak accepted")
	}
}

// The strobe's source level (alpha) bounds its flash height: per texel,
// level x max(rgb) / alpha <= 1 / scanT (budget.StrobeFactor at gain 1), for
// both kernels; flat fields normalise to 1 and their level to the field.
func TestGlassStrobeLevelBound(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, scanT = 256, 160, .72
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	for _, ring := range []bool{false, true} {
		g := Glass{Halation: true, HalationSigma: 3, HalationRing: ring, HalationStrobe: true, ScanTransmission: scanT}
		field.Clear(scanT, scanT, scanT, 1)
		if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
			t.Fatal(err)
		}
		hp, _ := halo.Readback()
		for i := 0; i < len(hp); i += 4 {
			if math.Abs(float64(hp[i])-1) > 4e-3 || math.Abs(float64(hp[i+3]/hp[i])-scanT) > 4e-3 {
				t.Fatalf("ring=%t flat halo %v, want 1 and level %g", ring, hp[i:i+4], scanT)
			}
		}
		rng := rand.New(rand.NewSource(5))
		fill(t, field, func(x, y int) [3]float32 {
			if y%4 == 3 || rng.Intn(3) == 0 {
				return [3]float32{}
			}
			v := rng.Float32()
			return [3]float32{v, v * v, float32(rng.Intn(2))}
		})
		if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
			t.Fatal(err)
		}
		hp, _ = halo.Readback()
		worst := 0.0
		for i := 0; i < len(hp); i += 4 {
			m := math.Max(float64(hp[i]), math.Max(float64(hp[i+1]), float64(hp[i+2])))
			if m < 1e-3 {
				continue
			}
			for c := range 3 {
				u := math.Min(math.Max(float64(hp[i+c]), 0), 1)
				worst = math.Max(worst, u*m/float64(hp[i+3]))
			}
		}
		if worst > 1/scanT*1.01 {
			t.Fatalf("ring=%t: height ratio %g > 1/scanT %g", ring, worst, 1/scanT)
		}
		t.Logf("ring=%t: worst strobe height / R = %.3f (bound %.3f)", ring, worst, 1/scanT)
	}
}

// The ring kernel is energy-normalised (a point's halo sums to its light),
// non-negative, and its radial profile has a dip inside and a ring at the
// halation radius. BEAMPLAY_HALO_PNG=dir writes the blob and ring halos of
// a small highlight as PNGs.
func TestRingKernelShapeAndEnergy(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h, radius = 768, 768, 12.0 // low-res 96x96, ring at 12 texels
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	lw, lh := w/8, h/8
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	fill(t, field, func(x, y int) [3]float32 {
		if x/8 == lw/2 && y/8 == lh/2 {
			return [3]float32{1, 1, 1}
		}
		return [3]float32{}
	})
	k := look.NewRingKernel(radius)
	if s := k.Outer - k.Inner + k.Haze; math.Abs(s-1) > 1e-12 {
		t.Fatalf("weights sum %g", s)
	}
	profiles := map[bool][]float64{}
	for _, ring := range []bool{false, true} {
		g := Glass{Halation: true, HalationSigma: radius, HalationRing: ring, ScanTransmission: 1}
		if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
			t.Fatal(err)
		}
		hp, _ := halo.Readback()
		var sum float64
		prof := make([]float64, 30)
		for y := range lh {
			for x := range lw {
				v := float64(hp[(y*lw+x)*4])
				if v < 0 {
					t.Fatalf("ring=%t negative %g", ring, v)
				}
				sum += v
				if y == lh/2 && x >= lw/2 && x-lw/2 < len(prof) {
					prof[x-lw/2] = v
				}
			}
		}
		if math.Abs(sum-1) > .01 {
			t.Fatalf("ring=%t: a one-texel highlight's halo sums to %g, want 1", ring, sum)
		}
		profiles[ring] = prof
		if dir := os.Getenv("BEAMPLAY_HALO_PNG"); dir != "" {
			writeHaloPNG(t, filepath.Join(dir, map[bool]string{false: "halo-blob.png", true: "halo-ring.png"}[ring]), hp, lw, lh, 2*prof[int(radius)])
		}
	}
	p := profiles[true]
	dipAt := 1
	for r := 1; r <= int(radius); r++ {
		if p[r] < p[dipAt] {
			dipAt = r
		}
	}
	peakAt := dipAt
	for r := dipAt; r < len(p); r++ {
		if p[r] > p[peakAt] {
			peakAt = r
		}
	}
	dip := p[dipAt]
	if math.Abs(float64(peakAt)-radius) > 2 || !(p[peakAt] > dip*1.02) {
		t.Fatalf("ring profile %v: peak at %d (want %g), dip %g", p, peakAt, radius, dip)
	}
	t.Logf("blob profile %.5f", profiles[false][:24])
	t.Logf("ring profile %.5f (peak at %d, %.2fx the dip)", p[:24], peakAt, p[peakAt]/dip)
}

// writeHaloPNG writes a halo linearly, full white at white (twice the
// value at the halation radius: the centre saturates), so the glow's shape
// around the highlight is visible.
func writeHaloPNG(t *testing.T, path string, hp []float32, w, h int, white float64) {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w*4, h*4))
	for y := range h * 4 {
		for x := range w * 4 {
			v := float64(hp[((y/4)*w+x/4)*4]) / white
			img.SetGray(x, y, color.Gray{uint8(255 * math.Min(math.Max(v, 0), 1))})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
