package beamref

import (
	"math"
	"testing"
)

func TestExposureGain(t *testing.T) {
	for _, tc := range []struct {
		in   RGB
		gain float64
		want RGB
	}{
		{RGB{.2, .1, -.1}, 2, RGB{.4, .2, -.2}},
		{RGB{.8, .4, 0}, 2, RGB{1, .5, 0}},
		{RGB{2, 1, .5}, 2, RGB{2, 1, .5}},
		{RGB{2, 1, .5}, .5, RGB{1, .5, .25}},
		{RGB{}, 2, RGB{}},
	} {
		if got := ExposureGain(tc.in, tc.gain); got != tc.want {
			t.Errorf("%v x %g: got %v want %v", tc.in, tc.gain, got, tc.want)
		}
	}
}

func TestSampledLuma(t *testing.T) {
	// Bilinear reconstruction of a linear ramp has its exact midpoint mean,
	// including fractional cells and a source region with an offset.
	const w, h = 39, 23
	im := Image{Width: w, Height: h, Pixels: make([]RGB, w*h)}
	for y := range h {
		for x := range w {
			im.Pixels[y*w+x] = RGB{float64(x), float64(y), -1}
		}
	}
	got := SampledLuma(im, 2, 3, 33, 17, 16)
	for y := range 16 {
		for x := range 16 {
			want := .2627*(2+(float64(x)+.5)*33/16-.5) + .6780*(3+(float64(y)+.5)*17/16-.5)
			if math.Abs(got[y*16+x]-want) > 1e-12 {
				t.Fatalf("cell %d,%d got %g want %g", x, y, got[y*16+x], want)
			}
		}
	}
	// Clip after reconstruction: an alternating -1/+1 red signal sampled at
	// each pair's centre has zero luma, rather than the clipped pixels' mean.
	for i := range im.Pixels {
		im.Pixels[i] = RGB{float64(2*(i%w%2) - 1), 0, 0}
	}
	for _, v := range SampledLuma(im, 0, 0, 32, 16, 16) {
		if v != 0 {
			t.Fatalf("clipped before interpolation: %g", v)
		}
	}
}
