package gpu

import (
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// Brightness-dependent spot: GPU matches the CPU reference (signal.SpotLight)
// per channel, light per line is c x white's (tone kept), and no row exceeds
// the white peak.
func TestOffscreenScanlineSpotMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const lines, w, h = 8, 4, 36
	pitch := float32(4.5)
	src := texture(t, d, w, lines, 32)
	vals := []float32{0, .05, .2, .5, .8, 1, .3, .9}
	pix := make([]float32, w*lines*4)
	for l := 0; l < lines; l++ {
		for x := 0; x < w; x++ {
			v := vals[l]
			pix[(l*w+x)*4+0], pix[(l*w+x)*4+1], pix[(l*w+x)*4+2], pix[(l*w+x)*4+3] = v, v*v, 1-v, 1
		}
	}
	if err := src.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	out := texture(t, d, w, h, 32)
	const sw, sd = .45, .2
	if err := d.ScanlineSpot(out, src, 0, 0, w, pitch, sw, sd, 0, [4]float32{}); err != nil {
		t.Fatal(err)
	}
	got, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < h; y++ {
		lo := float64(y) / float64(pitch)
		hi := lo + 1/float64(pitch)
		mid := (lo + hi) / 2
		line := int(math.Floor(mid))
		other := line + 1
		if mid < float64(line)+.5 {
			other = line - 1
		}
		for ch := 0; ch < 3; ch++ {
			want := 0.0
			for _, l := range []int{line, other, 2*line - other} {
				if l < 0 || l >= lines {
					continue
				}
				c := float64(pix[(l*w)*4+ch])
				want += signal.SpotLight(c, lo, hi, float64(l)+.5, float64(pitch), sw, sd)
			}
			if g := float64(got[(y*w+1)*4+ch]); math.Abs(g-want) > 2e-4 {
				t.Fatalf("row %d ch %d got %g want %g", y, ch, g, want)
			}
		}
	}
	// Energy: a line's light summed over its rows is c x white's.
	for _, c := range []float64{.05, .3, .7} {
		sum, white := 0.0, 0.0
		for row := -20; row < 30; row++ {
			lo := float64(row) / 4.5
			hi := lo + 1/4.5
			sum += signal.SpotLight(c, lo, hi, .5, 4.5, sw, sd)
			white += signal.SpotLight(1, lo, hi, .5, 4.5, sw, sd)
		}
		if math.Abs(sum/white-c) > 1e-3 {
			t.Fatalf("c=%g energy ratio %g", c, sum/white)
		}
	}
}

// The horizontal beam is a normalised blur: flat fields stay flat, a single
// bright column spreads but keeps its total light.
func TestOffscreenBlurHorizontal(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 32, 2
	src := texture(t, d, w, h, 32)
	pix := make([]float32, w*h*4)
	for i := range pix {
		pix[i] = .5
	}
	for y := 0; y < h; y++ {
		pix[(y*w+16)*4+0] = 3 // one bright red column on mid grey
	}
	if err := src.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	out := texture(t, d, w, h, 32)
	if err := d.BlurHorizontal(out, src, 2); err != nil {
		t.Fatal(err)
	}
	got, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(got[1])-.5) > 1e-4 || math.Abs(float64(got[(8)*4+1])-.5) > 1e-4 {
		t.Fatalf("flat green changed: %g %g", got[1], got[(8)*4+1])
	}
	total := 0.0
	for x := 0; x < w; x++ {
		total += float64(got[x*4]) - .5
	}
	if math.Abs(total-2.5) > 1e-3 || got[16*4] >= 3 || got[15*4] <= .5 {
		t.Fatalf("red column energy %g peak %g neighbour %g", total, got[16*4], got[15*4])
	}
}

// the brightness-dependent horizontal spot matches its CPU reference
// (signal.HSpotRow) per channel at 2x and 4x resampling (1x puts every
// output exactly on a texel, where float rounding picks either window; the reference's
// own test covers energy and roundness), and with sigmaDark = sigmaWhite
// it is BlurHorizontal exactly.
func TestOffscreenBlurHorizontalSpotMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 24, 2
	const sw, sd = .42, .30
	vals := []float32{0, .02, .1, 1, .05, .5, .5, .9, 0, 0, .3, 1, 1, 1, .01, .7, 0, .2, .6, .02, 0, 1, .4, .1}
	pix := make([]float32, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := vals[(x+5*y)%w]
			pix[(y*w+x)*4+0], pix[(y*w+x)*4+1], pix[(y*w+x)*4+2], pix[(y*w+x)*4+3] = v, v*v, 1-v, 1
		}
	}
	src := texture(t, d, w, h, 32)
	if err := src.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		width int
		sigma float32
	}{{2 * w, 1.89}, {4 * w, .4725}} {
		out := texture(t, d, tc.width, h, 32)
		if err := d.BlurHorizontalSpot(out, src, tc.sigma, sw, sd); err != nil {
			t.Fatal(err)
		}
		got, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < h; y++ {
			for ch := 0; ch < 3; ch++ {
				row := make([]float64, w)
				for x := range row {
					row[x] = float64(pix[(y*w+x)*4+ch])
				}
				want := signal.HSpotRow(row, tc.width, float64(tc.sigma), sw, sd)
				for x := range want {
					if g := float64(got[(y*tc.width+x)*4+ch]); math.Abs(g-want[x]) > 2e-5 {
						t.Fatalf("width %d row %d ch %d x %d: got %g want %g", tc.width, y, ch, x, g, want[x])
					}
				}
			}
		}
		fixed, plain := texture(t, d, tc.width, h, 32), texture(t, d, tc.width, h, 32)
		if err := d.BlurHorizontalSpot(fixed, src, tc.sigma, sw, sw); err != nil {
			t.Fatal(err)
		}
		if err := d.BlurHorizontal(plain, src, tc.sigma); err != nil {
			t.Fatal(err)
		}
		a, _ := fixed.Readback()
		b, _ := plain.Readback()
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("width %d: fixed spot %g differs from BlurHorizontal %g at %d", tc.width, a[i], b[i], i)
			}
		}
	}
}

// A positive subpixel width must approach nearest sampling without 0/0.
func TestOffscreenNarrowHorizontalBeamPreservesFlatGrey(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	src := texture(t, d, 720, 1, 32)
	out := texture(t, d, 3840, 1, 32)
	src.Clear(.5, .5, .5, 1)
	for _, sigma := range []float32{.01, 1e-16, 1e-30} {
		if err := d.BlurHorizontal(out, src, sigma); err != nil {
			t.Fatal(err)
		}
		pixels, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for x := range 3840 {
			for ch := range 3 {
				v := float64(pixels[x*4+ch])
				if math.IsNaN(v) || math.Abs(v-.5) > 1e-5 {
					t.Fatalf("sigma=%g column=%d channel=%d got %g want .5", sigma, x, ch, v)
				}
			}
		}
	}
}
