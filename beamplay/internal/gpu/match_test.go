package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// T4 match: the pulsed patch must equal the CPU beam reference times level,
// the steady patch level*ratio/fph per refresh, background black, for either
// side swap; and at ratio 1 both patches carry equal energy per cycle.
func TestT4MatchShaderMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	if testing.Short() {
		t.Skip("offscreen GPU proof")
	}
	testenv.RequireGPU(t)
	parent, err := NewWithOptions(Options{Validation: true, DisableVideo: true})
	if err != nil {
		t.Fatal(err)
	}
	completed := false
	defer func() {
		if completed && !parent.Failed() {
			closeTestDevice(parent)
		} else {
			retainTestNative(parent)
		}
	}()
	const w, h, gain = 128, 128, .7
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(4, 1)} {
		spec := calibration.Spec{Name: "t4m", PeakNits: 400, ReferenceNits: 270, Mapping: budget.PQAbsolute, FPH: ratio, Gain: gain}
		d, err := NewBorrowedWithHeader(parent.NativeHandle(), spec.Header())
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer closeTestDevice(d)
			input, err := spec.Build(w, h)
			if err != nil {
				t.Fatal(err)
			}
			field, err := d.NewTexture(w, h, 32)
			if err != nil {
				t.Fatal(err)
			}
			defer closeTestTexture(d, field)
			target, err := d.NewTexture(w, h, 32)
			if err != nil {
				t.Fatal(err)
			}
			defer closeTestTexture(d, target)
			if err := field.UploadRGBA(input); err != nil {
				t.Fatal(err)
			}
			fph := ratio.Float64()
			for _, c := range []struct {
				level, steady float64
				swap          bool
			}{{.5, 1.2, false}, {.25, .8, true}, {.95, 1, false}} {
				params := RefreshParameters{FPH: float32(fph), Gain: gain, Beam: true, SlotNits: 380, PeakNits: 400, ReferenceNits: 270, CountClamps: true, MatchLevel: float32(c.level), MatchRatio: float32(c.steady), MatchSwap: c.swap}
				var energy [3]float64 // background, pulsed, steady at a patch centre row
				for m := uint64(0); m < uint64(ratio.Num); m++ {
					params.Phase = float32(clock.Phase(m, ratio))
					if err := d.Refresh(target, field, field, field, params); err != nil {
						t.Fatal(err)
					}
					pixels, err := target.Readback()
					if err != nil {
						t.Fatal(err)
					}
					for y := 0; y < h; y++ {
						for x := 0; x < w; x++ {
							i := (y*w + x) * 4
							side := calibration.MatchPatch(x, y, w, h)
							want := 0.0
							pulsed := (side == 1) != c.swap
							if side > 0 {
								b := float64(input[i])
								if pulsed {
									want = beamref.Emit(beamref.History{{b, b, b}, {b, b, b}, {b, b, b}}, clock.Phase(m, ratio), (float64(y)+.5)/h, fph, gain)[0] * c.level
								} else {
									want = c.level * c.steady / fph
								}
							}
							if delta := math.Abs(float64(pixels[i]) - want); math.IsNaN(delta) || delta > 6e-6 {
								t.Fatalf("fph=%v case=%+v MSC=%d pixel=%d,%d side=%d GPU=%g CPU=%g", ratio, c, m, x, y, side, pixels[i], want)
							}
							if y == h/2 && (x == 40 || x == 85) {
								energy[map[bool]int{true: 1, false: 2}[pulsed]] += float64(pixels[i])
							}
						}
					}
				}
				if c.steady == 1 && math.Abs(energy[1]-energy[2]) > 1e-5 {
					t.Fatalf("fph=%v ratio 1 energy pulsed %g steady %g", ratio, energy[1], energy[2])
				}
			}
			if feedback := d.PollClamps(); d.Failed() || d.Diagnostics().ValidationErrors != 0 || feedback.ClampedPixels != 0 {
				t.Fatalf("GPU feedback %+v", feedback)
			}
		}()
	}
	completed = true
}

func TestT4MatchUniformsRefuseMask(t *testing.T) {
	tex := &Texture{Width: 4, Height: 4}
	if _, err := refreshParameters(tex, tex, tex, tex, RefreshParameters{Gain: 1, Mask: true, MaskSize: 2, MatchLevel: .5, MatchRatio: 1}); err == nil {
		t.Fatal("match uniforms accepted with mask on")
	}
	p, err := refreshParameters(tex, tex, tex, tex, RefreshParameters{Gain: 1, MatchLevel: .5, MatchRatio: 1.25, MatchSwap: true})
	if err != nil || p.v[8] != .5 || p.v[9] != 1.25 || p.v[10] != 1 {
		t.Fatalf("match uniforms not packed into p2: %v %v", p.v, err)
	}
}
