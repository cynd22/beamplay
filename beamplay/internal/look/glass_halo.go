package look

import "math"

const (
	GlassHaloRings = 12
	glassIndex     = 1.54
)

// GlassHaloKernel is a first-return faceplate profile in halo texture texels.
// The first four rings use the narrow prefilter, the other eight the wider one.
type GlassHaloKernel struct {
	Radius, Weight [GlassHaloRings]float32
	Sigma          [2]float64
}

// NewGlassHaloKernel models the rays totally reflected inside a flat faceplate.
// A ray at angle theta travels sideways by 2*t*tan(theta) on its round trip.
// A diffuse phosphor sends a fraction sin²(theta) of its light into the cone
// up to theta. Integrate that mass over each ring above the critical angle.
func NewGlassHaloKernel(thicknessMM, panelWidthMM float64, panelPixels int) GlassHaloKernel {
	const maxAngle = 78 * math.Pi / 180
	const splitAngle = 58 * math.Pi / 180
	first := 1 / (glassIndex * glassIndex)
	last := math.Pow(math.Sin(maxAngle), 2)
	turn := math.Tan(math.Asin(1 / glassIndex))
	thickness := thicknessMM * float64(panelPixels) / (panelWidthMM * Downsample)
	onset := 2 * thickness * turn
	k := GlassHaloKernel{Sigma: [2]float64{.14 * onset, .31 * onset}}
	edges := [3]float64{turn, math.Tan(splitAngle), math.Tan(maxAngle)}
	counts := [2]int{4, 8}
	var ring int
	for band, count := range counts {
		lo, hi := edges[band], edges[band+1]
		mass := rayMass(lo)
		for i := 1; i <= count; i++ {
			next := lo * math.Pow(hi/lo, float64(i)/float64(count))
			upper := rayMass(next)
			mid := (mass + upper) / 2
			k.Radius[ring] = float32(2 * thickness * math.Sqrt(mid/(1-mid)))
			k.Weight[ring] = float32((upper - mass) / (last - first))
			mass = upper
			ring++
		}
	}
	return k
}

// rayMass is sin²(theta) expressed in terms of tan(theta).
func rayMass(tangent float64) float64 {
	sq := tangent * tangent
	return sq / (1 + sq)
}
