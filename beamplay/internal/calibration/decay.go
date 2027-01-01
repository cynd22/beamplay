package calibration

import (
	"beamplay/internal/beamref"
	"beamplay/internal/clock"
	"beamplay/internal/player/plan"
	"beamplay/shaders"
	"fmt"
	"math"
	"strings"
)

// DecaySteps stays inside the player's supported 0–0.5 refresh range.
// Calibration never changes the saved default (0.25).
var DecaySteps = [...]float64{0, .1, .18, .25, .35, .5}

// DecayScene is a periodic dark picture. Pans travel 5% of the picture per
// second, with a new history image each tube cycle. Field bands run vertically
// so every grey crosses every horizontal refresh hand-off.
type DecayScene string

func (s DecayScene) Validate() error {
	if s != "field" && s != "horizontal" && s != "vertical" {
		return fmt.Errorf("decay scene must be field, horizontal or vertical")
	}
	return nil
}

func (s DecayScene) level(x, y, w, h int) float64 {
	if s == "field" {
		return [...]float64{.0005, .0036, .02}[min(2, x*3/w)]
	}
	// A dark room: two window frames and a narrow upright, with both
	// horizontal and vertical edges. Values are linear fractions of slot light.
	u, v := float64(x)/float64(w), float64(y)/float64(h)
	if (u > .18 && u < .35 || u > .57 && u < .76) && v > .25 && v < .65 {
		if v < .28 || v > .62 || u < .20 || u > .74 || u > .33 && u < .59 {
			return .15
		}
		return .02
	}
	if u > .88 && u < .90 && v > .12 && v < .88 {
		return .08
	}
	return .0036
}

func (s DecayScene) Build(w, h int) ([]float32, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if w < 64 || h < 64 || w > 16384 || h > 16384 {
		return nil, fmt.Errorf("invalid decay picture size")
	}
	p := make([]float32, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i, v := (y*w+x)*4, float32(s.level(x, y, w, h))
			p[i], p[i+1], p[i+2], p[i+3] = v, v, v, 1
		}
	}
	return p, nil
}

// Scroll returns texture periods, keeping the shader uniforms small even
// after a long session. MatchLevel/MatchRatio carry these two values: mask
// and T4 matching (one pulsed patch against one steady patch) are both off
// in this dedicated pattern mode.
func (s DecayScene) Scroll(cycle uint64, crtHz float64) (position, step float64) {
	if s == "field" {
		return 0, 0
	}
	step = .05 / crtHz
	return math.Mod(float64(cycle)*step, 1), step
}

// History independently samples the same periodic scene for offscreen CPU
// checks. The current field starts one tube cycle ahead (beamref.History).
func (s DecayScene) History(x, y, w, h int, position, step float64) beamref.History {
	var history beamref.History
	for age := range history {
		xx, yy, size := x, y, w
		if s == "vertical" {
			size = h
		}
		offset := int(math.Floor((position + float64(1-age)*step) * float64(size)))
		wrap := func(v, n int) int { return (v%n + n) % n }
		if s == "horizontal" {
			xx = wrap(x-offset, w)
		} else if s == "vertical" {
			yy = wrap(y-offset, h)
		}
		v := float64(float32(s.level(xx, yy, w, h)))
		history[age] = beamref.RGB{v, v, v}
	}
	return history
}

// Header changes only where the three history textures are read. The real
// beam, decay, output ceiling and dither code all remain in use. One immutable
// texture supplies a pan; there are no uploads or picture builds per refresh.
func (s DecayScene) Header() (string, error) {
	return s.header(shaders.Header())
}

func (s DecayScene) header(header string) (string, error) {
	if s == "field" {
		return decayMarkerHeader(header)
	}
	axis := "x"
	if s == "vertical" {
		axis = "y"
	}
	helper := fmt.Sprintf(`vec4 decay_sample(sampler2D image, ivec2 pos, int age) {
 ivec2 size = textureSize(image, 0);
 int offset = int(floor((U_DECAY_PAN_POSITION + float(1-age)*U_DECAY_PAN_STEP)*float(size.%s)));
 pos.%s = ((pos.%s-offset) %% size.%s + size.%s) %% size.%s;
 return texelFetch(image, pos, 0);
}
`, axis, axis, axis, axis, axis, axis)
	start, end, err := beamEmissionRange(header)
	if err != nil {
		return "", err
	}
	body := header[start:end]
	for age := 0; age < 3; age++ {
		body = strings.ReplaceAll(body, fmt.Sprintf("texelFetch(tex%d, pos, 0)", age), fmt.Sprintf("decay_sample(tex%d, pos, %d)", age, age))
	}
	return decayMarkerHeader(header[:start] + helper + body + header[end:])
}

// Source units can move as whole functions; find this function's own end.
func beamEmissionRange(header string) (start, end int, err error) {
	const begin, close = "vec3 beam_emission(ivec2 pos) {", "\n}\n"
	start = strings.Index(header, begin)
	if start < 0 {
		return 0, 0, fmt.Errorf("decay calibration: beam_emission start marker %q not found", begin)
	}
	end = strings.Index(header[start:], close)
	if end < 0 {
		return 0, 0, fmt.Errorf("decay calibration: beam_emission closing marker %q not found", close)
	}
	return start, start + end + len(close), nil
}

// DecayPlan keeps the calibration API while the pure cadence policy lives
// with the player's other planning calculations.
func DecayPlan(panelHz, crtHz float64) (clock.PlanResult, error) {
	return plan.CalibrationCadence(panelHz, crtHz)
}

// DecayRate also checks the opened display's measured rate through DecayPlan.
func DecayRate(panelHz, crtHz float64) error {
	_, err := DecayPlan(panelHz, crtHz)
	return err
}

// DecayMarkerNits describes the camera marks in panel coordinates. A negative
// result leaves the scene untouched. Reserved black surrounds isolate the marks
// from the moving room. Measurements exclude these small edge regions.
// Keep this geometry in sync with tools/analyse_capture.py; its tests consume
// this CPU reference, rather than drawing an independent copy of the marks.
func DecayMarkerNits(x, y, w, h, index int, beam bool) float64 {
	u, v := (float64(x)+.5)/float64(w), (float64(y)+.5)/float64(h)
	if v > .138 && v < .862 {
		return -1
	}
	for _, cx := range []float64{.04, .96} {
		for _, cy := range []float64{.10, .90} {
			dx, dy := math.Abs(u-cx), math.Abs(v-cy)
			if dx < .022 && dy < .038 {
				if dx < .014 && dy < .024 && (dx > .007 || dy > .012) {
					return 3
				}
				return 0
			}
		}
	}
	if u > .36 && u < .64 && v > .89 && v < .97 {
		for i := range DecaySteps {
			if math.Abs(u-(.40+.04*float64(i))) < .01 && math.Abs(v-.93) < .016 {
				if beam && i == index {
					return 3
				}
				return .4
			}
		}
		return 0
	}
	return -1
}

func decayMarkerHeader(header string) (string, error) {
	helper := `// Steady camera marks, outside the measured band interiors.
float decay_marker_nits(ivec2 pos) {
 vec2 uv = (vec2(pos)+0.5)/vec2(textureSize(tex0,0));
 if (uv.y > .138 && uv.y < .862) return -1.0;
 for (int x=0; x<2; x++) for (int y=0; y<2; y++) {
  vec2 d = abs(uv-vec2(x==0 ? .04 : .96, y==0 ? .10 : .90));
  if (d.x < .022 && d.y < .038) {
   if (d.x < .014 && d.y < .024 && (d.x > .007 || d.y > .012)) return 3.0;
   return 0.0;
  }
 }
 if (uv.x > .36 && uv.x < .64 && uv.y > .89 && uv.y < .97) {
  const float steps[6] = float[6](0.0,.1,.18,.25,.35,.5);
  for (int i=0; i<6; i++) {
   if (abs(uv.x-(.40+.04*float(i))) < .01 && abs(uv.y-.93) < .016)
    return U_BEAM_ENABLED > .5 && abs(U_DECAY_TAU-steps[i]) < .001 ? 3.0 : .4;
  }
  return 0.0;
 }
 return -1.0;
}
`
	// Mark light is also bounded by the slot cap, even on an unusually dim setup.
	// physical_nits then uses the normal ceiling, PQ mapping and dither. It
	// replaces black lift locally so neither the marks nor their surrounds pulse.
	replacements := []struct{ name, before, after string }{
		{"physical_nits signature", "vec3 physical_nits(vec3 emission, ivec2 pos, vec3 halo_grille)", helper + "vec3 physical_nits(vec3 emission, ivec2 pos, vec3 halo_grille)"},
		{"physical light", "vec3 nits = emission*U_SLOT_NITS + vec3(U_BLACK_LIFT) + halo_nits(pos, halo_grille);", "vec3 nits = emission*U_SLOT_NITS + vec3(U_BLACK_LIFT) + halo_nits(pos, halo_grille);\n    float mark = decay_marker_nits(pos);\n    if (mark >= 0.0) nits = vec3(min(mark, U_SLOT_NITS));"},
		{"beam light", "vec3 light = beam_emission(pos);", "vec3 light = beam_emission(pos);\n    float mark = decay_marker_nits(pos);\n    if (mark >= 0.0) light = vec3(min(mark, U_SLOT_NITS)/max(U_SLOT_NITS, 0.000001));"},
	}
	for _, r := range replacements {
		if strings.Count(header, r.before) != 1 {
			return "", fmt.Errorf("decay calibration: %s marker %q must appear exactly once", r.name, r.before)
		}
		header = strings.Replace(header, r.before, r.after, 1)
	}
	return header, nil
}
