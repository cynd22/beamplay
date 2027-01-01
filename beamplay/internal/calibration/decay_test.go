package calibration

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/crt/featurefile"
	"beamplay/shaders"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestDecayHeaderSplice(t *testing.T) {
	production := shaders.Header()
	header, err := decayMarkerHeader(production)
	if err != nil {
		t.Fatal(err)
	}
	start, end, err := beamEmissionRange(header)
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("../../shaders/beam.glsl")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the original whole-code-tail equality check; exclude only the trailing
	// Details block introduced by format v2, not any additional GLSL code.
	const signature = "vec3 beam_emission(ivec2 pos) {"
	functionStart := strings.Index(string(source), signature)
	if functionStart < 0 {
		t.Fatal("beam.glsl is missing beam_emission")
	}
	function, _, ok := strings.Cut(string(source)[functionStart:], "\n"+featurefile.Start)
	if !ok {
		t.Fatal("beam.glsl is missing its trailing Details block")
	}
	// Runtime assembly omits comment-only lines, preserving their newlines.
	// Still compare every code byte and the entire tail before Details; do
	// not normalize expressions or accept a shorter splice range.
	function = regexp.MustCompile(`(?m)^[\t ]*//[^\n]*`).ReplaceAllString(function, "")
	if header[start:end] != function {
		t.Fatal("splice range is not exactly the current beam_emission function")
	}
	if n := strings.Count(function, "texelFetch("); n != 4 {
		t.Fatalf("beam_emission has %d texture reads, want 4", n)
	}
	for _, scene := range []DecayScene{"horizontal", "vertical"} {
		got, err := scene.Header()
		if err != nil {
			t.Fatal(err)
		}
		bodyStart, bodyEnd, err := beamEmissionRange(got)
		if err != nil {
			t.Fatal(err)
		}
		body := got[bodyStart:bodyEnd]
		if strings.Contains(body, "texelFetch(") || strings.Count(body, "decay_sample(") != 4 {
			t.Fatal("splice did not replace exactly four texture reads")
		}
		// Undo only those four calls: every other function token must match.
		for age := 0; age < 3; age++ {
			body = strings.ReplaceAll(body, fmt.Sprintf("decay_sample(tex%d, pos, %d)", age, age), fmt.Sprintf("texelFetch(tex%d, pos, 0)", age))
		}
		if body != function || !strings.HasPrefix(got, header[:start]) || got[bodyEnd:] != header[end:] {
			t.Fatal("splice changed code outside the four texture reads")
		}
	}
	if got, err := DecayScene("field").Header(); err != nil || got != header {
		t.Fatal("static field differs from the marked production shader", err)
	}
}

func TestDecayHeaderMissingMarkers(t *testing.T) {
	for _, tc := range []struct{ source, missing string }{
		{"void other() {}\n", "start marker"},
		{"vec3 beam_emission(ivec2 pos) {\n", "closing marker"},
	} {
		if _, err := DecayScene("horizontal").header(tc.source); err == nil ||
			!strings.Contains(err.Error(), "beam_emission "+tc.missing) || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("source %q: %v", tc.source, err)
		}
	}
}

func TestDecayFieldsLightAcrossHandoffs(t *testing.T) {
	const w, h = 96, 128
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2)} {
		for _, tau := range DecaySteps {
			for _, x := range []int{8, 40, 80} {
				for y := 0; y < h; y++ {
					history := DecayScene("field").History(x, y, w, h, 0, 0)
					sum := 0.0
					for m := uint64(0); m < ratio.Num; m++ {
						sum += beamref.EmitPhosphor(history, clock.Phase(m, ratio), (float64(y)+.5)/h, ratio.Float64(), 1, tau)[0]
					}
					want := history[0][0] * float64(ratio.Num)
					// Finite history loses part of an exponential tail. The
					// worst dim row loses at most exp(-fph/tau), not zero.
					lossBound := 0.0
					if tau > 0 {
						lossBound = math.Exp(-ratio.Float64() / tau)
					}
					if sum > want+1e-10 || sum < want*(1-lossBound)-1e-10 {
						t.Fatalf("fph=%s tau=%g grey=%g y=%d sum=%g target=%g loss bound=%g", ratio, tau, history[0][0], y, sum, want, lossBound)
					}
				}
			}
		}
	}
}

func TestDecayTrailingCopyGrows(t *testing.T) {
	for _, fph := range []float64{2, 2.5} {
		last := -1.0
		for _, tau := range DecaySteps {
			// A dim edge has left this pixel: only the preceding history
			// contains it. Measure its copy in the refresh after its flash.
			history := beamref.History{{}, {.02, .02, .02}, {}}
			trail := beamref.EmitPhosphor(history, 1/fph, 0, fph, 1, tau)[0]
			if trail <= last || tau == 0 && trail != 0 {
				t.Fatalf("fph=%g tau=%g trail=%g previous=%g", fph, tau, trail, last)
			}
			last = trail
		}
	}
}

func TestDecayPicturesOffscreenCeiling(t *testing.T) {
	const w, h = 96, 64
	for _, scene := range []DecayScene{"field", "horizontal", "vertical"} {
		pixels, err := scene.Build(w, h)
		if err != nil {
			t.Fatal(err)
		}
		for i, value := range pixels {
			if i%4 != 3 && (value < 0 || value > .15) {
				t.Fatalf("unbounded scene %s: %g", scene, value)
			}
		}
		for _, tau := range DecaySteps {
			for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2)} {
				for m := uint64(0); m < ratio.Num; m++ {
					cycle, _ := clock.Cycle(m+237, ratio)
					position, step := scene.Scroll(cycle, 240/ratio.Float64())
					for y := 0; y < h; y++ {
						for x := 0; x < w; x++ {
							history := scene.History(x, y, w, h, position, step)
							emission := beamref.EmitPhosphor(history, clock.Phase(m+237, ratio), (float64(y)+.5)/h, ratio.Float64(), 1, tau)
							for _, absolute := range []bool{false, true} {
								output := beamref.Output{Peak: 400, Reference: 270, Absolute: absolute, Dither: true, Seed: uint32(m)}
								// Test the output guard under exaggerated slot/lift as
								// well as the actual <=80 nit calibration slot.
								for _, slot := range []float64{80, 4000} {
									code := output.Code(beamref.PictureLight(emission, slot, .2, true)[0], x, y)
									nits := budget.PQDecode(math.Round(code*1023) / 1023)
									if !absolute {
										nits *= 270.0 / 203
									}
									if math.IsNaN(nits) || nits > budget.Headroom*400+1e-8 {
										t.Fatalf("scene=%s tau=%g nits=%g", scene, tau, nits)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestDecayRateAndSceneValidation(t *testing.T) {
	for _, tc := range []struct {
		panel, tube float64
		ok          bool
	}{
		{240, 96, true}, {240, 120, true}, {192, 96, false}, {240, 48, false}, {165, 96, false}, {240, math.NaN(), false}, {math.Inf(1), 96, false},
	} {
		if got := DecayRate(tc.panel, tc.tube) == nil; got != tc.ok {
			t.Fatalf("%+v allowed=%t", tc, got)
		}
	}
	if _, err := DecayScene("blink").Build(64, 64); err == nil {
		t.Fatal("unknown scene accepted")
	}
}

func TestDecayPanHistoryMovesBothDirectionsAndWraps(t *testing.T) {
	for _, scene := range []DecayScene{"horizontal", "vertical"} {
		distinct := 0
		for y := 0; y < 128; y++ {
			for x := 0; x < 128; x++ {
				h := scene.History(x, y, 128, 128, .001, .01)
				if h[0] != h[1] {
					distinct++
				}
				if h != scene.History(x, y, 128, 128, 1.001, .01) {
					t.Fatal("pan wrap changed picture")
				}
			}
		}
		if distinct == 0 {
			t.Fatal("pan has no motion", scene)
		}
	}
}

func TestDecayPlanMeasuredRates(t *testing.T) {
	for _, panel := range []float64{239.998, 240, 240.002} {
		for _, request := range []float64{96, 120} {
			want := clock.New(5, 2)
			if request == 120 {
				want = clock.New(2, 1)
			}
			p, err := DecayPlan(panel, request)
			if err != nil || !p.Beam || p.FPH != want || p.CRTHz != panel/want.Float64() || p.Speed != 1 || p.Flashes != 0 || DecayRate(panel, request) != nil {
				t.Fatalf("%g/%g: %+v, %v", panel, request, p, err)
			}
		}
	}
	for _, panel := range []float64{60, 120, 144, 0, -240, math.NaN(), math.Inf(1), math.Inf(-1), 238.7, 241.3} {
		for _, request := range []float64{96, 120} {
			if _, err := DecayPlan(panel, request); err == nil {
				t.Fatalf("accepted panel %g, request %g", panel, request)
			}
		}
	}
	for _, request := range []float64{72, 95, 100, 0, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := DecayPlan(240, request); err == nil {
			t.Fatalf("accepted request %g", request)
		}
	}
	for _, panel := range []float64{240 * (1 - clock.SpeedTolerance), 240 * (1 + clock.SpeedTolerance)} {
		for _, request := range []float64{96, 120} {
			// Stay one floating-point step inside the boundary.
			panel := math.Nextafter(panel, 240)
			if _, err := DecayPlan(panel, request); err != nil {
				t.Fatalf("within tolerance %g/%g: %v", panel, request, err)
			}
		}
	}
}

func TestDecayMarkerHeaderMissingOrDuplicateMarkers(t *testing.T) {
	for _, marker := range []string{
		"vec3 physical_nits(vec3 emission, ivec2 pos, vec3 halo_grille)",
		"vec3 nits = emission*U_SLOT_NITS + vec3(U_BLACK_LIFT) + halo_nits(pos, halo_grille);",
		"vec3 light = beam_emission(pos);",
	} {
		for _, source := range []string{strings.Replace(shaders.Header(), marker, "missing", 1), shaders.Header() + marker} {
			if _, err := decayMarkerHeader(source); err == nil || !strings.Contains(err.Error(), "marker") || !strings.Contains(err.Error(), "exactly once") {
				t.Fatalf("marker %q: %v", marker, err)
			}
		}
	}
}
