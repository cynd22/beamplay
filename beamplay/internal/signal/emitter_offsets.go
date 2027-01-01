package signal

import "math"

// EmitterOffsets locates the red, green and blue samples in panel pixels.
// Positive X goes right and positive Y goes down from the pixel centre.
type EmitterOffsets struct {
	X, Y [3]float32
}

func (e EmitterOffsets) Valid() bool {
	for c := range e.X {
		if !(e.X[c] >= -.5 && e.X[c] <= .5 && e.Y[c] >= -.5 && e.Y[c] <= .5) {
			return false
		}
	}
	return true
}

// EmitterTransmission is sampled white transmission, weighted by each
// channel's contribution to white light. The same scalar normalises the
// halo, with the usual reserve and peak cap.
func EmitterTransmission(pitch, sigma float64, offsets [3]float32, weights [3]float64) float64 {
	if offsets == ([3]float32{}) {
		return Transmission(pitch, sigma)
	}
	passed, total := 0.0, 0.0
	for c, offset := range offsets {
		passed += weights[c] * scanTransmission(pitch, sigma, float64(offset))
		total += weights[c]
	}
	return passed / total
}

// EmitterLineLight integrates the finite Gaussian spot profile for one
// colour. row is the top edge of the panel row relative to the tube.
func EmitterLineLight(lines []float64, row, offset, pitch, whiteSigma, darkSigma float64) float64 {
	lo, hi := (row+offset)/pitch, (row+offset+1)/pitch
	mid := (lo + hi) / 2
	first, last := int(math.Floor(mid-.5)), int(math.Floor(mid+.5))
	if whiteSigma > ThirdLineSigma {
		primary := int(math.Floor(mid))
		first, last = primary-1, primary+1
	}
	light := 0.0
	for k := max(0, first); k <= min(len(lines)-1, last); k++ {
		light += SpotLight(lines[k], lo, hi, float64(k)+.5, pitch, whiteSigma, darkSigma)
	}
	return light
}
