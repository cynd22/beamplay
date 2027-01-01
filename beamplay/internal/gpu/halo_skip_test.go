package gpu

import (
	"beamplay/shaders"
	"math"
	"testing"
)

// Compare production halo skips with the unchanged expression, including
// exact row/window boundaries, accepted extreme FPH and nonfinite halo data.
func TestSpecializedHaloSkipExact(t *testing.T) {
	d := device(t)
	baseline, err := NewBorrowedWithHeader(d.NativeHandle(), specialWithoutHaloSkip(t, shaders.DefaultGrilleHeader()))
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Close()
	variant, err := NewBorrowed(d.NativeHandle())
	if err != nil {
		t.Fatal(err)
	}
	defer variant.Close()
	s := specialFixture(t, d, 48, 32, true)
	for _, data := range []string{"finite", "nonfinite"} {
		if data == "nonfinite" {
			for index, h := range s.halos {
				px := make([]float32, h.Width*h.Height*4)
				values := []float32{0, .1, 1, -1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))}
				for i := range px {
					px[i] = values[(i+index)%len(values)]
				}
				if err := h.UploadRGBA(px); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, fph := range []float32{2, 2.5, 8, 32, 1024, 65535.99, 1e6, 1e20} {
			for _, tau := range []float32{.0001, .25, .5} {
				edge := (float32(16)+.5)/32 - 1/fph
				phases := []float32{0, .2, .4, .6, .8, edge, math.Nextafter32(edge, 0), math.Nextafter32(edge, 1)}
				for phase, phaseValue := range phases {
					q := s
					q.p.FPH = fph
					q.p.PhosphorDecay = tau
					q.p.Phase = phaseValue
					q.p.TemporalSeed = uint32(phase)
					q.p.CountClamps = phase%2 == 1
					if err := baseline.Refresh(q.out, q.fields[0], q.fields[1], q.fields[2], q.p); err != nil {
						t.Fatal(err)
					}
					a, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					if err := variant.Refresh(q.out, q.fields[0], q.fields[1], q.fields[2], q.p); err != nil {
						t.Fatal(err)
					}
					b, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					different, codes := 0, 0
					for i := range a {
						if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
							different++
						}
						if math.Floor(float64(a[i])*1023+.5) != math.Floor(float64(b[i])*1023+.5) {
							codes++
						}
					}
					if different > 0 {
						t.Errorf("data=%s fph=%g tau=%g phase=%d differences=%d codes=%d", data, fph, tau, phase, different, codes)
					}
				}
			}
		}
	}
	baseline.Finish()
	variant.Finish()
	a, b := baseline.PollClamps(), variant.PollClamps()
	if a.Failed || b.Failed || a.ClampedPixels != b.ClampedPixels || a.Submitted != b.Submitted || a.Completed != b.Completed || a.ClampsSkipped != b.ClampsSkipped {
		t.Fatalf("clamp feedback differs: %+v / %+v", a, b)
	}

}

func TestCommonBeamNonfiniteInputs(t *testing.T) {
	d := device(t)
	baseline, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Close()
	s := specialFixture(t, d, 48, 32, true)
	values := []float32{0, .1, .7, 1, -1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))}
	for index, field := range s.fields {
		px := make([]float32, field.Width*field.Height*4)
		for i := range px {
			px[i] = values[(i+index)%len(values)]
		}
		if err := field.UploadRGBA(px); err != nil {
			t.Fatal(err)
		}
	}
	for phase := range 10 {
		s.p.CountClamps = phase%2 == 1
		if err := s.draw(baseline, phase); err != nil {
			t.Fatal(err)
		}
		a, err := s.out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.draw(d, phase); err != nil {
			t.Fatal(err)
		}
		b, err := s.out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		differences := 0
		for i := range a {
			if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
				differences++
			}
		}
		if differences != 0 {
			t.Errorf("phase=%d nonfinite-field differences=%d", phase, differences)
		}
	}
}
