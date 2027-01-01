package look

import (
	"math"
	"testing"
)

func TestGlassHaloKernel(t *testing.T) {
	const thickness, screen, pixels = 13, 597, 3840
	k := NewGlassHaloKernel(thickness, screen, pixels)
	h := float64(thickness*pixels) / (screen * Downsample)
	start, end := math.Asin(1/1.54), 78*math.Pi/180
	onset, limit := 2*h*math.Tan(start), 2*h*math.Tan(end)
	sum, mean := 0.0, 0.0
	for i := range k.Radius {
		r, w := float64(k.Radius[i]), float64(k.Weight[i])
		if !(r > onset && r < limit && w > 0 && (i == 0 || k.Radius[i] > k.Radius[i-1])) {
			t.Fatalf("ring %d radius %g weight %g outside first-return support (%g, %g)", i, r, w, onset, limit)
		}
		sum += w
		mean += w * r
	}
	if math.Abs(sum-1) > 2e-8 || math.Abs(onset*Downsample-142.8) > .05 {
		t.Fatalf("kernel mass %.10g, physical onset %.5g pixels", sum, onset*Downsample)
	}
	// Integrate Lambert's cosine law over solid angle independently of the
	// closed-form ring weights. Every ring stands in for an interval of rays.
	integral, mass := 0.0, 0.0
	const steps = 16_384
	for i := range steps {
		angle := start + (end-start)*(float64(i)+.5)/steps
		w := math.Cos(angle) * math.Sin(angle)
		mass += w
		integral += w * 2 * h * math.Tan(angle)
	}
	if want := integral / mass; math.Abs(mean/want-1) > .006 {
		t.Fatalf("mean radius %.6g, angle integral %.6g", mean, want)
	}
	for _, copy := range []GlassHaloKernel{
		NewGlassHaloKernel(2*thickness, screen, pixels),
		NewGlassHaloKernel(thickness, screen/2.0, pixels),
		NewGlassHaloKernel(thickness, screen, 2*pixels),
	} {
		for i := range k.Radius {
			if copy.Radius[i] != 2*k.Radius[i] || copy.Weight[i] != k.Weight[i] {
				t.Fatalf("changing the physical scale changes the normalized profile at ring %d", i)
			}
		}
		if copy.Sigma != [2]float64{2 * k.Sigma[0], 2 * k.Sigma[1]} {
			t.Fatalf("prefilter widths %v, want twice %v", copy.Sigma, k.Sigma)
		}
	}
}
