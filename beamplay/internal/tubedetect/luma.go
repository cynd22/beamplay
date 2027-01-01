package tubedetect

import (
	"errors"
	"math"
)

type Gray struct {
	Width, Height int
	Pixels        []float32
}

func (g Gray) Validate() error {
	if g.Width < 1 || g.Height < 1 || g.Width > 16384 || g.Height > 16384 || len(g.Pixels) != g.Width*g.Height {
		return errors.New("tubedetect: invalid luma geometry")
	}
	for _, x := range g.Pixels {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return errors.New("tubedetect: non-finite luma")
		}
	}
	return nil
}
func sinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// ResampleVertical uses antialiased Lanczos3 with center-aligned pixels. Width
// remains fixed: horizontal detail must not influence a tube-line estimate.
func ResampleVertical(g Gray, height int) (Gray, error) {
	if err := g.Validate(); err != nil {
		return Gray{}, err
	}
	if height < 1 || height > 16384 {
		return Gray{}, errors.New("tubedetect: invalid target height")
	}
	out := Gray{g.Width, height, make([]float32, g.Width*height)}
	ratio := float64(g.Height) / float64(height)
	scale := math.Max(1, ratio)
	weights := make([]float64, int(math.Ceil(6*scale))+3)
	accumulator := make([]float64, g.Width)
	for y := 0; y < height; y++ {
		center := (float64(y)+.5)*ratio - .5
		start, end := int(math.Ceil(center-3*scale)), int(math.Floor(center+3*scale))
		total := 0.0
		for sy := start; sy <= end; sy++ {
			x := (float64(sy) - center) / scale
			weight := sinc(x) * sinc(x/3)
			weights[sy-start] = weight
			total += weight
		}
		clear(accumulator)
		// Walk whole rows in order, avoiding a per-column jump between source
		// rows and avoiding a fresh kernel allocation for every output row.
		for sy := start; sy <= end; sy++ {
			clamped := max(0, min(g.Height-1, sy))
			source := g.Pixels[clamped*g.Width : (clamped+1)*g.Width]
			weight := weights[sy-start]
			for x, value := range source {
				accumulator[x] += float64(value) * weight
			}
		}
		target := out.Pixels[y*g.Width : (y+1)*g.Width]
		for x, value := range accumulator {
			target[x] = float32(value / total)
		}
	}
	return out, nil
}
func RoundTripPSNR(g Gray, lines int) (float64, error) {
	down, e := ResampleVertical(g, lines)
	if e != nil {
		return 0, e
	}
	back, e := ResampleVertical(down, g.Height)
	if e != nil {
		return 0, e
	}
	errorEnergy := 0.0
	for i, x := range g.Pixels {
		delta := float64(x - back.Pixels[i])
		errorEnergy += delta * delta
	}
	if errorEnergy == 0 {
		return math.Inf(1), nil
	}
	return 10 * math.Log10(float64(len(g.Pixels))/errorEnergy), nil
}
