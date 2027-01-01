package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"math"
	"math/rand"
	"runtime"
	"testing"
	"time"
)

func fill(t *testing.T, x *Texture, f func(px, py int) [3]float32) {
	t.Helper()
	p := make([]float32, x.Width*x.Height*4)
	for y := range x.Height {
		for xx := range x.Width {
			c := f(xx, y)
			copy(p[(y*x.Width+xx)*4:], []float32{c[0], c[1], c[2], 1})
		}
	}
	if err := x.UploadRGBA(p); err != nil {
		t.Fatal(err)
	}
}

// Every mask type matches its CPU mirror per pixel, and the mean light of a
// white field through it is the transmission the budget uses.
func TestMaskTypesMatchMirrorAndBudgetTransmission(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 120, 96
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	field.Clear(1, 1, 1, 1)
	for _, name := range []string{"mg", "rgb", "slot", "dot"} {
		typ, _ := look.MaskTypeIndex(name)
		stripe, cell := look.MaskGeometry(typ, 3, 0, 0)
		p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 3, MaskStrength: .7, MaskCut: .9, MaskType: typ, MaskStripe: float32(stripe), MaskCell: float32(cell)}
		if err := d.Refresh(out, field, field, field, p); err != nil {
			t.Fatal(name, err)
		}
		px, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		var mean [3]float64
		for y := range h {
			for x := range w {
				m := look.MaskPattern(typ, 3, stripe, cell, x, y)
				for c := range 3 {
					want := 1 + (m[c]-1)*.7
					got := float64(px[(y*w+x)*4+c])
					if math.Abs(got-want) > 1e-6 {
						t.Fatalf("%s px %d,%d ch %d GPU %g mirror %g", name, x, y, c, got, want)
					}
					mean[c] += got
				}
			}
		}
		lum := 0.0
		for c := range 3 {
			lum += look.Luma2020[c] * mean[c] / (w * h)
		}
		budgetT := look.MaskTransmission(typ, 3, .7, stripe, cell, nil)
		if math.Abs(lum-budgetT) > 1e-6 {
			t.Fatalf("%s measured transmission %g, budget %g", name, lum, budgetT)
		}
		t.Logf("%s stripe %d cell %d: transmission %.4f", name, stripe, cell, lum)
	}
}

// Halation is steady light after the mask, within its reserve, inside the
// picture frame only; the budget's slot + lift + reserve keeps a full-white
// field at the ceiling with zero clamps. With the beam on each row takes the
// halo of the field the beam has already drawn there this cycle.
func TestHalationReserveCeilingAndRollingField(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 64
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	field.Clear(1, 1, 1, 1)
	halo := texture(t, d, w/look.Downsample, h/look.Downsample, 16)
	halo.Clear(1, 1, 1, 1)
	const peak, lift = 400.0, .5
	b, err := budget.Compute(budget.Request{WhiteNits: 1000, PeakNits: peak, Gain: 1, MaskTransmission: .65, ScanlineTransmission: 1, SteadyNits: lift, SteadyFraction: .1})
	if err != nil {
		t.Fatal(err)
	}
	p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7, SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 203, AbsolutePQ: true, Encode: true, CountClamps: true, BlackLift: lift, HaloNits: float32(b.ReserveNits), HaloShape: .5, Halos: [3]*Texture{halo, halo, halo}, Picture: [4]float32{0, 0, w / 2, h}}
	if err := d.Refresh(out, field, field, field, p); err != nil {
		t.Fatal(err)
	}
	d.Finish()
	if fb := d.PollClamps(); fb.ClampedPixels != 0 || fb.Completed != 1 {
		t.Fatalf("clamps %+v", fb)
	}
	px, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	ceiling := .95 * peak
	maxNits := 0.0
	for y := range h {
		for x := range w {
			for c := range 3 {
				nits := budget.PQDecode(float64(px[(y*w+x)*4+c]))
				maxNits = math.Max(maxNits, nits)
				g := grilleCPU(x, [3]float64{1, 1, 1}, 2, .7, .7)[c]
				// Outside the picture frame: PQ code 0, whatever the field.
				want := 0.0
				if x < w/2 {
					want = b.SlotNits*g + lift + b.ReserveNits
				} else if px[(y*w+x)*4+c] != 0 {
					t.Fatalf("px %d,%d ch %d outside the picture: code %g, want 0", x, y, c, px[(y*w+x)*4+c])
				}
				// 10-bit PQ quantisation (~1%) and the ceiling-code floor.
				if math.Abs(nits-want) > .012*want+.05 {
					t.Fatalf("px %d,%d ch %d: %g nits, want %g", x, y, c, nits, want)
				}
			}
		}
	}
	if maxNits > ceiling+1e-9 {
		t.Fatalf("max %g > ceiling %g", maxNits, ceiling)
	}
	t.Logf("slot %.1f + lift %.1f + halo %.1f nits; max output %.1f, ceiling %.1f, white %.1f", b.SlotNits, lift, b.ReserveNits, maxNits, ceiling, b.WhiteNits)

	// Rolling: halo1 (field on screen this cycle) lit, halo2 dark.
	h1, h2, f2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w, h, 32)
	h1.Clear(1, 1, 1, 1)
	h2.Clear(0, 0, 0, 1)
	f2.Clear(1, 1, 1, 1)
	f0 := texture(t, d, w, h, 32)
	f0.Clear(1, 1, 1, 1)
	h0 := texture(t, d, w/8, h/8, 16)
	h0.Clear(0, 0, 0, 1)
	p.Mask, p.BlackLift, p.Picture, p.CountClamps = false, 0, [4]float32{}, false
	p.Beam, p.FPH, p.Phase, p.SlotNits = true, 2, .25, 0
	p.Halos = [3]*Texture{h0, h1, h2}
	if err := d.Refresh(out, f0, field, f2, p); err != nil {
		t.Fatal(err)
	}
	px, _ = out.Readback()
	for y := range h {
		tube := (float64(y) + .5) / h * 2
		want := 0.0
		if tube < .25*2+1 {
			want = b.ReserveNits
		}
		// Rows next to the switch blend through the bilinear halo; skip one texel.
		if math.Abs(tube-1.5) < 2.0/8*2 {
			continue
		}
		if got := budget.PQDecode(float64(px[(y*w+5)*4+1])); math.Abs(got-want) > .012*want+.05 {
			t.Fatalf("row %d (tube %.2f): halo %g nits, want %g", y, tube, got, want)
		}
	}
	// The reserve can't be spent twice: aliasing must match the fields.
	p.Halos = [3]*Texture{h1, h1, h2}
	if err := d.Refresh(out, f0, field, f2, p); err == nil {
		t.Fatal("halo alias mismatch accepted")
	}
}

// Diffusion is a mix with the field's own blur: flat white stays white, total
// light is preserved, nothing exceeds the field's max. Halation normalises a
// flat field of transmission T to 1.
func TestGlassEnergyAndCeiling(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 256, 160
	field, scratch := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	halo, low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
	g := Glass{Diffusion: .1, DiffusionSigma: 2, Halation: true, HalationSigma: 4, ScanTransmission: .79}
	scratch.Clear(.79, .79, .79, 1)
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
		t.Fatal(err)
	}
	px, _ := field.Readback()
	for i := 0; i < len(px); i += 4 {
		if math.Abs(float64(px[i])-.79) > 1e-3 {
			t.Fatalf("flat field changed: %g", px[i])
		}
	}
	hp, _ := halo.Readback()
	for i := 0; i < len(hp); i += 4 {
		if math.Abs(float64(hp[i])-1) > 2e-3 {
			t.Fatalf("flat halo %g, want 1", hp[i])
		}
	}
	// Scanline-like structure plus random highlights.
	rng := rand.New(rand.NewSource(3))
	src := make([][3]float32, w*h)
	fill(t, scratch, func(x, y int) [3]float32 {
		v := float32(0)
		if y%5 < 3 && x > 40 && x < 220 {
			v = rng.Float32()
		}
		src[y*w+x] = [3]float32{v, v * .5, 1 - v}
		if y%5 >= 3 || x <= 40 || x >= 220 {
			src[y*w+x] = [3]float32{}
		}
		return src[y*w+x]
	})
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); err != nil {
		t.Fatal(err)
	}
	px, _ = field.Readback()
	for c := range 3 {
		var in, out, inMax float64
		for i := range w * h {
			in += float64(src[i][c])
			out += float64(px[i*4+c])
			inMax = math.Max(inMax, float64(src[i][c]))
		}
		for i := range w * h {
			if float64(px[i*4+c]) > inMax+1e-3 {
				t.Fatalf("ch %d px %d exceeds field max", c, i)
			}
		}
		if math.Abs(out-in)/in > .005 {
			t.Fatalf("ch %d energy %g -> %g", c, in, out)
		}
	}
	// Off: field untouched, halo black.
	if err := d.ApplyGlass(field, scratch, halo, low0, low1, low2, Glass{}); err != nil {
		t.Fatal(err)
	}
	hp, _ = halo.Readback()
	for i := 0; i < len(hp); i += 4 {
		if hp[i] != 0 {
			t.Fatal("halo not cleared when off")
		}
	}
}

// The signal pass: without S-video and with the source as the tube it is the
// identity; S-video keeps luma and flat colour but smears chroma; a D65
// Trinitron tube keeps white at white.
func TestSignalPass(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 96, 4
	in, out, yiq := texture(t, d, w, h, 32), texture(t, d, w, h, 32), texture(t, d, w, h, 16)
	s, _ := look.NewSignal("source", 6500, 2.4, false, "smpte-c")
	// Decoded video lies inside its source gamut: make the colours there.
	lin := func(r, g, b float64) [3]float32 {
		v := s.Decode.Apply([3]float64{r, g, b})
		return [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}
	}
	fill(t, in, func(x, y int) [3]float32 {
		if x < w/2 {
			return lin(.6, .1, .05)
		}
		return lin(.05, .4, .2)
	})
	inPx, _ := in.Readback()
	if err := d.LookSignal(out, in, yiq, 0, 0, s, w); err != nil {
		t.Fatal(err)
	}
	px, _ := out.Readback()
	for i := range px {
		if math.Abs(float64(px[i]-inPx[i])) > 1e-4 {
			t.Fatalf("identity broken at %d: %g vs %g", i, px[i], inPx[i])
		}
	}
	s.SVideo = true
	if err := d.LookSignal(out, in, yiq, 0, 0, s, w/3); err != nil {
		t.Fatal(err)
	}
	px, _ = out.Readback()
	luma := func(p []float32, x int) float64 {
		lin := [3]float64{float64(p[x*4]), float64(p[x*4+1]), float64(p[x*4+2])}
		v := s.Encode.Apply(lin)
		return .299*math.Pow(v[0], 1/2.4) + .587*math.Pow(v[1], 1/2.4) + .114*math.Pow(v[2], 1/2.4)
	}
	for _, x := range []int{2, w/2 - 3, w / 2, w - 3} {
		if math.Abs(luma(px, x)-luma(inPx, x)) > .02 {
			t.Fatalf("luma changed at %d: %g vs %g", x, luma(px, x), luma(inPx, x))
		}
	}
	if math.Abs(float64(px[0]-inPx[0])) > 1e-3 {
		t.Fatal("flat colour changed far from the edge")
	}
	if math.Abs(float64(px[(w/2-2)*4]-inPx[(w/2-2)*4])) < .02 {
		t.Fatal("chroma not smeared at the edge")
	}
	white, _ := look.NewSignal("trinitron", 6500, 2.5, true, "smpte-c")
	in.Clear(1, 1, 1, 1)
	if err := d.LookSignal(out, in, yiq, 0, 0, white, w); err != nil {
		t.Fatal(err)
	}
	px, _ = out.Readback()
	for i := 0; i < len(px); i += 4 {
		for c := range 3 {
			if math.Abs(float64(px[i+c])-white.White[c]) > 2e-3 {
				t.Fatalf("white -> %v", px[i:i+3])
			}
		}
	}
}

// The whole "all on" chain on a real decoded frame (t6, 480 lines) and a
// full-white field: signal -> scanlines -> glass -> beam/mask/halo/PQ, with
// the budget's slot and reserve. Nothing clamps, nothing exceeds the ceiling.
func TestLookChainCeiling(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	decoder, e := media.Open("../../../phase0/clips/t6_scanlines_480p.mkv")
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, decoder)
	frame, e := decoder.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, frame)
	const w, h = 1280, 720
	rect, e := signal.Fit(720, 480, 8.0/9, w, h, true)
	if e != nil {
		t.Fatal(e)
	}
	native, sig, yiq := texture(t, d, rect.Width, 480, 16), texture(t, d, rect.Width, 480, 16), texture(t, d, rect.Width, 480, 16)
	scratch, out := texture(t, d, w, h, 16), texture(t, d, w, h, 16)
	lw, lh := (w+7)/8, (h+7)/8
	low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	s, _ := look.NewSignal("trinitron", 6500, 2.5, true, "smpte-c")
	scanT := signal.Transmission(float64(rect.Pitch), signal.DefaultSigma)
	g := Glass{Diffusion: .07, DiffusionSigma: look.BlurSigma(look.DiffusionRadius, h), Halation: true, HalationSigma: look.BlurSigma(.06, h), ScanTransmission: scanT}
	stripe, cell := look.MaskGeometry(look.MaskRGB, 3, 0, 0)
	maskT := look.MaskTransmission(look.MaskRGB, 3, .7, stripe, cell, &s.White)
	b, err := budget.Compute(budget.Request{WhiteNits: 1000, PeakNits: 400, Gain: 1, MaskTransmission: maskT, ScanlineTransmission: scanT, WhiteLuminance: s.WhiteY, SteadyNits: .5, SteadyFraction: .12})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("all-on white %.1f nits (slot %.1f, halo reserve %.1f)", b.WhiteNits, b.SlotNits, b.ReserveNits)
	var fields [2]*Texture
	for i, white := range []bool{false, true} {
		field, halo := texture(t, d, w, h, 16), texture(t, d, lw, lh, 16)
		src := native
		if white {
			native.Clear(1, 1, 1, 1)
		} else if e = d.RenderAVFrame(native, frame.AVFrame(), 0, 0, native.Width, native.Height); e != nil {
			t.Fatal(e)
		}
		if e = d.LookSignal(sig, src, yiq, 0, 0, s, 720); e != nil {
			t.Fatal(e)
		}
		if e = d.ScanlineRect(scratch, sig, float32(rect.Left), float32(rect.Top), float32(rect.Width), float32(rect.Pitch), signal.DefaultSigma); e != nil {
			t.Fatal(e)
		}
		if e = d.ApplyGlass(field, scratch, halo, low0, low1, low2, g); e != nil {
			t.Fatal(e)
		}
		fields[i] = field
		p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 3, MaskStrength: .7, MaskCut: .7, MaskType: look.MaskRGB, MaskStripe: float32(stripe), MaskCell: float32(cell), SlotNits: float32(b.SlotNits), PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true, CountClamps: true, BlackLift: .5, HaloNits: float32(b.ReserveNits), HaloShape: .5, Halos: [3]*Texture{halo, halo, halo}}
		if e = d.Refresh(out, field, field, field, p); e != nil {
			t.Fatal(e)
		}
		d.Finish()
		if fb := d.PollClamps(); fb.ClampedPixels != 0 {
			t.Fatalf("white=%t clamps %+v", white, fb)
		}
		px, _ := out.Readback()
		maxNits := 0.0
		for i, c := range px {
			if i%4 != 3 {
				maxNits = math.Max(maxNits, budget.PQDecode(float64(c)))
			}
		}
		if maxNits > .95*400+1e-9 {
			t.Fatalf("white=%t max %g nits", white, maxNits)
		}
		t.Logf("white=%t max output %.1f nits (ceiling 380)", white, maxNits)
	}
	runtime.KeepAlive(frame)
}

// GPU cost of the per-source-frame look passes at 4K (logged, loose bound).
func TestLookPassCost4K(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	d := device(t)
	const w, h = 3840, 2160
	field, scratch := texture(t, d, w, h, 16), texture(t, d, w, h, 16)
	lw, lh := w/8, h/8
	halo, low0, low1, low2 := texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16), texture(t, d, lw, lh, 16)
	scratch.Clear(.5, .5, .5, 1)
	native, sig, yiq := texture(t, d, 2432, 480, 16), texture(t, d, 2432, 480, 16), texture(t, d, 2432, 480, 16)
	native.Clear(.3, .4, .5, 1)
	s, _ := look.NewSignal("trinitron", 6500, 2.5, true, "smpte-c")
	g := Glass{Diffusion: .07, DiffusionSigma: look.BlurSigma(look.DiffusionRadius, h), Halation: true, HalationSigma: look.BlurSigma(.06, h), ScanTransmission: .79}
	run := func(name string, f func() error) {
		if err := f(); err != nil { // compile
			t.Fatal(err)
		}
		d.Finish()
		const n = 20
		t0 := time.Now()
		for range n {
			if err := f(); err != nil {
				t.Fatal(err)
			}
		}
		d.Finish()
		ms := float64(time.Since(t0).Microseconds()) / 1000 / n
		t.Logf("%s: %.3f ms per source frame (wall, incl. submit)", name, ms)
		if ms > 5 {
			if testenv.CostBoundsEnforced() {
				t.Fatalf("%s too slow: %.2f ms", name, ms)
			}
			t.Logf("  over the 5 ms bound; not enforced without BEAMPLAY_COST_BOUNDS=1, the GPU may be busy")
		}
	}
	run("glass diffusion+halation 4K", func() error { return d.ApplyGlass(field, scratch, halo, low0, low1, low2, g) })
	g.Diffusion = 0
	run("glass halation only 4K", func() error { return d.ApplyGlass(field, scratch, halo, low0, low1, low2, g) })
	run("downsample 4K", func() error { return d.LookDown(low0, scratch) })
	run("halo blur pair", func() error {
		if err := d.LookBlur(low1, low0, true, g.HalationSigma, 1); err != nil {
			return err
		}
		return d.LookBlur(halo, low1, false, g.HalationSigma, 1)
	})
	run("compose 4K", func() error { return d.LookCompose(field, scratch, low2, .07) })
	run("signal S-video+colour 2432x480", func() error { return d.LookSignal(sig, native, yiq, 0, 0, s, 704) })
}
