// GPU half of the beam-correctness probe (offscreen; no window). Compiled
// into package gpu through the overlay in run.sh. It drives the production
// beam shader through a 3-field history over 16 tube cycles (40 panel
// refreshes at fph 5/2), rotating the history exactly as renderLoop.rotate
// does, and checks every row's linear light against beamref, the model the
// CPU probe uses. So the CPU probe's numbers are the shader's numbers.
package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

func TestProbeGPUBeamMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 2, 2160
	r := clock.New(5, 2)
	fph := r.Float64()
	// One field per tube cycle; film frames repeat 4x, but use a changing
	// value per cycle too, to catch any mix-up of history ages.
	fieldVal := func(j int, base float64) float64 {
		if j < 0 {
			j = 0
		}
		return base * (1 + .1*float64(j%3))
	}
	for _, tau := range []float32{0, .25} {
		for _, base := range []float64{.02, .18, .7, .95} {
			tex := map[int]*Texture{}
			get := func(j int) *Texture {
				if j < 0 {
					j = 0
				}
				if x, ok := tex[j]; ok {
					return x
				}
				x := texture(t, d, w, h, 32)
				v := float32(fieldVal(j, base))
				x.Clear(v, v*.5, v*.1, 1)
				tex[j] = x
				return x
			}
			out := texture(t, d, w, h, 32)
			maxDiff, sum := 0.0, 0.0
			for n := uint64(0); n < 40; n++ {
				k, _ := clock.Cycle(n, r)
				kk := int(k)
				ph := clock.Phase(n, r)
				p := RefreshParameters{FPH: float32(fph), Gain: 1, Beam: true, Phase: float32(ph), PhosphorDecay: tau}
				if err := d.Refresh(out, get(kk), get(kk-1), get(kk-2), p); err != nil {
					t.Fatal(err)
				}
				px, err := out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for y := 0; y < h; y++ {
					var hist beamref.History
					for age := 0; age < 3; age++ {
						v := fieldVal(kk-age, base)
						hist[age] = beamref.RGB{v, v * .5, v * .1}
					}
					want := beamref.EmitPhosphor(hist, ph, (float64(y)+.5)/h, fph, 1, float64(tau))
					for ch := 0; ch < 3; ch++ {
						got := float64(px[(y*w)*4+ch])
						sum += got
						maxDiff = math.Max(maxDiff, math.Abs(got-want[ch]))
					}
				}
			}
			fmt.Printf("GPU vs beamref: decay %.2f base %.2f: 40 refreshes x %d rows x 3 ch, max |GPU-CPU| = %.2e slot\n", tau, base, h, maxDiff)
			if maxDiff > 1e-5 {
				t.Errorf("GPU and CPU reference differ by %g", maxDiff)
			}
		}
	}
}
