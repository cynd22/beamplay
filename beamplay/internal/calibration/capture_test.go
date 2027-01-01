package calibration

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"encoding/json"
	"os"
	"testing"
)

// Optional tiny CPU fixture for Python's perspective/gamma/noise tests. It is
// rendered from the real scene reference, not a hand-copied Python picture.
func TestCaptureReference(t *testing.T) {
	const w, h = 480, 270
	pixels, err := DecayScene("field").Build(w, h)
	if err != nil {
		t.Fatal(err)
	}
	for index := range DecaySteps {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				nits := DecayMarkerNits(x, y, w, h, index, true)
				if nits > 3 {
					t.Fatal("marker exceeds three nits")
				}
				if nits < 0 && (x == w/6 || x == w/2 || x == 5*w/6) && y > h/6 && y < 5*h/6 {
					if pixels[(y*w+x)*4] <= 0 {
						t.Fatal("scene unexpectedly dark")
					}
				}
			}
		}
	}
	if path := os.Getenv("BEAMPLAY_CAPTURE_FIXTURE"); path != "" {
		light := make([]float64, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				// Time-averaged field with the configured default lift.
				sum := 0.0
				history := DecayScene("field").History(x, y, w, h, 0, 0)
				ratio := clock.New(5, 2)
				for m := uint64(0); m < 5; m++ {
					sum += beamref.EmitPhosphor(history, clock.Phase(m, ratio), (float64(y)+.5)/h, 2.5, 1, .25)[0]
				}
				value := sum/5*80 + .2
				if mark := DecayMarkerNits(x, y, w, h, 3, true); mark >= 0 {
					value = mark
				}
				light[y*w+x] = value
			}
		}
		data, err := json.Marshal(struct {
			Width  int
			Height int
			Nits   []float64
		}{w, h, light})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCaptureMarkersStaySteady(t *testing.T) {
	for _, size := range [][2]int{{96, 64}, {480, 270}, {3840, 2160}} {
		w, h := size[0], size[1]
		for index := range DecaySteps {
			for _, p := range [][2]float64{{.04, .082}, {.96, .882}, {.40 + .04*float64(index), .93}} {
				x, y := int(p[0]*float64(w)), int(p[1]*float64(h))
				if got := DecayMarkerNits(x, y, w, h, index, true); got != 3 {
					t.Fatalf("%v step %d mark %v: %g", size, index, p, got)
				}
			}
		}
		// Central measuring strips are exactly the original scene.
		for y := h / 6; y < 5*h/6; y++ {
			for _, x := range []int{w / 6, w / 2, 5 * w / 6} {
				if DecayMarkerNits(x, y, w, h, 3, true) >= 0 {
					t.Fatal("mark enters measurement")
				}
			}
		}
	}
}
