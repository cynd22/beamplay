package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"fmt"
	"math"
	"testing"
)

// When hardware timing is unavailable, ordinary beam-off playback remains
// usable. The media clock must still agree with the speed handed to audio.
func TestFallbackClockAgreesWithAudioSpeed(t *testing.T) {
	for _, wallSeconds := range []float64{60, 3600, 86400} {
		t.Run(fmt.Sprintf("%.0fs", wallSeconds), func(t *testing.T) {
			c := config.Default()
			c.NominalHz = 240
			l := renderLoop{
				r: &NativeRenderer{Config: c}, p: &pictureState{},
				loaded: true, started: true,
				meta: media.Metadata{FrameRate: media.Rate{Num: 24000, Den: 1001}},
				plan: clock.PlanResult{Beam: true, Speed: 1.001, Flashes: 4},
				fph:  clock.New(5, 2),
			}
			_, before, _ := l.advance(&Snapshot{}, 0, 0)
			_, after, audioSpeed := l.advance(&Snapshot{ElapsedSeconds: wallSeconds}, 0, 0)
			want := wallSeconds * audioSpeed
			if math.Abs(after-before-want) > .000001 {
				t.Errorf("after %.0fs without MSC: video advanced %.6fs; advertised audio speed %.9f requires %.6fs (A/V drift %.3fs)",
					wallSeconds, after-before, audioSpeed, want, want-(after-before))
			}
		})
	}
}
