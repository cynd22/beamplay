package beamref

import (
	"beamplay/internal/budget"
	"math"
)

// Image stores row-major linear-light RGB, except for AreaScalePQ's encoded
// input and output. References use float64 and geometry/energy definitions;
// they do not reproduce shader loops, float rounding or sparse sampling.
type Image struct {
	Width, Height int
	Pixels        []RGB
}

func (im Image) at(x, y int) RGB {
	return im.Pixels[min(max(y, 0), im.Height-1)*im.Width+min(max(x, 0), im.Width-1)]
}

// Diffusion models the glass described in diffusion.glsl's Idea/Details:
// mix the sharp field with a small, normalized Gaussian blur. The documented
// implementation samples that blur on a grid of downsample-square box means,
// repeats edge samples, and reconstructs it with linear tent weights. Gaussian
// support is three sigma (the shared blur's finite support); callers here stay
// below its separate 96-texel truncation limit. Alpha is outside this RGB model.
func Diffusion(field Image, weight, sigma float64, downsample int) Image {
	low := Image{Width: (field.Width + downsample - 1) / downsample, Height: (field.Height + downsample - 1) / downsample}
	low.Pixels = make([]RGB, low.Width*low.Height)
	for y := range low.Height {
		for x := range low.Width {
			var sum RGB
			n := 0
			for sy := y * downsample; sy < min((y+1)*downsample, field.Height); sy++ {
				for sx := x * downsample; sx < min((x+1)*downsample, field.Width); sx++ {
					for c, v := range field.at(sx, sy) {
						sum[c] += v
					}
					n++
				}
			}
			for c := range sum {
				sum[c] /= float64(n)
			}
			low.Pixels[y*low.Width+x] = sum
		}
	}
	// A direct 2D convolution, independent of the two GPU directional passes.
	radius := int(math.Ceil(3 * sigma))
	blur := low
	blur.Pixels = make([]RGB, len(low.Pixels))
	for y := range low.Height {
		for x := range low.Width {
			var sum RGB
			norm := 0.0
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					w := math.Exp(-float64(dx*dx+dy*dy) / (2 * sigma * sigma))
					for c, v := range low.at(x+dx, y+dy) {
						sum[c] += w * v
					}
					norm += w
				}
			}
			for c := range sum {
				sum[c] /= norm
			}
			blur.Pixels[y*low.Width+x] = sum
		}
	}
	out := field
	out.Pixels = make([]RGB, len(field.Pixels))
	for y := range field.Height {
		for x := range field.Width {
			// Distances between full-resolution and coarse-grid pixel centres.
			cx := (float64(x)+.5)/float64(downsample) - .5
			cy := (float64(y)+.5)/float64(downsample) - .5
			ix, iy := int(math.Floor(cx)), int(math.Floor(cy))
			var smooth RGB
			for by := range 2 {
				for bx := range 2 {
					w := (1 - math.Abs(cx-float64(ix+bx))) * (1 - math.Abs(cy-float64(iy+by)))
					for c, v := range blur.at(ix+bx, iy+by) {
						smooth[c] += w * v
					}
				}
			}
			for c, v := range field.at(x, y) {
				out.Pixels[y*field.Width+x][c] = (1-weight)*v + weight*smooth[c]
			}
		}
	}
	return out
}

// SpotSkirt distributes each source pixel's blurred share into the picture.
// Taps outside the picture keep their share at that pixel along the same
// axis. Compute the outer product directly, without an intermediate blur.
func SpotSkirt(field Image, frame [4]int, weight float64) Image {
	out := field
	out.Pixels = append([]RGB(nil), field.Pixels...)
	if weight == 0 {
		return out
	}
	taps := [...]float64{28, 68, 127, 184, 210, 184, 127, 68, 28}
	for y := frame[1]; y < frame[3]; y++ {
		for x := frame[0]; x < frame[2]; x++ {
			i := y*field.Width + x
			for c, light := range field.Pixels[i] {
				out.Pixels[i][c] -= weight * light
				for dy, wy := range taps {
					yy := y + dy - 4
					if yy < frame[1] || yy >= frame[3] {
						yy = y
					}
					for dx, wx := range taps {
						xx := x + dx - 4
						if xx < frame[0] || xx >= frame[2] {
							xx = x
						}
						out.Pixels[yy*field.Width+xx][c] += light * weight * wx * wy / (1024 * 1024)
					}
				}
			}
		}
	}
	return out
}

// AreaScalePQ integrates constant source-pixel light over each destination
// pixel's rectangular footprint, then encodes its mean with ST 2084. This is
// the exact area/energy definition in scale.glsl's Idea, including footprints
// wider than 16 texels; no sparse approximation is made. There is no off key.
func AreaScalePQ(src Image, width, height int) Image {
	out := Image{Width: width, Height: height, Pixels: make([]RGB, width*height)}
	for sy := range src.Height {
		for sx := range src.Width {
			// Source-driven rectangle splatting rather than target-driven taps.
			x0, x1 := float64(sx)*float64(width)/float64(src.Width), float64(sx+1)*float64(width)/float64(src.Width)
			y0, y1 := float64(sy)*float64(height)/float64(src.Height), float64(sy+1)*float64(height)/float64(src.Height)
			for y := int(math.Floor(y0)); y < min(int(math.Ceil(y1)), height); y++ {
				for x := int(math.Floor(x0)); x < min(int(math.Ceil(x1)), width); x++ {
					area := Overlap(x0, x1, float64(x), float64(x+1)) * Overlap(y0, y1, float64(y), float64(y+1))
					for c, v := range src.at(sx, sy) {
						out.Pixels[y*width+x][c] += area * budget.PQDecode(v)
					}
				}
			}
		}
	}
	for i, p := range out.Pixels {
		for c, v := range p {
			out.Pixels[i][c] = budget.PQEncode(v)
		}
	}
	return out
}
