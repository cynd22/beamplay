package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"math"
	"testing"
)

func TestDecayScenesMatchCPU(t *testing.T) {
	parent := device(t)
	for _, scene := range []calibration.DecayScene{"field", "horizontal", "vertical"} {
		t.Run(string(scene), func(t *testing.T) {
			header, err := scene.Header()
			if err != nil {
				t.Fatal(err)
			}
			d, err := NewBorrowedWithHeader(parent.NativeHandle(), header)
			if err != nil {
				t.Fatal(err)
			}
			defer closeTestDevice(d)
			const w, h = 96, 64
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
			pixels, err := scene.Build(w, h)
			if err != nil {
				t.Fatal(err)
			}
			if err = field.UploadRGBA(pixels); err != nil {
				t.Fatal(err)
			}
			// A larger history step makes distinct moving edges observable at
			// this small test size. Runtime uses 0.05 / tubeHz per cycle.
			position, step := float32(.13793), float32(.01583)
			if scene == "field" {
				position, step = 0, 0
			}
			for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2)} {
				for _, tau := range calibration.DecaySteps {
					for _, beam := range []bool{true, false} {
						p := RefreshParameters{FPH: float32(ratio.Float64()), Gain: 1, Beam: beam, PhosphorDecay: float32(tau), MatchLevel: position, MatchRatio: step, SlotNits: 80, PeakNits: 400, ReferenceNits: 270}
						for m := uint64(0); m < ratio.Num; m++ {
							p.Phase = float32(clock.Phase(m, ratio))
							if err = d.Refresh(target, field, field, field, p); err != nil {
								t.Fatal(err)
							}
							got, err := target.Readback()
							if err != nil {
								t.Fatal(err)
							}
							for y := 0; y < h; y++ {
								for x := 0; x < w; x++ {
									history := scene.History(x, y, w, h, float64(position), float64(step))
									want := history[0][0]
									if beam {
										want = beamref.EmitPhosphor(history, float64(p.Phase), (float64(y)+.5)/h, ratio.Float64(), 1, float64(p.PhosphorDecay))[0]
									}
									if mark := calibration.DecayMarkerNits(x, y, w, h, indexDecay(tau), beam); mark >= 0 {
										want = mark / 80
									}
									v := float64(got[(y*w+x)*4])
									if math.IsNaN(v) || math.Abs(v-want) > 4e-6 {
										t.Fatalf("scene=%s fph=%s tau=%g msc=%d xy=%d,%d GPU=%g CPU=%g", scene, ratio, tau, m, x, y, v, want)
									}
								}
							}
						}
						// Exercise the real output guard with excess slot light, PQ
						// and dither, in both compositor mappings.
						for _, absolute := range []bool{false, true} {
							p.Encode, p.Dither, p.AbsolutePQ, p.SlotNits, p.BlackLift = true, true, absolute, 4000, .2
							if err = d.Refresh(target, field, field, field, p); err != nil {
								t.Fatal(err)
							}
							got, err := target.Readback()
							if err != nil {
								t.Fatal(err)
							}
							output := beamref.Output{Peak: 400, Reference: 270, Absolute: absolute}
							ceiling := float64(output.Ceiling10()) / 1023
							for i, v := range got {
								if i%4 != 3 {
									x, y := (i/4)%w, (i/4)/w
									if mark := calibration.DecayMarkerNits(x, y, w, h, indexDecay(tau), beam); mark >= 0 {
										markerOutput := output
										markerOutput.Dither = true
										want := markerOutput.Code(mark, x, y)
										if math.Abs(float64(v)-want) > 3e-6 {
											t.Fatalf("steady marker encoded light scene=%s xy=%d,%d got=%g want=%g", scene, x, y, v, want)
										}
									}
								}
								if i%4 != 3 && (math.IsNaN(float64(v)) || v < 0 || float64(v) > ceiling+1e-7) {
									t.Fatalf("scene=%s tau=%g code=%g ceiling=%g", scene, tau, v, ceiling)
								}
							}
						}
					}
				}
			}
		})
	}
}

func indexDecay(value float64) int {
	for i, v := range calibration.DecaySteps {
		if value == v {
			return i
		}
	}
	return -1
}
