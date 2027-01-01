package signal

import "math"

// Scan velocity modulation (svm): late-90s Sony and Panasonic sets drive a
// small extra deflection coil with the differentiated luma, so the beam
// speeds up where a line is about to get brighter and slows down once it
// is there. Light per unit of screen is beam current over beam speed, so
// the dark side of an edge gets darker and the bright side brighter (a thin
// undershoot and overshoot), and no light is added: it is a warp of where
// along the line the light lands.
//
// The model works on one tube line at its sample resolution (720 per line)
// as an energy-conserving flux between neighbouring samples. At the
// boundary between samples i and i+1 the beam's displacement is
//
//	d = clamp(strength x (mean Y' over i+1..i+w - mean Y' over i-w+1..i), -1/2, 1/2)
//
// (Y' = sqrt of BT.2020 luminance, a gamma-2 luma proxy: the coil sees the
// gamma-encoded video signal; w = svm_width samples, the differentiator's
// reach), and light moves across the boundary toward the brighter side,
// d x the upwind sample, per channel. A boundary never receives more than
// half the receiving sample's headroom to 1, and never gives more than half
// the giving sample's light, so every sample stays in [0, 1] (a sample has
// two boundaries) and the line's light sums exactly to what it was; the
// boundaries at the line's two ends carry nothing. A flat line has d = 0
// everywhere and is unchanged. scanline.glsl svm_texel is the shader.

// svmLuma is the edge detector's signal: sqrt of BT.2020 luminance.
func svmLuma(c [3]float64) float64 {
	return math.Sqrt(math.Max(.2627*c[0]+.6780*c[1]+.0593*c[2], 0))
}

// svmFlux is the light boundary (a, b) moves from a to b (negative: b to
// a) for displacement d.
func svmFlux(a, b, d float64) float64 {
	if d >= 0 {
		return math.Min(d*math.Max(a, 0), .5*math.Max(1-b, 0))
	}
	return -math.Min(-d*math.Max(b, 0), .5*math.Max(1-a, 0))
}

// SVMDisplacement is d at the boundary after sample b of row (0 for the
// row's ends and outside it). Indices beyond the row repeat its end samples.
func SVMDisplacement(row [][3]float64, b int, strength float64, width int) float64 {
	n := len(row)
	if b < 0 || b >= n-1 {
		return 0
	}
	at := func(i int) float64 { return svmLuma(row[min(max(i, 0), n-1)]) }
	hi, lo := 0.0, 0.0
	for k := 1; k <= width; k++ {
		hi += at(b + k)
		lo += at(b + 1 - k)
	}
	return math.Min(math.Max(strength*(hi-lo)/float64(width), -.5), .5)
}

// SVMRow is the CPU reference of scan velocity modulation on one line of
// linear RGB samples (see above). strength 0 returns a copy.
func SVMRow(row [][3]float64, strength float64, width int) [][3]float64 {
	n := len(row)
	out := make([][3]float64, n)
	copy(out, row)
	if !(strength > 0) || n < 2 {
		return out
	}
	width = max(width, 1)
	for b := 0; b < n-1; b++ {
		d := SVMDisplacement(row, b, strength, width)
		if d == 0 {
			continue
		}
		for ch := range 3 {
			f := svmFlux(row[b][ch], row[b+1][ch], d)
			out[b][ch] -= f
			out[b+1][ch] += f
		}
	}
	return out
}

// SVMWidthTexels is svm_width (tube samples) in texels of a tube-line image
// samples wide (720 per line = the same), 1-64.
func SVMWidthTexels(width, samples int) int {
	return min(64, max(1, int(math.Round(float64(width)*float64(samples)/720))))
}
