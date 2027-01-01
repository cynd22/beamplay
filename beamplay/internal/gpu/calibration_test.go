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

func TestCalibrationHeadersMatchCPUAndEnforceCeiling(t *testing.T) {
	testenv.SkipNumericRace(t)
	if testing.Short() {
		t.Skip("serial offscreen calibration proof; run it on its own")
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
			// A failed borrowed child may retain resources on this parent.
			retainTestNative(parent)
		}
	}()
	for _, name := range []string{"t1", "t2", "t4"} {
		for _, ratio := range []clock.Rational{clock.New(4, 1), clock.New(10, 3), clock.New(24, 5)} {
			if name != "t4" && ratio != clock.New(4, 1) {
				continue
			}
			for _, mapping := range []budget.Mapping{budget.PQRelative, budget.PQAbsolute} {
				spec := calibration.Spec{Name: name, PeakNits: 400, ReferenceNits: 270, Mapping: mapping, FPH: ratio, Gain: .7}
				d, err := NewBorrowedWithHeader(parent.NativeHandle(), spec.Header())
				if err != nil {
					t.Fatal(err)
				}
				func() {
					defer closeTestDevice(d)
					const w, h = 128, 128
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
					gain := float32(1)
					if name == "t4" {
						gain = .7
					}
					params := RefreshParameters{FPH: float32(ratio.Float64()), Gain: gain, Beam: name == "t4", SlotNits: 380, PeakNits: 400, ReferenceNits: 270, CountClamps: true}
					var maxError float64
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
								rgb := beamref.RGB{float64(input[i]), float64(input[i+1]), float64(input[i+2])}
								want := rgb
								if name == "t4" {
									if x < w/2 {
										want = beamref.Emit(beamref.History{rgb, rgb, rgb}, clock.Phase(m, ratio), (float64(y)+.5)/h, ratio.Float64(), .7)
									} else {
										for c := range want {
											want[c] *= .7
										}
									}
									for c := range want {
										want[c] *= float64(input[i+3])
									}
								}
								for c := range want {
									delta := math.Abs(float64(pixels[i+c]) - want[c])
									if math.IsNaN(delta) || delta > 6e-6 {
										t.Fatalf("pattern=%s fph=%v MSC=%d pixel=%d,%d channel=%d GPU=%g CPU=%g delta=%g", name, ratio, m, x, y, c, pixels[i+c], want[c], delta)
									}
									maxError = math.Max(maxError, delta)
								}
							}
						}
					}
					params.Encode, params.AbsolutePQ = true, mapping == budget.PQAbsolute
					if err := d.Refresh(target, field, field, field, params); err != nil {
						t.Fatal(err)
					}
					pixels, err := target.Readback()
					if err != nil {
						t.Fatal(err)
					}
					ceiling, _ := budget.Encode(380, 270, mapping)
					for i, value := range pixels {
						if i%4 != 3 && (math.IsNaN(float64(value)) || value < 0 || float64(value) > ceiling+2e-6) {
							t.Fatalf("pattern=%s mapping=%v code=%g ceiling=%g", name, mapping, value, ceiling)
						}
					}
					feedback := d.PollClamps()
					if d.Failed() || d.Diagnostics().ValidationErrors != 0 || feedback.Failed || feedback.ClampedPixels != 0 || feedback.ClampsSkipped != 0 || feedback.Pending != 0 {
						t.Fatalf("calibration GPU feedback: %+v", feedback)
					}
					t.Logf("pattern=%s fph=%v mapping=%v max_linear_error=%g ceiling_safe=true", name, ratio, mapping, maxError)
				}()
			}
		}
	}
	completed = true
}
