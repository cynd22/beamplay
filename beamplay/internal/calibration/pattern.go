// Package calibration builds bounded, native-pixel linear-light calibration fields.
package calibration

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/osd"
	"beamplay/shaders"
	"fmt"
	"math"
	"strings"
)

type Spec struct {
	Name                    string
	PeakNits, ReferenceNits float64
	Mapping                 budget.Mapping
	FPH                     clock.Rational
	Gain                    float64
}

var Steps = [...]float64{50, 100, 150, 203, 250, 270, 300, 350, 400, 450, 500, 600}
var Fractions = [...]float64{.25, .5, .75, .95}

func (s Spec) Validate() error {
	if !(s.PeakNits > 0) || !(s.ReferenceNits > 0) || math.IsInf(s.PeakNits, 0) || math.IsInf(s.ReferenceNits, 0) {
		return fmt.Errorf("calibration requires finite positive measured peak/reference")
	}
	if s.Mapping != budget.PQRelative && s.Mapping != budget.PQAbsolute {
		return fmt.Errorf("calibration requires PQ mapping")
	}
	switch s.Name {
	case "t1", "t2":
	case "t4", "t4m":
		if s.FPH.Den == 0 || s.FPH.Float64() < 2 || s.FPH.Float64() > 32 || s.Gain <= 0 || s.Gain > 1 || math.IsNaN(s.Gain) {
			return fmt.Errorf("invalid T4 fph/gain")
		}
	default:
		return fmt.Errorf("unknown pattern %q; use t1, t2, t4 or t4m", s.Name)
	}
	return nil
}
func (s Spec) Ceiling() float64 { return budget.Headroom * s.PeakNits }

// RawPQPhysical preserves raw PQ labels rather than compensating away T1's
// question: how the raw PQ luminance-step grid maps to physical brightness.
func (s Spec) RawPQPhysical(raw float64) float64 {
	if s.Mapping == budget.PQRelative {
		return raw * s.ReferenceNits / 203
	}
	return raw
}
func (s Spec) StepAvailable(raw float64) bool { return s.RawPQPhysical(raw) <= s.Ceiling() }
func (s Spec) Label() string {
	switch s.Name {
	case "t1":
		return "T1 RAW PQ 203 / 270 - OMITTED STEPS EXCEED HEADROOM"
	case "t2":
		return "T2 NATIVE 1PX CHECKER - TOP LEFT / GRID 64PX"
	case "t4m":
		return "T4 MATCH - PRESS B, THEN ARROW AT BRIGHTER SIDE / SPACE SAME"
	default:
		return "T4 LEFT PULSE / RIGHT STEADY 25 50 75 95 - B ENABLES"
	}
}

// Build allocates only at startup. Unavailable patches in T1, the raw PQ
// luminance-step grid, remain black and marked.
func (s Spec) Build(w, h int) ([]float32, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if w < 64 || h < 64 || w > 16384 || h > 16384 {
		return nil, fmt.Errorf("invalid calibration size")
	}
	p := make([]float32, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v, a := 0.0, 1.0
			switch s.Name {
			case "t1":
				col, row := x*6/w, y*2/h
				raw := Steps[row*6+col]
				if s.StepAvailable(raw) {
					v = s.RawPQPhysical(raw) / s.Ceiling()
				}
			case "t2":
				if (x+y)%2 == 0 {
					v = math.Min(80, s.Ceiling()) / s.Ceiling()
				}
				if x%64 == 0 || y%64 == 0 {
					v = math.Min(20, s.Ceiling()) / s.Ceiling()
				}
			case "t4":
				v = 1 / (s.FPH.Float64() * s.Gain)
				a = Fractions[y*4/h]
			case "t4m":
				// Two large patches; alpha 1 = left, 2 = right, 0 = black.
				a = 0
				if side := MatchPatch(x, y, w, h); side > 0 {
					v, a = 1/(s.FPH.Float64()*s.Gain), float64(side)
				}
			}
			i := (y*w + x) * 4
			p[i], p[i+1], p[i+2], p[i+3] = float32(v), float32(v), float32(v), float32(a)
		}
	}
	label := func(x, y int, text string) {
		var cells [192]uint32
		osd.Encode(&cells, text)
		for c, bits := range cells[:64] {
			for row := 0; row < 5; row++ {
				for col := 0; col < 3; col++ {
					if bits&(1<<uint(row*3+2-col)) != 0 && x+c*4+col < w && y+row < h {
						i := ((y+row)*w + x + c*4 + col) * 4
						v := float32(math.Min(80, s.Ceiling()) / s.Ceiling())
						p[i], p[i+1], p[i+2], p[i+3] = v, v, v, 1
					}
				}
			}
		}
	}
	if s.Name == "t1" {
		for i, raw := range Steps {
			text := fmt.Sprintf("%.0f", raw)
			if !s.StepAvailable(raw) {
				text += " OMITTED"
			}
			label((i%6)*w/6+5, (i/6)*h/2+8, text)
		}
	}
	if s.Name == "t2" {
		label(8, 8, "TOP LEFT")
		label(w/2, 8, "TOP RIGHT")
		label(8, h-12, "BOTTOM LEFT")
	}
	return p, nil
}

// Header keeps the production ceiling, clamp counter, dither and encode intact.
// T4 compares pulsed left and steady right patches at 25, 50, 75 and 95 percent.
// Alpha carries each row's pulse amplitude; RGB carries its photon duration.
func (s Spec) Header() string {
	header := shaders.Header()
	if s.Name != "t4" && s.Name != "t4m" {
		return header
	}
	header = strings.Replace(header, "vec3 beam_emission(ivec2 pos)", "vec3 calibration_beam_emission(ivec2 pos)", 1)
	if s.Name == "t4m" {
		// U_MATCH_* carry level, steady/pulsed ratio and side swap (the mask
		// slots; gpu.RefreshParameters refuses them while the mask is on).
		// Beam off shows both sides steady and identical.
		match := `vec3 beam_emission(ivec2 pos) {
 vec4 field = texelFetch(tex0,pos,0);
 if (field.a < 0.5) return vec3(0.0);
 bool pulsed = (field.a < 1.5) != (U_MATCH_SWAP > 0.5);
 vec3 steady = field.rgb*U_BEAM_GAIN*U_MATCH_LEVEL;
 if (U_BEAM_ENABLED < 0.5) return steady;
 if (pulsed) return calibration_beam_emission(pos)*U_MATCH_LEVEL;
 return steady*U_MATCH_RATIO;
}
`
		return strings.Replace(header, "vec4 beamplay(ivec2 pos)", match+"vec4 beamplay(ivec2 pos)", 1)
	}
	wrapper := `vec3 beam_emission(ivec2 pos) {
 vec4 field = texelFetch(tex0,pos,0);
 if (U_BEAM_ENABLED < 0.5 || pos.x >= textureSize(tex0,0).x/2) return field.rgb*U_BEAM_GAIN*field.a;
 return calibration_beam_emission(pos)*field.a;
}
`
	return strings.Replace(header, "vec4 beamplay(ivec2 pos)", wrapper+"vec4 beamplay(ivec2 pos)", 1)
}
func (s Spec) Emission(msc uint64, y float64, row int, pulse bool) float64 {
	b := 1 / (s.FPH.Float64() * s.Gain)
	if !pulse {
		return Fractions[row] / s.FPH.Float64()
	}
	rgb := beamref.RGB{b, b, b}
	return beamref.Emit(beamref.History{rgb, rgb, rgb}, clock.Phase(msc, s.FPH), y, s.FPH.Float64(), s.Gain)[0] * Fractions[row]
}

// MatchPatch returns 1 for the left T4 match patch, 2 for the right, else 0.
// The match pattern compares one pulsed patch with one steady patch.
// Square patches, side by side with a gap, centred below the OSD.
func MatchPatch(x, y, w, h int) int {
	size := min(w*3/10, h*6/10)
	gap := size / 4
	top := (h - size) / 2
	left := w/2 - gap/2 - size
	if y < top || y >= top+size {
		return 0
	}
	switch {
	case x >= left && x < left+size:
		return 1
	case x >= w/2+gap/2 && x < w/2+gap/2+size:
		return 2
	}
	return 0
}
