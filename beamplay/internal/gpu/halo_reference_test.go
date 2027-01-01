package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

func TestHaloHistoryAndMaskIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, height = 48, 48
	out := texture(t, d, w, height, 32)
	var fields, halos [3]*Texture
	// Different colours and energy-weighted durations make an age swap or
	// accidental reuse of one history texture observable. Constant textures
	// isolate temporal/mask weighting from the separately tested glass blur.
	samples := [3]beamref.HaloField{
		{Light: beamref.RGB{.125, .375, .25}, SourceEnergy: .1875},
		{Light: beamref.RGB{.625, .25, .5}, SourceEnergy: .46875},
		{Light: beamref.RGB{.25, .5, .75}, SourceEnergy: .28125},
	}
	for age, s := range samples {
		fields[age] = texture(t, d, w, height, 32)
		fields[age].Clear(0, 0, 0, 1)
		halos[age] = texture(t, d, w/8, height/8, 32)
		halos[age].Clear(float32(s.Light[0]), float32(s.Light[1]), float32(s.Light[2]), float32(s.SourceEnergy))
	}
	for _, fph := range []float32{2, 2.5} {
		for _, shape := range []float32{0, .5, 1} {
			for _, mode := range []struct {
				name                                string
				beam                                bool
				peak, gain, soften, minFlash, decay float32
			}{
				{"beam off", false, 40, 1, 0, 0, 0},
				{"steady rolling", true, 0, 1, 0, 0, 0},
				{"hard strobe", true, 40, 1, 0, 0, 0},
				{"soft min flash", true, 40, .7, .25, 1.5, 0},
				{"decay", true, 40, .7, 0, 0, .25},
			} {
				for _, mask := range []struct {
					typ     int
					share   float32
					enabled bool
				}{
					{look.MaskMG, 1, false}, {look.MaskMG, 0, true},
					{look.MaskMG, .4, true}, {look.MaskRGB, 1, true},
					{look.MaskSlot, .4, true}, {look.MaskDot, 1, true},
				} {
					for _, phase := range []float32{0, .2, .6, .9} {
						p := RefreshParameters{FPH: fph, Phase: phase, Gain: mode.gain, Beam: mode.beam,
							PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true,
							HaloNits: 20, HaloShape: shape, HaloPeakNits: mode.peak, Halos: halos,
							Mask: mask.enabled, MaskType: mask.typ, MaskSize: 2, MaskStrength: .75, MaskCut: .1,
							MaskStripe: 2, MaskCell: 4, HaloMask: mask.share,
							SeamSoften: mode.soften, MinFlash: mode.minFlash, PhosphorDecay: mode.decay}
						r := beamref.Halo{FPH: float64(fph), Phase: float64(phase), Gain: float64(mode.gain), Beam: mode.beam,
							Reserve: 20, Shape: float64(shape), Peak: float64(mode.peak),
							Soften: float64(mode.soften), MinFlash: float64(mode.minFlash), Decay: float64(mode.decay)}
						if err := d.Refresh(out, fields[0], fields[1], fields[2], p); err != nil {
							t.Fatal(err)
						}
						px, err := out.Readback()
						if err != nil {
							t.Fatal(err)
						}
						for y := range height {
							light := r.Light(samples, (float64(y)+.5)/height)
							for x := range w {
								pattern := beamref.RGB(look.MaskPattern(mask.typ, 2, 2, 4, x, y))
								mean := .5
								if mask.typ == look.MaskRGB {
									mean = 1.0 / 3
								}
								if mask.typ == look.MaskSlot || mask.typ == look.MaskDot {
									mean = 1.0 / 4
								}
								share, cap := float64(mask.share), 0.0
								if !mask.enabled {
									share = 0
								}
								if mode.beam {
									cap = float64(mode.peak)
								}
								wantNits := beamref.MaskHalo(light, pattern, mean, .75, share, cap)
								for c := range 3 {
									context := fmt.Sprintf("%s fph %g phase %g shape %g mask %+v pixel %d,%d ch %d", mode.name, fph, phase, shape, mask, x, y, c)
									assertReferenceCode(t, float64(px[(y*w+x)*4+c]), budget.PQEncode(wantNits[c]), context)
								}
							}
						}
					}
				}
			}
		}
	}
}

// Explain the older average test's 1.5%/3% allowances by measuring its exact
// cases against arithmetic, without widening either allowance. FP32 targets
// store continuous PQ codes, so no 10-bit quantization happens in that test.
// With decay, only three fields are retained: the missing older exponential
// tail loses a small amount of light, which this reference also exposes.
func TestHaloAverageToleranceAccounting(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, height = 32, 48
	field, out := texture(t, d, w, height, 32), texture(t, d, w, height, 32)
	field.Clear(0, 0, 0, 1)
	halo := texture(t, d, w/8, height/8, 32)
	halo.Clear(.5, .3, .1, .3)
	f := beamref.HaloField{Light: beamref.RGB{.5, float64(float32(.3)), float64(float32(.1))}, SourceEnergy: float64(float32(.3))}
	for _, tc := range []struct {
		name                  string
		ratio                 clock.Rational
		gain, decay, minFlash float32
	}{
		{"fph3", clock.New(3, 1), 1, 0, 0},
		{"fph5/2 gain .7", clock.New(5, 2), .7, 0, 0},
		{"decay .25", clock.New(3, 1), 1, .25, 0},
		{"min flash 2", clock.New(3, 1), 1, 0, 2},
	} {
		var gpuSum, cpuSum [height][3]float64
		for m := uint64(0); m < tc.ratio.Num; m++ {
			phase := float32(clock.Phase(m, tc.ratio))
			p := RefreshParameters{FPH: float32(tc.ratio.Float64()), Phase: phase, Gain: tc.gain, Beam: true, PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true, HaloNits: 20, HaloShape: .5, HaloPeakNits: 40, Halos: [3]*Texture{halo, halo, halo}, PhosphorDecay: tc.decay, MinFlash: tc.minFlash}
			r := beamref.Halo{FPH: float64(p.FPH), Phase: float64(phase), Gain: float64(tc.gain), Beam: true, Reserve: 20, Shape: .5, Peak: 40, Decay: float64(tc.decay), MinFlash: float64(tc.minFlash)}
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			px, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for y := range height {
				want := r.Light([3]beamref.HaloField{f, f, f}, (float64(y)+.5)/height)
				for c := range 3 {
					code := float64(px[(y*w+3)*4+c])
					assertReferenceCode(t, code, budget.PQEncode(want[c]), tc.name)
					gpuSum[y][c] += budget.PQDecode(code)
					cpuSum[y][c] += want[c]
				}
			}
		}
		maxGPU, maxCPU := 0.0, 0.0
		for y := range height {
			for c, v := range f.Light {
				steady := 20 * (.5*v*v + .5*v)
				maxGPU = math.Max(maxGPU, math.Abs(gpuSum[y][c]/float64(tc.ratio.Num)/steady-1))
				maxCPU = math.Max(maxCPU, math.Abs(cpuSum[y][c]/float64(tc.ratio.Num)/steady-1))
			}
		}
		t.Logf("%s maximum average relative error: GPU %.8g CPU %.8g", tc.name, maxGPU, maxCPU)
		// No decay conserves energy exactly; three-cycle decay truncation
		// for this particular input must be below 0.1%, much less than 3%.
		limit := 1e-4
		if tc.decay > 0 {
			limit = .001
			// At the last row the first omitted flash (age 3) began at
			// tube - 2*fph. Sum its tail and all older periodic tails:
			// missing average / steady = tau/length * exp(-gap/tau).
			// This predicts the loss without invoking Halo.Light.
			fph, tau := tc.ratio.Float64(), float64(tc.decay)
			tube := (height - .5) / height * fph
			length := f.SourceEnergy / .5 * fph * float64(tc.gain)
			gap := 2*fph - tube - (length - tau)
			missing := tau / length * math.Exp(-gap/tau)
			if math.Abs(maxCPU-missing) > 2e-7 {
				t.Fatalf("decay deficit %g, older-tail integral predicts %g", maxCPU, missing)
			}
		}
		if maxCPU > limit || maxGPU > limit {
			t.Fatalf("%s: unexplained average error GPU %g CPU %g", tc.name, maxGPU, maxCPU)
		}
	}
}
