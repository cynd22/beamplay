package signal

import (
	"math"
	"slices"
	"testing"
)

func TestEmitterTransmissionMatchesShiftedWhiteProfiles(t *testing.T) {
	white := slices.Repeat([]float64{1}, 160)
	weights := [3]float64{.2627, .6780, .0593}
	checked, maxDelta := 0, 0.0
	for _, geom := range []struct {
		pitch  float64
		period int
	}{{1, 1}, {3, 3}, {3.75, 15}, {4.5, 9}, {5, 5}} {
		for _, sigma := range []float64{.12, .32, .4, .5} {
			for _, offsets := range [][3]float32{{.18, -.18, .18}, {-.5, .5, .125}, {0, 0, 0}} {
				sum := 0.0
				for row := range geom.period {
					for ch, offset := range offsets {
						sum += weights[ch] * EmitterLineLight(white, float64(row+2*geom.period), float64(offset), geom.pitch, sigma, sigma)
					}
				}
				want := sum / float64(geom.period)
				got := EmitterTransmission(geom.pitch, sigma, offsets, weights)
				if !(got > 0 && got <= 1) || math.Abs(got-want) > 1e-10 {
					t.Fatalf("pitch %g sigma %g offsets %v: transmission %.12g, integrated %.12g", geom.pitch, sigma, offsets, got, want)
				}
				if offsets == ([3]float32{}) && got != Transmission(geom.pitch, sigma) {
					t.Fatalf("zero offsets changed legacy transmission")
				}
				maxDelta = max(maxDelta, math.Abs(got-Transmission(geom.pitch, sigma)))
				checked++
			}
		}
	}
	t.Logf("%d sampled white profiles, largest absolute shift in transmission %.6f", checked, maxDelta)
}
