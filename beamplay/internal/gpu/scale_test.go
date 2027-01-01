package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// The windowed still: a PQ-encoded scanline pattern (lit rows at 200 nits,
// dark rows black) area-resampled into a smaller window keeps its mean
// light (100 nits), which a code-space average would darken to ~10 nits.
// Flat stays flat, at integer and non-integer ratios, down and up.
func TestScaleEncodedKeepsMeanLight(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const sw, sh = 24, 24
	src := texture(t, d, sw, sh, 32)
	lit := float32(budget.PQEncode(200))
	fill(t, src, func(x, y int) [3]float32 {
		if y%2 == 0 {
			return [3]float32{lit, lit, lit}
		}
		return [3]float32{}
	})
	for _, size := range [][2]int{{8, 8}, {5, 7}, {12, 6}} {
		out := texture(t, d, size[0], size[1], 32)
		if err := d.ScaleEncoded(out, src); err != nil {
			t.Fatal(err)
		}
		px, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		var mean float64
		for i := 0; i < len(px); i += 4 {
			mean += budget.PQDecode(float64(px[i]))
		}
		mean /= float64(len(px) / 4)
		if math.Abs(mean-100) > 2 {
			t.Fatalf("%dx%d: mean %.2f nits, want 100", size[0], size[1], mean)
		}
	}
	flat := float32(budget.PQEncode(80))
	fill(t, src, func(int, int) [3]float32 { return [3]float32{flat, flat, flat} })
	for _, size := range [][2]int{{7, 5}, {48, 40}} {
		out := texture(t, d, size[0], size[1], 32)
		if err := d.ScaleEncoded(out, src); err != nil {
			t.Fatal(err)
		}
		px, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(px); i += 4 {
			if math.Abs(float64(px[i]-flat)) > 1e-3 {
				t.Fatalf("%dx%d: flat %g became %g", size[0], size[1], flat, px[i])
			}
		}
	}
}
