package beamref

import (
	"beamplay/internal/budget"
	"math"
	"testing"
)

func TestImageReferencesAnalyticCases(t *testing.T) {
	field := Image{Width: 9, Height: 17, Pixels: make([]RGB, 9*17)}
	for i := range field.Pixels {
		field.Pixels[i] = RGB{.125, .5, 2}
	}
	for _, weight := range []float64{0, .05, .5} {
		for _, sigma := range []float64{.1, 1, 3} {
			for _, p := range Diffusion(field, weight, sigma, 8).Pixels {
				for c, want := range field.Pixels[0] {
					if math.Abs(p[c]-want) > 1e-13 {
						t.Fatalf("flat diffusion %g sigma %g: %v", weight, sigma, p)
					}
				}
			}
		}
	}
	// A source with equal areas of 0 and 200 nits has 100 nits mean,
	// regardless of where the fractional target boundary falls.
	strip := Image{Width: 18, Height: 1, Pixels: make([]RGB, 18)}
	for i := range strip.Pixels {
		if i%2 == 1 {
			strip.Pixels[i] = RGB{budget.PQEncode(200), budget.PQEncode(200), budget.PQEncode(200)}
		}
	}
	for _, width := range []int{1, 3, 7, 36} {
		mean := 0.0
		for _, p := range AreaScalePQ(strip, width, 1).Pixels {
			mean += budget.PQDecode(p[0]) / float64(width)
		}
		if math.Abs(mean-100) > 1e-9 {
			t.Fatalf("width %d: mean %g, want 100", width, mean)
		}
	}
}
