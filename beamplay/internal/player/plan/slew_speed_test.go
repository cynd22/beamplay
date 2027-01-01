package plan

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"math"
	"testing"
)

// BUILD_SPEC 4.6 bounds fixed-rate playback speed to +/-0.5%. The
// composed player plan must keep that bound after adding seam slew.
func TestSlewPreservesPlaybackSpeedBound(t *testing.T) {
	for _, tc := range []struct {
		name string
		rate Rate
		slew float64
	}{
		{"default_slew_odd_rate_with_120Hz_target", Rate{3014, 100}, .001},
		{"accepted_slew_normal_rate", Rate{30, 1}, .1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
			c.FPHSlew, c.CRTHz = tc.slew, 120
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			meta := Metadata{Width: 720, Height: 480, FrameRate: tc.rate, SAR: Rate{1, 1}}
			v, err := BuildVariant(c, meta, 3840, 2160)
			if err != nil {
				t.Fatal(err)
			}
			if !v.Plan.Beam || v.FPH != clock.New(2, 1) {
				t.Fatalf("expected qualified unslewed cadence: %+v", v)
			}
			if v.Plan.Beam && math.Abs(v.Plan.Speed-1) > clock.SpeedTolerance {
				t.Fatalf("accepted beam plan exceeds +/-0.5%% after slew: speed=%.12f error=%.6f%% fph=%s", v.Plan.Speed, 100*(v.Plan.Speed-1), v.FPH)
			}
		})
	}
}
