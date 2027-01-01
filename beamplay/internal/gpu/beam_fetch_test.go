package gpu

import (
	"beamplay/internal/testenv"
	"beamplay/shaders"
	"math"
	"math/rand"
	"testing"
)

// The beam pass fetches only the fields whose flash can meet the refresh
// window. Its output must equal the BP_FULL_FETCH variant (every field
// read) bit for bit, over cadence, phase, soften, min flash, decay, mask,
// output encoding/dither, history aliasing and saturating content.
func TestOffscreenBeamRowSkipEqualsFullFetch(t *testing.T) {
	testenv.SkipNumericRace(t)
	opt := device(t)
	full, err := newWithHeader(Options{}, "#define BP_FULL_FETCH\n"+shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(full) })
	const w, h = 48, 360
	r := rand.New(rand.NewSource(7))
	fields := make([][]float32, 3)
	for i := range fields {
		fields[i] = make([]float32, w*h*4)
		for j := range fields[i] {
			switch v := r.Float32(); {
			case j%4 == 3:
				fields[i][j] = 1
			case v < .1:
				fields[i][j] = 0
			case v > .9:
				fields[i][j] = 1 + 3*v // saturates the budget
			default:
				fields[i][j] = v
			}
		}
	}
	type set struct {
		target *Texture
		f      [3]*Texture
	}
	build := func(d *Device) set {
		var s set
		s.target = texture(t, d, w, h, 32)
		for i := range s.f {
			s.f[i] = texture(t, d, w, h, 32)
			if err := s.f[i].UploadRGBA(fields[i]); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	a, b := build(opt), build(full)
	histories := [][3]int{{0, 1, 2}, {0, 0, 0}, {0, 1, 1}, {0, 0, 1}}
	cases := 0
	skipped := make(map[float32]int)
	decays := []float32{0, .10, .18, .2, .25, .35, .50}
	for _, fph := range []float32{2, 2.5, 3.2, 4, 5} {
		for _, soften := range []float32{0, .3, 1} {
			for _, minFlash := range []float32{0, 1.5} {
				for _, decay := range decays {
					for k, hist := range histories {
						p := RefreshParameters{FPH: fph, Gain: .8, Beam: true, SeamSoften: soften, MinFlash: minFlash, PhosphorDecay: decay}
						// Also exercise both colour-balanced paths with every decay.
						p.FlashBalance = []float32{0, .5, 0, 1}[k]
						if k%2 == 1 {
							p.Mask, p.MaskSize, p.MaskStrength, p.MaskCut = true, 3, .7, .7
						}
						if k >= 2 {
							p.Encode, p.Dither, p.SlotNits, p.PeakNits, p.ReferenceNits, p.AbsolutePQ = true, true, 250, 1000, 270, true
						}
						for m := 0; m < 7; m++ {
							p.Phase = float32(m) / 7
							p.TemporalSeed = uint32(m*31 + k)
							var out [2][]float32
							for i, s := range []set{a, b} {
								d := opt
								if i == 1 {
									d = full
								}
								if err := d.Refresh(s.target, s.f[hist[0]], s.f[hist[1]], s.f[hist[2]], p); err != nil {
									t.Fatal(err)
								}
								if out[i], err = s.target.Readback(); err != nil {
									t.Fatal(err)
								}
							}
							for i := range out[0] {
								if math.Float32bits(out[0][i]) != math.Float32bits(out[1][i]) && !(out[0][i] == 0 && out[1][i] == 0) {
									y := i / 4 / w
									t.Fatalf("fph %g soften %g min %g decay %g hist %v phase %g row %d ch %d: skip %.9g full %.9g", fph, soften, minFlash, decay, hist, p.Phase, y, i%4, out[0][i], out[1][i])
								}
							}
							cases++
							// Rows that skip at least one field (the shader's test, in
							// Go): the sweep must exercise the skip, not only the reads.
							start, mg := p.Phase*fph, soften/2+1e-4
							for y := range h {
								tube := (float32(y) + .5) / h * fph
								for _, t0 := range []float32{tube - fph, tube, tube + fph} {
									if !(t0 < start+1+mg && (decay > 0 || t0+fph > start-mg)) {
										skipped[decay]++
									}
								}
							}
						}
					}
				}
			}
		}
	}
	for _, decay := range decays {
		if skipped[decay] == 0 {
			t.Fatalf("decay %g never exercised the skip", decay)
		}
		t.Logf("decay %g: %d skipped field-rows", decay, skipped[decay])
	}
	t.Logf("%d refreshes equal bit for bit", cases)
}
