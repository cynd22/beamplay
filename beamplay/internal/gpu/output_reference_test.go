package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

// FP32 ST 2084 powers incur small code-space error. Require the same 10-bit
// integer except when that arithmetic straddles a rounding midpoint; even
// there the unrounded codes must agree within 0.011 of one 10-bit step.
const referenceCodeTolerance = 1e-5

func assertReferenceCode(t *testing.T, got, want float64, context string) {
	t.Helper()
	if math.IsNaN(got) || math.IsInf(got, 0) || math.Abs(got-want) > referenceCodeTolerance {
		t.Fatalf("%s: GPU code %.10g CPU %.10g (delta %.4g)", context, got, want, got-want)
	}
	gpu10, cpu10 := math.Round(got*1023), math.Round(want*1023)
	if gpu10 != cpu10 && math.Abs(want*1023-(math.Floor(want*1023)+.5)) > referenceCodeTolerance*1023 {
		t.Fatalf("%s: GPU 10-bit %.0f CPU %.0f", context, gpu10, cpu10)
	}
}

func TestOutputStageIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	inputs := []float32{-100, -.001, 0, 1e-6, .0001, .001, .01, .1, .199, .2, .201, .5, 1, 10, 50, 100, 203, 270, 379.9, 380, 380.1, 950, 1000, 10000, math.MaxFloat32}
	const height = 8
	w := len(inputs)
	field, out := texture(t, d, w, height, 32), texture(t, d, w, height, 32)
	data := make([]float32, w*height*4)
	for y := range height {
		for x, v := range inputs {
			copy(data[(y*w+x)*4:], []float32{v, v, v, 1})
		}
	}
	if err := field.UploadRGBA(data); err != nil {
		t.Fatal(err)
	}
	for _, peak := range []float32{100, 400, 1000} {
		for _, absolute := range []bool{false, true} {
			for _, dither := range []bool{false, true} {
				for _, seed := range []uint32{0, 1, 17, 65535, 65536, 0xffffffff} {
					p := RefreshParameters{Gain: 1, SlotNits: 1, PeakNits: peak, ReferenceNits: 270, Encode: true, AbsolutePQ: absolute, Dither: dither, TemporalSeed: seed}
					r := beamref.Output{Peak: float64(peak), Reference: 270, Absolute: absolute, Dither: dither, Seed: seed}
					if err := d.Refresh(out, field, field, field, p); err != nil {
						t.Fatal(err)
					}
					px, err := out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					for y := range height {
						for x, v := range inputs {
							want := r.Code(float64(v), x, y)
							for c := range 3 {
								got := float64(px[(y*w+x)*4+c])
								context := fmt.Sprintf("peak %g absolute %t dither %t seed %d input %g pixel %d,%d ch %d", peak, absolute, dither, seed, v, x, y, c)
								assertReferenceCode(t, got, want, context)
								assertPhysicalCeiling(t, got, p, context)
							}
						}
					}
				}
			}
		}
	}
}

func assertPhysicalCeiling(t *testing.T, code float64, p RefreshParameters, context string) {
	t.Helper()
	scale := 1.0
	if !p.AbsolutePQ {
		scale = float64(p.ReferenceNits) / 203
	}
	for _, value := range []float64{code, math.Round(code*1023) / 1023} {
		nits := budget.PQDecode(value) * scale
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || nits > .95*float64(p.PeakNits) {
			t.Fatalf("%s: code %.10g decodes to %.10g nits over ceiling %g", context, value, nits, .95*float64(p.PeakNits))
		}
	}
}

// Broken channels must render like zero light, including with dither.
// Mixed pixels also prove that a broken channel does not erase valid neighbours.
func TestOutputNonfiniteBlack(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	field, out := texture(t, d, 8, 8, 32), texture(t, d, 8, 8, 32)
	data := make([]float32, 8*8*4)
	bad := []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))}
	for i := 0; i < len(data); i += 4 {
		ch := (i / 4 / 3) % 3
		data[i+ch] = bad[(i/4)%3]
		data[i+(ch+1)%3] = 100
		data[i+3] = 1
	}
	if err := field.UploadRGBA(data); err != nil {
		t.Fatal(err)
	}
	for _, absolute := range []bool{false, true} {
		for _, dither := range []bool{false, true} {
			p := RefreshParameters{Gain: 1, SlotNits: 1, PeakNits: 400, ReferenceNits: 270, AbsolutePQ: absolute, Encode: true, Dither: dither, TemporalSeed: 17}
			r := beamref.Output{Peak: 400, Reference: 270, Absolute: absolute, Dither: dither, Seed: 17}
			if err := d.Refresh(out, field, field, field, p); err != nil {
				t.Fatal(err)
			}
			px, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for y := range 8 {
				for x := range 8 {
					for c := range 3 {
						got := float64(px[(y*8+x)*4+c])
						nits := float64(data[(y*8+x)*4+c])
						want := nits
						if math.IsNaN(nits) || math.IsInf(nits, 0) {
							want = 0
						}
						assertReferenceCode(t, got, r.Code(want, x, y), fmt.Sprintf("non-finite input %g channel %d", nits, c))
						if math.IsNaN(nits) || math.IsInf(nits, 0) {
							// The other zero channel sees the same PQ and dither.
							black := px[(y*8+x)*4+(c+2)%3]
							if px[(y*8+x)*4+c] != black {
								t.Fatalf("broken channel %g differs from ordinary black %g", got, black)
							}
						}
						assertPhysicalCeiling(t, got, p, "non-finite output")
					}
				}
			}
		}
	}
}

func TestBlackLiftAfterMaskReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 16, 8
	field, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	for _, level := range []float32{0, .25} {
		field.Clear(level, level, level, 1)
		for _, lift := range []float32{0, .2, 1, 5} {
			for _, picture := range [][4]float32{{}, {2.5, 1.5, 10.5, 6.5}} {
				for _, dither := range []bool{false, true} {
					p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 2, MaskStrength: 1, MaskCut: 1, SlotNits: 16, PeakNits: 400, ReferenceNits: 203, AbsolutePQ: true, Encode: true, BlackLift: lift, Picture: picture, Dither: dither, TemporalSeed: 11}
					r := beamref.Output{Peak: 400, Reference: 203, Absolute: true, Dither: dither, Seed: 11}
					if err := d.Refresh(out, field, field, field, p); err != nil {
						t.Fatal(err)
					}
					px, err := out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					for y := range h {
						for x := range w {
							inside := picture == [4]float32{} || (x >= 2 && x < 10 && y >= 1 && y < 6)
							var masked beamref.RGB
							for c := range 3 {
								if (x/2)%2 == 0 && c != 1 || (x/2)%2 == 1 && c == 1 {
									masked[c] = float64(level)
								}
							}
							nits := beamref.PictureLight(masked, 16, float64(lift), inside)
							for c := range 3 {
								got := float64(px[(y*w+x)*4+c])
								if !inside {
									if got != 0 {
										t.Fatalf("bar (%d,%d) ch %d = %g, want exactly zero", x, y, c, got)
									}
									continue
								}
								assertReferenceCode(t, got, r.Code(nits[c], x, y), fmt.Sprintf("level %g lift %g (%d,%d) ch %d", level, lift, x, y, c))
								// A fully closed stripe and an open stripe over black
								// receive exactly the same lift, without mask attenuation.
								if !dither && masked[c] == 0 && px[(y*w+x)*4+c] != px[(w+2)*4] {
									t.Fatal("black lift differs across black or closed mask channels")
								}
							}
						}
					}
				}
			}
		}
	}
}
