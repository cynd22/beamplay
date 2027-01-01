package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"math"
	"math/rand"
	"testing"
	"time"
)

// References describe sampled light and hue-preserving gain independently of
// the shader's float32 loops. Most luma cells agree within 1e-5. The sharp
// 1100-texel fractional case permits 2.5e-4 (measured maximum 1.88e-4),
// consistent with texture interpolation precision. Gain uses 1e-5. This does
// not bound the temporal controller's final exposure error.
func TestDeflickerPassesIndependentReference(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const gridSize = look.DeflickerGrid
	for _, size := range [][2]int{{35, 29}, {74, 67}, {1100, 25}} {
		im := referenceImage(size[0], size[1], false)
		for i := range im.Pixels {
			// Include undershoot: channels are clipped after interpolation.
			im.Pixels[i][0] = float64(float32(im.Pixels[i][0] - .3))
		}
		src := uploadReferenceImage(t, d, im, 32)
		grid := texture(t, d, gridSize, gridSize, 32)
		for _, inset := range []int{0, 3} {
			w, h := im.Width-2*inset, im.Height-2*inset
			if err := d.LookMean(grid, src, inset, inset, w, h); err != nil {
				t.Fatal(err)
			}
			got, err := grid.Readback()
			if err != nil {
				t.Fatal(err)
			}
			want := beamref.SampledLuma(im, inset, inset, w, h, gridSize)
			tolerance := 1e-5
			if size[0] == 1100 && inset == 3 {
				tolerance = 2.5e-4
			}
			maxError := 0.0
			for i, v := range want {
				maxError = max(maxError, math.Abs(float64(got[i*4])-v))
				if math.Abs(float64(got[i*4])-v) > tolerance || got[i*4+1] != 0 || got[i*4+2] != 0 || got[i*4+3] != 1 {
					t.Fatalf("mean %v inset %d cell %d: GPU %v CPU %g", size, inset, i, got[i*4:][:4], v)
				}
			}
			t.Logf("mean %v inset %d: max absolute luma error %.9g", size, inset, maxError)
		}
		for _, gain := range []float64{.1, .9, 1, 1.03, look.DeflickerMaxGain, 2} {
			out := texture(t, d, im.Width+4, im.Height+3, 32)
			if err := d.LookGain(out, src, 2, 1, gain, true); err != nil {
				t.Fatal(err)
			}
			want := beamref.Image{Width: out.Width, Height: out.Height, Pixels: make([]beamref.RGB, out.Width*out.Height)}
			for y := range im.Height {
				for x := range im.Width {
					want.Pixels[(y+1)*out.Width+x+2] = beamref.ExposureGain(im.Pixels[y*im.Width+x], float64(float32(gain)))
				}
			}
			compareReferenceImage(t, out, want, 1e-5)
		}
	}
}

// waitReadback polls r the way the picture worker does: completion marks
// waited on outside the GPU-object lock.
func waitReadback(t *testing.T, d *Device, r *Readback, out []float32) {
	t.Helper()
	for range 1000 {
		ok, err := r.Poll(out)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if err := d.IdleMark(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.IdleWait(5 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("readback never completed")
}

// LookMean's cells are the mean BT.2020 luma of their part of the region
// (each cell a different grey, black outside the region), read back
// asynchronously.
func TestDeflickerMeanCells(t *testing.T) {
	d := device(t)
	const n = look.DeflickerGrid
	// A 720 x 480 picture inside a 760 x 500 image (bars at 20, 10).
	src := texture(t, d, 760, 500, 32)
	const left, top, w, h = 20, 10, 720, 480
	cell := func(x, y int) float32 { return float32(1+(x*7+y*3)%17) / 20 }
	fill(t, src, func(x, y int) [3]float32 {
		if x < left || y < top || x >= left+w || y >= top+h {
			return [3]float32{}
		}
		v := cell((x-left)*n/w, (y-top)*n/h)
		return [3]float32{v, v * .5, v * 2} // luma = v x (0.2627 + 0.339 + 0.1186)
	})
	grid := texture(t, d, n, n, 32)
	rb, err := d.NewReadback(grid)
	if err != nil {
		t.Fatal(err)
	}
	defer rb.Close()
	out := make([]float32, n*n*4)
	if ok, err := rb.Poll(out); ok || err == nil {
		t.Fatalf("poll before start: %t %v", ok, err)
	}
	for range 2 { // twice: a readback is reusable
		if err := d.LookMean(grid, src, left, top, w, h); err != nil {
			t.Fatal(err)
		}
		if err := rb.Start(); err != nil {
			t.Fatal(err)
		}
		if err := rb.Start(); err == nil {
			t.Fatal("second start while pending")
		}
		waitReadback(t, d, rb, out)
		const y = .2627 + .6780*.5 + .0593*2
		for j := range n {
			for i := range n {
				if got, want := float64(out[(j*n+i)*4]), float64(cell(i, j))*y; math.Abs(got-want) > 1e-5 {
					t.Fatalf("cell %d,%d mean %g, want %g", i, j, got, want)
				}
			}
		}
	}
	if err := d.LookMean(grid, src, 0, 0, 761, 500); err == nil {
		t.Fatal("region outside the source accepted")
	}
}

// The ceiling proof: LookGain at a gain above 1 lifts pixels below video
// white by at most the gain, but never any pixel's max(rgb) past max(its
// own, 1), and keeps its hue, so the scanline, beam and budget passes after
// it, and the 0.95 x peak ceiling, see no value above what the picture
// already had or video white. Below 1 it is a plain scale, and at exactly 1
// it is bit-identical. Without fill the target outside src is untouched;
// with fill it is black.
func TestDeflickerGainNeverPassesWhite(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 48
	rng := rand.New(rand.NewSource(3))
	src := texture(t, d, w, h, 32)
	vals := make([][3]float32, w*h)
	for i := range vals {
		switch i % 4 {
		case 0: // anything up to 1.3 (spline overshoot, HDR-ish highlights)
			vals[i] = [3]float32{rng.Float32() * 1.3, rng.Float32() * 1.3, rng.Float32() * 1.3}
		case 1: // video white and saturated near-white colours
			vals[i] = [3]float32{1, rng.Float32(), rng.Float32() * .2}
		case 2: // just under white
			v := .92 + .08*rng.Float32()
			vals[i] = [3]float32{v, v * rng.Float32(), v}
		default: // darks
			vals[i] = [3]float32{rng.Float32() * .1, rng.Float32() * .1, 0}
		}
	}
	fill(t, src, func(x, y int) [3]float32 { return vals[y*w+x] })
	in, err := src.Readback()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		gain float64
		fill bool
	}{{look.DeflickerMaxGain, false}, {1.03, true}, {1, false}, {1, true}, {.97, false}, {1 / look.DeflickerMaxGain, true}} {
		gain := tc.gain
		// The target is bigger: the gain writes at an offset, over garbage.
		const dw, dh = w + 5, h + 4
		dst := texture(t, d, dw, dh, 32)
		dst.Clear(5, 6, 7, 1)
		if err := d.LookGain(dst, src, 3, 2, gain, tc.fill); err != nil {
			t.Fatal(err)
		}
		out, err := dst.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for y := range dh {
			for x := range dw {
				if x >= 3 && x < 3+w && y >= 2 && y < 2+h {
					continue
				}
				b, want := out[(y*dw+x)*4:][:3], [3]float32{5, 6, 7}
				if tc.fill {
					want = [3]float32{}
				}
				if b[0] != want[0] || b[1] != want[1] || b[2] != want[2] {
					t.Fatalf("gain %g fill %t: outside src (%d,%d) = %v, want %v", gain, tc.fill, x, y, b, want)
				}
			}
		}
		for y := range h {
			for x := range w {
				a, b := in[(y*w+x)*4:][:3], out[((y+2)*dw+x+3)*4:][:3]
				m := max(a[0], a[1], a[2])
				mo := max(b[0], b[1], b[2])
				if gain == 1 {
					if a[0] != b[0] || a[1] != b[1] || a[2] != b[2] {
						t.Fatalf("gain 1 not bit-identical at %d,%d: %v -> %v", x, y, a, b)
					}
					continue
				}
				if gain > 1 && mo > max(m, 1) {
					t.Fatalf("gain %g lifted %v to %v, past max(own, white)", gain, a, b)
				}
				// One factor for all three channels (hue kept), never above gain.
				k := float64(mo) / math.Max(float64(m), 1e-30)
				for c := range 3 {
					if math.Abs(float64(b[c])-k*float64(a[c])) > 1e-6 || k > gain*(1+1e-6) || (gain < 1 && math.Abs(k-gain) > 1e-6) {
						t.Fatalf("gain %g: %v -> %v (factor %g)", gain, a, b, k)
					}
				}
				// Where white leaves room, the full gain is applied.
				if gain > 1 && float64(m)*gain <= 1 && m > 0 && math.Abs(k-gain) > 1e-6 {
					t.Fatalf("gain %g: %v got factor %g", gain, a, k)
				}
			}
		}
	}
}
