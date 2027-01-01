package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

// Deterministic coloured detail, dark pixels, HDR values, an edge and an
// isolated highlight exercise colour, interpolation and boundary handling.
func referenceImage(w, h int, pq bool) beamref.Image {
	im := beamref.Image{Width: w, Height: h, Pixels: make([]beamref.RGB, w*h)}
	for y := range h {
		for x := range w {
			p := beamref.RGB{float64((x*17+y*3)%29) / 29, float64((x+y*7)%19) / 19, 0}
			if x >= w/2 {
				p[2] = 2
			}
			if x == w/3 && y == h/3 {
				p = beamref.RGB{4, 2, .25}
			}
			for c, v := range p {
				if pq {
					v = budget.PQEncode(v * 100)
				}
				// The CPU model starts from exactly the uploaded floats.
				im.Pixels[y*w+x][c] = float64(float32(v))
			}
		}
	}
	return im
}

func uploadReferenceImage(t *testing.T, d *Device, im beamref.Image, bits int) *Texture {
	t.Helper()
	src := texture(t, d, im.Width, im.Height, 32)
	fill(t, src, func(x, y int) [3]float32 {
		p := im.Pixels[y*im.Width+x]
		return [3]float32{float32(p[0]), float32(p[1]), float32(p[2])}
	})
	if bits == 32 {
		return src
	}
	out := texture(t, d, im.Width, im.Height, bits)
	if err := d.LookGain(out, src, 0, 0, 1, false); err != nil {
		t.Fatal(err)
	}
	return out
}

func compareReferenceImage(t *testing.T, dst *Texture, want beamref.Image, tolerance float64) {
	t.Helper()
	got, err := dst.Readback()
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range want.Pixels {
		for c, v := range p {
			if math.Abs(float64(got[i*4+c])-v) > tolerance {
				t.Fatalf("pixel (%d,%d) channel %d: GPU %.12g CPU %.12g (tolerance %g)", i%want.Width, i/want.Width, c, got[i*4+c], v, tolerance)
			}
		}
		if got[i*4+3] != 1 {
			t.Fatalf("pixel %d: alpha %g", i, got[i*4+3])
		}
	}
}

func TestDiffusionIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	// Whole and partial downsample blocks, single low-res texels, rectangular
	// images and both edges. Every weight spans the allowed config [0,.5].
	for _, size := range [][2]int{{8, 8}, {16, 24}, {19, 17}, {35, 9}} {
		w, h := size[0], size[1]
		im := referenceImage(w, h, false)
		scratch := uploadReferenceImage(t, d, im, 32)
		field := texture(t, d, w, h, 32)
		lw, lh := (w+7)/8, (h+7)/8
		low0, low1, low2 := texture(t, d, lw, lh, 32), texture(t, d, lw, lh, 32), texture(t, d, lw, lh, 32)
		for _, sigma := range []float64{.1, .7, 2.3, 8} {
			for _, weight := range []float64{.0001, .01, .05, .1, .25, .5} {
				t.Run(fmt.Sprintf("%dx%d/sigma%g/weight%g", w, h, sigma, weight), func(t *testing.T) {
					if err := d.ApplyGlass(field, scratch, nil, low0, low1, low2, Glass{Diffusion: weight, DiffusionSigma: sigma}); err != nil {
						t.Fatal(err)
					}
					// 32-bit GPU accumulation/interpolation vs float64 integration.
					compareReferenceImage(t, field, beamref.Diffusion(im, weight, sigma, look.Downsample), 8e-6)
				})
			}
		}
	}
}

func TestDiffusionOffEqualsAbsent(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	for _, bits := range []int{16, 32} {
		for _, size := range [][2]int{{8, 8}, {19, 17}, {35, 9}} {
			im := referenceImage(size[0], size[1], false)
			// The absent graph is simply the untouched field. With diffusion
			// off ApplyGlass must leave that exact field and require no scratch.
			field := uploadReferenceImage(t, d, im, bits)
			absent, err := field.Readback()
			if err != nil {
				t.Fatal(err)
			}
			if err := d.ApplyGlass(field, nil, nil, nil, nil, nil, Glass{}); err != nil {
				t.Fatal(err)
			}
			off, err := field.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for i := range off {
				if math.Float32bits(off[i]) != math.Float32bits(absent[i]) {
					t.Fatalf("float%d %v off differs at component %d", bits, size, i)
				}
			}
			// Also execute the real composing shader at weight zero, comparing
			// to the absent graph, so an accidental nonidentity cannot hide
			// behind the host's early return. A distinct blur must be ignored.
			blur := texture(t, d, (im.Width+7)/8, (im.Height+7)/8, bits)
			blur.Clear(3, .75, .25, 1)
			out := texture(t, d, im.Width, im.Height, bits)
			if err := d.LookCompose(out, field, blur, 0); err != nil {
				t.Fatal(err)
			}
			zero, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for i := range zero {
				if math.Float32bits(zero[i]) != math.Float32bits(absent[i]) {
					t.Fatalf("float%d %v compose zero differs at component %d: %g vs %g", bits, size, i, zero[i], absent[i])
				}
			}
		}
	}
}

func TestAreaScaleIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	im := referenceImage(24, 19, true)
	src := uploadReferenceImage(t, d, im, 32)
	for _, size := range [][2]int{{24, 19}, {48, 38}, {37, 23}, {12, 7}, {5, 3}, {2, 2}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			out := texture(t, d, size[0], size[1], 32)
			if err := d.ScaleEncoded(out, src); err != nil {
				t.Fatal(err)
			}
			compareReferenceImage(t, out, beamref.AreaScalePQ(im, size[0], size[1]), 2e-5)
		})
	}
}

// Every contributing texel must be included, also beyond the former 16-tap
// cap. Exercise both axes, partial footprints, and differently phased detail.
func TestAreaScaleLargeReductionReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	for _, shape := range [][4]int{{32, 1, 1, 1}, {1, 32, 1, 1}, {65, 33, 2, 1}, {33, 65, 1, 2}, {97, 71, 3, 2}} {
		t.Run(fmt.Sprint(shape), func(t *testing.T) {
			w, h := shape[0], shape[1]
			im := beamref.Image{Width: w, Height: h, Pixels: make([]beamref.RGB, w*h)}
			lit := float64(float32(budget.PQEncode(200)))
			for y := range h {
				for x := range w {
					im.Pixels[y*w+x] = beamref.RGB{float64(x%2) * lit, float64(y%2) * lit, float64((x+y)%2) * lit}
				}
			}
			src := uploadReferenceImage(t, d, im, 32)
			out := texture(t, d, shape[2], shape[3], 32)
			if err := d.ScaleEncoded(out, src); err != nil {
				t.Fatal(err)
			}
			compareReferenceImage(t, out, beamref.AreaScalePQ(im, shape[2], shape[3]), 2e-5)
		})
	}
}

// Float reciprocal geometry previously shifted an exact footprint boundary
// into a bright neighbour, leaking ~.00018/.00036 nits into this black channel.
// Rational integer boundaries must keep both footprints completely black.
func TestAreaScaleBlackBoundaries(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	im := referenceImage(24, 19, true)
	src := uploadReferenceImage(t, d, im, 32)
	for _, size := range [][2]int{{24, 19}, {48, 38}} {
		out := texture(t, d, size[0], size[1], 32)
		if err := d.ScaleEncoded(out, src); err != nil {
			t.Fatal(err)
		}
		got, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		want := beamref.AreaScalePQ(im, size[0], size[1])
		x := 19 * size[0] / im.Width
		if want.Pixels[x][1] != 0 || budget.PQDecode(float64(got[x*4+1])) != 0 {
			t.Fatalf("%v: black footprint acquired light: code %g", size, got[x*4+1])
		}
	}
}
