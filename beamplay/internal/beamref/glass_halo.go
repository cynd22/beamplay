package beamref

import "math"

// GlassHalo is the response to a unit impulse in an interior low-resolution
// texel. Thickness is in texels. It integrates ray intervals in angle space
// and evaluates the prefilter's Gaussian footprint directly at the bilinear
// sample positions. The angular samples see black outside the halo texture.
func GlassHalo(thickness float64, x, y, sourceX, sourceY, width, height int) float64 {
	const end = 78 * math.Pi / 180
	critical := math.Asin(1 / 1.54)
	limits := [3]float64{critical, 58 * math.Pi / 180, end}
	total := math.Cos(critical)*math.Cos(critical) - math.Cos(end)*math.Cos(end)
	out := 0.0
	for band, count := range [2]int{4, 8} {
		sigma := [2]float64{.14, .31}[band] * (2 * thickness * math.Tan(critical))
		radius := min(int(math.Ceil(3*sigma)), 96)
		gauss := make([]float64, radius+1)
		norm := 0.0
		for i := -radius; i <= radius; i++ {
			gauss[absInt(i)] = math.Exp(-float64(i*i) / (2 * sigma * sigma))
			norm += gauss[absInt(i)]
		}
		axis := func(pos float64, source, size int) float64 {
			base := int(math.Floor(pos))
			frac := pos - float64(base)
			out := 0.0
			for i, w := range [2]float64{1 - frac, frac} {
				d := absInt(base + i - source)
				if base+i >= 0 && base+i < size && d <= radius {
					out += w * gauss[d] / norm
				}
			}
			return out
		}
		logLo, logHi := math.Log(math.Tan(limits[band])), math.Log(math.Tan(limits[band+1]))
		for i := range count {
			lo := math.Atan(math.Exp(logLo + (logHi-logLo)*float64(i)/float64(count)))
			hi := math.Atan(math.Exp(logLo + (logHi-logLo)*float64(i+1)/float64(count)))
			lo2, hi2 := math.Cos(lo)*math.Cos(lo), math.Cos(hi)*math.Cos(hi)
			theta := math.Acos(math.Sqrt((lo2 + hi2) / 2))
			r := 2 * thickness * math.Tan(theta)
			weight := (lo2 - hi2) / (total * 24)
			for j := range 24 {
				angle := (float64(j) + float64(i%2)/2) * math.Pi / 12
				out += weight * axis(float64(x)+r*math.Cos(angle), sourceX, width) *
					axis(float64(y)+r*math.Sin(angle), sourceY, height)
			}
		}
	}
	return out
}

func absInt(i int) int { return max(i, -i) }
