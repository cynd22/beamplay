package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

// Across 26 hours and the 32-bit refresh boundary, accumulated media time
// must stay within 1 ms of the exact rational cadence.
func TestHardwareClock26Hours(t *testing.T) {
	// This synchronous numerical simulation has no ownership or communication.
	testenv.SkipNumericRace(t)
	for _, rate := range []media.Rate{{Num: 24000, Den: 1001}, {Num: 30, Den: 1}} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			c := config.Default()
			c.NominalHz = 240
			fph, flashes := clock.New(5, 2), 4
			if rate.Num == 30 {
				fph = clock.New(2001, 1000)
			}
			l := renderLoop{r: &NativeRenderer{Config: c}, p: &pictureState{}, loaded: true, started: true,
				meta: media.Metadata{FrameRate: rate}, plan: clock.PlanResult{Beam: true, Flashes: flashes}, fph: fph,
				lastMSC: 1<<32 - 10}
			const refreshes = 26 * 3600 * 240
			var position float64
			s := Snapshot{MeasuredHz: 239.998}
			for i := uint64(1); i <= refreshes; i++ {
				s.ElapsedSeconds = float64(i) / s.MeasuredHz
				_, position, _ = l.advance(&s, (1<<32-10)+i, 0)
			}
			want := float64(refreshes) * float64(fph.Den) * float64(rate.Den) / (float64(fph.Num) * float64(rate.Num) * float64(flashes))
			t.Logf("26h: position %.9fs, exact rational %.9fs, accumulated error %.3fms", position, want, (position-want)*1000)
			if math.Abs(position-want) > .001 {
				t.Fatalf("integrated clock lost more than 1 ms: got %.9f want %.9f", position, want)
			}
		})
	}
}
