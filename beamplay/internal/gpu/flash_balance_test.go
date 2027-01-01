package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"beamplay/shaders"
	"fmt"
	"math"
	"math/rand"
	"testing"
)

// balanceFields are three different fields with black, ordinary and
// budget-saturating channels; column 0 is a saturated orange, column 1 a
// grey, in every field (at different levels).
func balanceFields(w, h int, grey bool) [3][]float32 {
	r := rand.New(rand.NewSource(154))
	var fields [3][]float32
	for i := range fields {
		fields[i] = make([]float32, w*h*4)
		for px := 0; px < w*h; px++ {
			var c [3]float32
			for ch := range c {
				switch v := r.Float32(); {
				case v < .1:
					c[ch] = 0
				case v > .9:
					c[ch] = 1 + 3*v
				default:
					c[ch] = r.Float32()
				}
			}
			switch px % w {
			case 0:
				c = [3]float32{1.2 - .2*float32(i), .45, .02 * float32(i)}
			case 1:
				c[1], c[2] = c[0], c[0]
			}
			if grey {
				c[1], c[2] = c[0], c[0]
			}
			copy(fields[i][px*4:], []float32{c[0], c[1], c[2], 1})
		}
	}
	return fields
}

func uploadFields(t *testing.T, d *Device, w, h int, fields [3][]float32) (target *Texture, f [3]*Texture) {
	t.Helper()
	target = texture(t, d, w, h, 32)
	for i := range f {
		f[i] = texture(t, d, w, h, 32)
		if err := f[i].UploadRGBA(fields[i]); err != nil {
			t.Fatal(err)
		}
	}
	return target, f
}

func refreshPixels(t *testing.T, d *Device, target *Texture, f [3]*Texture, p RefreshParameters) []float32 {
	t.Helper()
	if err := d.Refresh(target, f[0], f[1], f[2], p); err != nil {
		t.Fatal(err)
	}
	out, err := target.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func firstBitDifference(a, b []float32) int {
	for i := range a {
		if math.Float32bits(a[i]) != math.Float32bits(b[i]) && !(a[i] == 0 && b[i] == 0) {
			return i
		}
	}
	return -1
}

// flash_balance = 0 is the shader without the key (the BP_NO_FLASH_BALANCE
// variant compiles the balance out), bit for bit: over cadence, phase,
// soften, min flash, decay, mask, output encoding and dither, three
// different fields and saturating content.
func TestOffscreenFlashBalanceOffEqualsShaderWithoutKey(t *testing.T) {
	testenv.SkipNumericRace(t)
	with := device(t)
	without, err := newWithHeader(Options{}, "#define BP_NO_FLASH_BALANCE\n"+shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(without) })
	const w, h = 48, 360
	fields := balanceFields(w, h, false)
	ta, fa := uploadFields(t, with, w, h, fields)
	tb, fb := uploadFields(t, without, w, h, fields)
	cases := 0
	for _, fph := range []float32{2, 2.001, 2.5, 3.2, 4} {
		for k, shape := range [][3]float32{{0, 0, 0}, {.3, 0, 0}, {0, 1.5, 0}, {1, .5, 0}, {0, 0, .25}, {0, 0, .5}} {
			p := RefreshParameters{FPH: fph, Gain: .85, Beam: true, SeamSoften: shape[0], MinFlash: shape[1], PhosphorDecay: shape[2]}
			if k%2 == 1 {
				p.Mask, p.MaskSize, p.MaskStrength, p.MaskCut = true, 3, .7, .7
			}
			if k >= 3 {
				p.Encode, p.Dither, p.SlotNits, p.PeakNits, p.ReferenceNits, p.AbsolutePQ = true, true, 250, 1000, 270, true
			}
			for m := 0; m < 7; m++ {
				p.Phase, p.TemporalSeed = float32(m)/7, uint32(m*31+k)
				a, b := refreshPixels(t, with, ta, fa, p), refreshPixels(t, without, tb, fb, p)
				if i := firstBitDifference(a, b); i >= 0 {
					t.Fatalf("fph %g shape %v phase %g row %d ch %d: key off %.9g, shader without the key %.9g", fph, shape, p.Phase, i/4/w, i%4, a[i], b[i])
				}
				// The variant ignores the key; the real shader must not.
				if m == 3 {
					p.FlashBalance = 1
					on, ignored := refreshPixels(t, with, ta, fa, p), refreshPixels(t, without, tb, fb, p)
					if firstBitDifference(ignored, b) >= 0 || firstBitDifference(on, a) < 0 {
						t.Fatalf("fph %g shape %v: the key is not what the variant removes", fph, shape)
					}
					p.FlashBalance = 0
				}
				cases++
			}
		}
	}
	t.Logf("%d refreshes equal bit for bit", cases)
}

// Cover shim.c's five history headers, with and without BP_COUNT_CLAMPS,
// and real halos with SD 480 cost-test settings, damper wires and black lift.
// Float32 output also checks differences that production float16 could hide.
func TestOffscreenFlashBalanceOffProductionBuilds(t *testing.T) {
	testenv.SkipNumericRace(t)
	with := device(t)
	without, err := newWithHeader(Options{}, "#define BP_NO_FLASH_BALANCE\n"+shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(without) })
	const w, h = 48, 360
	fields := balanceFields(w, h, false)
	_, fa := uploadFields(t, with, w, h, fields)
	_, fb := uploadFields(t, without, w, h, fields)
	var fa16, fb16 [3]*Texture
	var ha, hb [3]*Texture
	for i := range ha {
		fa16[i] = texture(t, with, w, h, 16)
		fb16[i] = texture(t, without, w, h, 16)
		for _, field := range []*Texture{fa16[i], fb16[i]} {
			field.Clear(.8-.2*float32(i), .4, .1+.1*float32(i), 1)
		}
		ha[i] = texture(t, with, w/look.Downsample, h/look.Downsample, 16)
		hb[i] = texture(t, without, w/look.Downsample, h/look.Downsample, 16)
		for _, halo := range []*Texture{ha[i], hb[i]} {
			halo.Clear(.3-.05*float32(i), .2, .1+.02*float32(i), .2)
		}
	}
	// Header variants 0, 1, 2, 3, 4 in bp_alias_variant order.
	for variant, indices := range [][3]int{{0, 1, 2}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 0, 0}} {
		for _, halo := range []bool{false, true} {
			for _, count := range []bool{false, true} {
				for _, bits := range []int{16, 32} {
					t.Run(fmt.Sprintf("variant%d/halo%t/count%t/float%d", variant, halo, count, bits), func(t *testing.T) {
						ta, tb := texture(t, with, w, h, bits), texture(t, without, w, h, bits)
						var aFields, bFields [3]*Texture
						p := RefreshParameters{Gain: 1, Beam: true, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5,
							SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
							PhosphorDecay: .25, BlackLift: .2, Picture: [4]float32{6, 0, 42, h},
							DamperRows: [2]float32{120, 240}, DamperStrength: .25, CountClamps: count}
						for i, index := range indices {
							aFields[i], bFields[i] = fa[index], fb[index]
							if bits == 16 {
								aFields[i], bFields[i] = fa16[index], fb16[index]
							}
						}
						if halo {
							p.HaloNits, p.HaloShape, p.HaloPeakNits, p.HaloMask = 10, .2, 14, .4
						}
						for _, d := range []*Device{with, without} {
							if !d.ResetClamps() {
								t.Fatal("pending clamp measurement")
							}
						}
						cases := 0
						for _, fph := range []float32{2, 2.5, 4} {
							p.FPH = fph
							for m := 0; m < 7; m++ {
								p.Phase, p.TemporalSeed = float32(m)/7, uint32(m*31)
								if halo {
									for i, index := range indices {
										p.Halos[i] = ha[index]
									}
								}
								a := refreshPixels(t, with, ta, aFields, p)
								if halo {
									for i, index := range indices {
										p.Halos[i] = hb[index]
									}
								}
								b := refreshPixels(t, without, tb, bFields, p)
								changed, first, maxDiff := 0, -1, 0.0
								for i := range a {
									if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
										if first < 0 {
											first = i
										}
										changed++
										maxDiff = math.Max(maxDiff, math.Abs(float64(a[i])-float64(b[i])))
									}
								}
								if changed > 0 {
									t.Fatalf("fph %g phase %g: %d/%d components differ, max absolute difference %.9g; first row %d col %d ch %d: key 0 %.9g (%08x), without key %.9g (%08x)", fph, p.Phase, changed, len(a), maxDiff, first/4/w, first/4%w, first%4, a[first], math.Float32bits(a[first]), b[first], math.Float32bits(b[first]))
								}
								cases++
							}
						}
						if count {
							a, b := with.PollClamps(), without.PollClamps()
							if !a.Valid || !b.Valid || a.Submitted != uint64(cases) || b.Submitted != uint64(cases) || a.ClampsSkipped != 0 || b.ClampsSkipped != 0 || a.ClampedPixels != b.ClampedPixels {
								t.Fatalf("clamp builds not fully measured or disagree: key 0 %+v, without key %+v", a, b)
							}
						}
						t.Logf("%d refreshes equal bit for bit (maximum difference 0)", cases)
					})
				}
			}
		}
	}
}

// GPU and CPU agree with the balance half and fully on, in every flash
// shape, with three different fields, gain below 1 and saturated colours.
func TestOffscreenFlashBalanceMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 24, 256
	fields := balanceFields(w, h, false)
	target, f := uploadFields(t, d, w, h, fields)
	const gain = .85
	worst := 0.0
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(5, 2), clock.New(12, 5), clock.New(4, 1)} {
		for _, shape := range [][3]float64{{0, 0, 0}, {.3, 0, 0}, {0, 1.5, 0}, {0, 0, .1}, {0, 0, .25}, {0, 0, .5}} {
			for _, k := range []float64{.5, 1} {
				p := RefreshParameters{FPH: float32(r.Float64()), Gain: gain, Beam: true, SeamSoften: float32(shape[0]), MinFlash: float32(shape[1]), PhosphorDecay: float32(shape[2]), FlashBalance: float32(k)}
				for m := uint64(0); m < min(r.Num, 7); m++ {
					p.Phase = float32(clock.Phase(m*37, r))
					pixels := refreshPixels(t, d, target, f, p)
					for px := 0; px < w*h; px++ {
						var hist beamref.History
						for age := range hist {
							for ch := range hist[age] {
								hist[age][ch] = float64(fields[age][px*4+ch])
							}
						}
						// The shader's own float32 uniforms, so only the arithmetic differs.
						want := beamref.EmitBalanced(hist, float64(p.Phase), (float64(px/w)+.5)/h, float64(p.FPH), float64(p.Gain), float64(p.SeamSoften), float64(p.MinFlash), float64(p.PhosphorDecay), k)
						for ch := 0; ch < 3; ch++ {
							diff := math.Abs(float64(pixels[px*4+ch]) - want[ch])
							worst = math.Max(worst, diff)
							if diff > 1e-5 {
								t.Fatalf("fph %s shape %v balance %g MSC %d row %d col %d ch %d: GPU %.9g CPU %.9g", r, shape, k, m, px/w, px%w, ch, pixels[px*4+ch], want[ch])
							}
						}
					}
				}
			}
		}
	}
	t.Logf("worst GPU-CPU difference %.2g slot", worst)
}

// Grey pixels are bit-identical with the key on, half on and off.
func TestOffscreenFlashBalanceLeavesGreyBitIdentical(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 24, 256
	target, f := uploadFields(t, d, w, h, balanceFields(w, h, true))
	for _, fph := range []float32{2, 2.001, 2.5, 4} {
		for k, shape := range [][3]float32{{0, 0, 0}, {.3, 1.5, 0}, {0, 0, .25}} {
			p := RefreshParameters{FPH: fph, Gain: .85, Beam: true, SeamSoften: shape[0], MinFlash: shape[1], PhosphorDecay: shape[2]}
			if k == 2 {
				p.Mask, p.MaskSize, p.MaskStrength, p.MaskCut = true, 3, .7, .7
				p.Encode, p.Dither, p.SlotNits, p.PeakNits, p.ReferenceNits, p.AbsolutePQ = true, true, 250, 1000, 270, true
			}
			for m := 0; m < 5; m++ {
				p.Phase, p.FlashBalance = float32(m)/5, 0
				off := refreshPixels(t, d, target, f, p)
				for _, b := range []float32{.4, 1} {
					p.FlashBalance = b
					if i := firstBitDifference(refreshPixels(t, d, target, f, p), off); i >= 0 {
						t.Fatalf("fph %g shape %v balance %g phase %g row %d: grey changed", fph, shape, b, p.Phase, i/4/w)
					}
				}
			}
		}
	}
}

// The fringe on the GPU, in numbers: for a steady orange at 96 Hz, how
// differently red and green split their light over the refreshes of a
// cycle. Off, red is still lit in refreshes where green has finished; on,
// both channels put the same share of their light in every refresh. The
// one exception is decay: the one-slot cap trims the brightest channel's
// tail where it runs into the next flash (as it does with the key off) and
// not the dimmer channels', which leaves a small remainder.
func TestOffscreenFlashBalanceRemovesChannelSpread(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 8, 400
	in := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	r := clock.New(5, 2)
	for _, red := range []float32{.5, .8} {
		in.Clear(red, red/2, 0, 1)
		for _, tau := range []float32{0, .25} {
			var spread [2]float64
			for i, k := range []float32{0, 1} {
				p := RefreshParameters{FPH: float32(r.Float64()), Gain: 1, Beam: true, PhosphorDecay: tau, FlashBalance: k}
				levels := make([][]float32, r.Num)
				for m := range levels {
					p.Phase = float32(clock.Phase(uint64(m), r))
					levels[m] = refreshPixels(t, d, out, [3]*Texture{in, in, in}, p)
				}
				for y := 0; y < h; y++ {
					var sumR, sumG float64
					for m := range levels {
						sumR += float64(levels[m][y*w*4])
						sumG += float64(levels[m][y*w*4+1])
					}
					for m := range levels {
						spread[i] = math.Max(spread[i], math.Abs(float64(levels[m][y*w*4])/sumR-float64(levels[m][y*w*4+1])/sumG))
					}
				}
			}
			t.Logf("orange %.1f/%.2f/0, decay %.2f: largest difference between red's and green's share of a refresh: off %.3f, on %.2g", red, red/2, tau, spread[0], spread[1])
			limit := 1e-5
			if tau > 0 {
				limit = .005
			}
			if spread[0] < .15 || spread[1] > limit {
				t.Fatalf("orange %g decay %g: channel spread off %.3f on %.3g (limit %g)", red, tau, spread[0], spread[1], limit)
			}
		}
	}
}

// Cost of the key on the 4K panel, per refresh: the SD 480 beam pass (mg
// grille, strobed masked halo, decay 0.25, black lift) on a picture of
// saturated colours, with the key off, half and fully on, and the shader
// without the key (BP_NO_FLASH_BALANCE) for what the off path pays.
// Alternated so drift cancels; wall time per call with the GPU drained.
func TestFlashBalanceCost4K(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	with := device(t)
	with.specialized = false // isolate this feature's runtime-branch cost
	without, err := newWithHeader(Options{}, "#define BP_NO_FLASH_BALANCE\n"+shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(without) })
	const W, H = 3840, 2160
	lw, lh := W/look.Downsample, H/look.Downsample
	build := func(d *Device) func(k float32) func() error {
		out := texture(t, d, W, H, 16)
		var f, halo [3]*Texture
		for i := range f {
			f[i], halo[i] = texture(t, d, W, H, 16), texture(t, d, lw, lh, 16)
			f[i].Clear(.8-.2*float32(i), .4, .1+.1*float32(i), 1)
			halo[i].Clear(.3, .2, .1, .2)
		}
		p := RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Phase: .3, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5,
			SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
			PhosphorDecay: .25, BlackLift: .2, HaloNits: 10, HaloShape: .2, HaloPeakNits: 14, HaloMask: .4, Halos: halo, Picture: [4]float32{480, 0, 3360, 2160}}
		return func(k float32) func() error {
			return func() error { p.FlashBalance = k; return d.Refresh(out, f[0], f[1], f[2], p) }
		}
	}
	a, b := build(with), build(without)
	var absent, off, half, on float64
	const rounds = 6
	for range rounds {
		absent += gpuCost(t, without, b(0)) / rounds
		off += gpuCost(t, with, a(0)) / rounds
		half += gpuCost(t, with, a(.5)) / rounds
		on += gpuCost(t, with, a(1)) / rounds
	}
	t.Logf("per refresh, 4K beam pass (SD 480 look, decay 0.25): shader without the key %.3f ms | key 0 %.3f ms | 0.5 %.3f ms | 1 %.3f ms", absent, off, half, on)
}
