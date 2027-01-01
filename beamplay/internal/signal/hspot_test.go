package signal

import (
	"math"
	"testing"
)

// the auto horizontal spot follows the vertical spot's brightness-
// dependent width, so it is round at every brightness; it keeps each texel's
// light (energy) whatever its width; a flat field stays flat; and with no
// bloom it is the plain normalised Gaussian (the old pre-pass).
func TestHSpotRoundEnergyFlat(t *testing.T) {
	const sw, sd, pitch = .42, .30, 4.5
	// Panel-wide native picture (tube_samples 0): one texel per panel pixel,
	// so the horizontal spot is resolved and its width can be measured.
	hw := sw * pitch // white sigma in panel px (auto: beamSigma x pitch)
	const n = 96
	moments := func(c float64) (sum, sigma float64) {
		src := make([]float64, n)
		src[n/2] = c
		out := HSpotRow(src, n, hw, sw, sd)
		m1, m2 := 0.0, 0.0
		for x, v := range out {
			sum += v
			m1 += v * float64(x)
		}
		m1 /= sum
		for x, v := range out {
			m2 += v * (float64(x) - m1) * (float64(x) - m1)
		}
		return sum, math.Sqrt(m2 / sum)
	}
	vertical := func(c float64) float64 { // the vertical spot's light profile over rows
		sum, m2 := 0.0, 0.0
		for row := -40; row < 40; row++ {
			lo := float64(row) / pitch
			hi := lo + 1/pitch
			v := SpotLight(c, lo, hi, 0, pitch, sw, sd)
			mid := (float64(row) + .5)
			sum += v
			m2 += v * mid * mid
		}
		// Area integration over a row adds a box's 1/12 px^2.
		return math.Sqrt(m2/sum - 1./12)
	}
	for _, c := range []float64{.02, .1, .3, .6, 1} {
		sum, h := moments(c)
		if math.Abs(sum/c-1) > 1e-6 {
			t.Fatalf("c=%g: light %g, want %g", c, sum, c)
		}
		v := vertical(c)
		if math.Abs(h/v-1) > .01 {
			t.Fatalf("c=%g: horizontal sigma %.4f px, vertical %.4f px (not round)", c, h, v)
		}
		if want := HSpotSigma(c, hw, sw, sd); math.Abs(want/(SpotSigma(c, sw, sd)*pitch)-1) > 1e-12 {
			t.Fatalf("c=%g: HSpotSigma %g", c, want)
		}
	}
	if _, dark := moments(.02); dark > .8*hw {
		t.Fatalf("dark spot %g px not narrower than white %g", dark, hw)
	}
	// Energy at a 4x resampling (720 samples to a 2880 px picture), where
	// the spot is under half a texel: every texel's light is the same
	// whatever its width.
	src := make([]float64, 32)
	src[15], src[16], src[17] = .03, 1, .4
	out := HSpotRow(src, 128, sw*pitch*720/2880, sw, sd)
	total := 0.0
	for _, v := range out {
		total += v
	}
	if math.Abs(total/4-(1.43)) > 1e-9 {
		t.Fatalf("4x resample light %g, want %g", total/4, 1.43)
	}
	// Flat fields stay flat at every level and ratio.
	for _, c := range []float64{0, .05, .5, 1, 1.5} {
		for _, w := range []int{32, 128, 77} {
			src := make([]float64, 32)
			for i := range src {
				src[i] = c
			}
			for x, v := range HSpotRow(src, w, .5, sw, sd) {
				if math.Abs(v-c) > 1e-12 {
					t.Fatalf("flat %g at width %d: x=%d got %g", c, w, x, v)
				}
			}
		}
	}
	// No bloom: the old normalised Gaussian.
	src = []float64{0, .2, .9, .1, .5, .5, 1, 0, .3}
	got := HSpotRow(src, 36, 1.3, .32, .32)
	for x := range got {
		centre := (float64(x)+.5)*float64(len(src))/36 - .5
		r := int(math.Ceil(2.5 * 1.3))
		sum, ws := 0.0, 0.0
		for k := -r; k <= r+1; k++ {
			tx := int(math.Floor(centre)) + k
			d := (float64(tx) - centre) / 1.3
			w := math.Exp(-.5 * d * d)
			sum += src[min(max(tx, 0), len(src)-1)] * w
			ws += w
		}
		if math.Abs(got[x]-sum/ws) > 1e-12 {
			t.Fatalf("fixed spot x=%d got %g want %g", x, got[x], sum/ws)
		}
	}
}
