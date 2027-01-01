package gpu

import (
	"beamplay/internal/look"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// Composite softens luma (a grey edge spreads) where S-video keeps it, and
// keeps flat colour: only the edge changes.
func TestCompositeSoftensLuma(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 4
	src, out, yiq := texture(t, d, w, h, 32), texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	fill(t, src, func(x, y int) [3]float32 {
		if x >= w/2 {
			return [3]float32{.6, .6, .6}
		}
		return [3]float32{.05, .05, .05}
	})
	edge := func(link string) []float64 {
		s, err := look.NewSignalLink("off", 6500, 2.4, link, "rec709")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.LookSignal(out, src, yiq, 0, 0, s, w); err != nil {
			t.Fatal(err)
		}
		px, _ := out.Readback()
		var row []float64
		for x := range w {
			row = append(row, float64(px[(w+x)*4+1]))
		}
		return row
	}
	sv, comp := edge("svideo"), edge("composite")
	for _, x := range []int{2, w - 3} {
		if math.Abs(sv[x]-comp[x]) > 2e-3 {
			t.Fatalf("flat area changed at %d: %g vs %g", x, sv[x], comp[x])
		}
	}
	if math.Abs(sv[w/2-1]-.05) > 2e-3 || math.Abs(sv[w/2]-.6) > 2e-3 {
		t.Fatalf("S-video luma edge moved: %g %g", sv[w/2-1], sv[w/2])
	}
	if !(comp[w/2-1] > .07 && comp[w/2] < .55) {
		t.Fatalf("composite edge not softened: %g %g", comp[w/2-1], comp[w/2])
	}
	if _, err := look.NewSignalLink("off", 6500, 2.4, "rf", "rec709"); err == nil {
		t.Fatal("unknown link accepted")
	}
}
