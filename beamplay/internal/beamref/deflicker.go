package beamref

import "math"

// ExposureGain multiplies linear light without changing hue. Brightening may
// reach video white (1), or preserve an already brighter peak, but cannot
// create a brighter highlight. This models the image pass, not the temporal
// controller that chooses its requested gain. Inputs are finite RGB and gain > 0.
func ExposureGain(pixel RGB, gain float64) RGB {
	peak := max(pixel[0], pixel[1], pixel[2])
	limit := max(peak, 1)
	if gain > 1 && peak > 0 {
		gain = min(gain, limit/peak)
	}
	for c, v := range pixel {
		pixel[c] = v * gain
	}
	return pixel
}

// SampledLuma measures a rectangular source region on a grid. Each cell uses
// midpoint quadrature of the bilinearly reconstructed image, with roughly one
// tap per two source texels on each axis, capped at 32. This is the specified
// sampling model, not an exact area mean for large or fractional cells. Luma
// uses nonnegative reconstructed channels and BT.2020 weights. RGB has no alpha.
func SampledLuma(src Image, left, top, width, height, grid int) []float64 {
	cw, ch := float64(width)/float64(grid), float64(height)/float64(grid)
	nx, ny := min(max(int(math.Round(cw/2)), 1), 32), min(max(int(math.Round(ch/2)), 1), 32)
	out := make([]float64, grid*grid)
	for gy := range grid {
		for gx := range grid {
			for j := range ny {
				for i := range nx {
					// Convert a quadrature point to source pixel-centre coordinates.
					x := float64(left) + (float64(gx)+(float64(i)+.5)/float64(nx))*cw - .5
					y := float64(top) + (float64(gy)+(float64(j)+.5)/float64(ny))*ch - .5
					x0, y0 := int(math.Floor(x)), int(math.Floor(y))
					var sample RGB
					for dy := range 2 {
						for dx := range 2 {
							weight := (1 - math.Abs(x-float64(x0+dx))) * (1 - math.Abs(y-float64(y0+dy)))
							for c, v := range src.at(x0+dx, y0+dy) {
								sample[c] += weight * v
							}
						}
					}
					out[gy*grid+gx] += .2627*max(sample[0], 0) + .6780*max(sample[1], 0) + .0593*max(sample[2], 0)
				}
			}
			out[gy*grid+gx] /= float64(nx * ny)
		}
	}
	return out
}
