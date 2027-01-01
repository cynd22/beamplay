package crt_test

import (
	"beamplay/shaders"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Version 1 metadata uses ordinary // comments, including continuation lines.
// Strip it with the same comment rule as GLSL prose; the fixture stays untouched.
var shaderComments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
var shaderSpace = regexp.MustCompile(`\s+`)
var functionStart = regexp.MustCompile(`(?m)^(?:float|bool|vec[234])\s+([A-Za-z_]\w*)\s*\([^;{}]*\)\s*\{`)
var panelEmitterBlocks = regexp.MustCompile(`(?ms)^#ifndef BP_NO_PANEL_EMITTERS\n.*?^#endif\n`)

// The fixture was recorded from the assembled native and look headers at
// 578a731 (a commit in the unpublished development history), before the
// shader was split into files. Each signature/body has its own hash. Top-level
// declarations, prototypes and defines retain their relative order. Only
// whole function definitions may move: expressions, statements, constants,
// signatures and preprocessor paths inside a function must stay identical.
// The separately proved flash extraction is undone by three explicit call-site
// substitutions below before comparing to that SAME fixture. No arithmetic
// normalization, tolerance, or fixture regeneration is allowed. The separate
// halo change similarly reverses only argument plumbing and moves its identical
// initializer back to the original global position before checking hashes.
// Comments and whitespace are removed; named uniform aliases are not expanded.
func TestShaderTokensUnchanged(t *testing.T) {
	data, err := os.ReadFile("testdata/shader-tokens-578a731.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	// The resize fix intentionally replaces only the window-resize footprint/integration.
	// Pin that new function separately; retain the original fixture for every
	// other function, including both PQ helpers and the fullscreen shaders.
	want["look"]["look_scale"] = "017ed84ed85cde64a4f8b9f80888fe6e99d43a20e78914e2d85b8349b5909498"
	const skirt = "look_spot_skirt"
	skirtUnits := shaderUnits(t, shaders.LookHeader())
	if got := skirtUnits[skirt]; got != "47f4a618383f5d43fa119af010645c68ac55885e7692c15da62e2ec7f452f233" {
		t.Errorf("look/%s tokens changed: got %s", skirt, got)
	}
	for stage, source := range map[string]string{"native": shaders.Header(), "look": shaders.LookHeaderWithoutSkirt()} {
		if stage == "native" {
			// The generic grille and narrow-spot corrections have behaviour
			// tests. Keep all original function tokens pinned around them.
			generic := regexp.MustCompile(`(?ms)^#ifndef BP_LEGACY_BEAM\n.*?^#endif // BP_LEGACY_BEAM\n`)
			if len(generic.FindAllStringIndex(source, -1)) != 6 {
				t.Fatal("unexpected number of generic beam correction blocks")
			}
			source = generic.ReplaceAllString(source, "")
		}
		for _, definition := range []string{
			"#define U_SPOT_SKIRT_FRAME q0.xyzw\n",
			"#define U_SPOT_SKIRT_DIRECTION q1.xy\n",
			"#define U_SPOT_SKIRT_WEIGHT q1.z\n",
		} {
			name := strings.Fields(definition)[1]
			if strings.Count(source, definition) != 1 || strings.Count(shaderComments.ReplaceAllString(source, ""), name) != 1 {
				t.Fatalf("unexpected non-skirt use or definition of %s", name)
			}
			source = strings.Replace(source, definition, "", 1)
		}
		// The opt-in emitter entry and its geometry helpers are absent in the
		// comparison build. All original functions and layouts stay pinned.
		if blocks := len(panelEmitterBlocks.FindAllStringIndex(source, -1)); (stage == "native" && blocks != 2) || (stage == "look" && blocks != 0) {
			t.Fatalf("%s: unexpected emitter code blocks: %d", stage, blocks)
		}
		source = panelEmitterBlocks.ReplaceAllString(source, "")
		for _, definition := range []string{"#define U_EMITTER_X p3.xyz\n", "#define U_EMITTER_Y p4.xyz\n"} {
			if strings.Count(source, definition) != 1 || strings.Count(shaderComments.ReplaceAllString(source, ""), strings.Fields(definition)[1]) != 1 {
				t.Fatalf("%s: unexpected emitter definition or use: %q", stage, definition)
			}
			source = strings.Replace(source, definition, "", 1)
		}
		// These aliases belong only to the separately constructed calibration
		// header. Require their exact definitions and no production reads before
		// excluding them from the pre-calibration declarations baseline.
		for _, definition := range []string{
			"#define U_DECAY_PAN_POSITION p2.x\n",
			"#define U_DECAY_PAN_STEP p2.y\n",
		} {
			name := strings.Fields(definition)[1]
			if strings.Count(source, definition) != 1 || strings.Count(shaderComments.ReplaceAllString(source, ""), name) != 1 {
				t.Fatalf("unexpected production use or definition of calibration input %s", name)
			}
			source = strings.Replace(source, definition, "", 1)
		}
		units := shaderUnitTokens(t, source)
		if stage == "native" {
			// The history optimization gates only the two newer history reads with decay on.
			// Restore exactly those predicates; the same original hashes still
			// pin every other assembled token, including all light arithmetic.
			for _, change := range [][2]string{
				{"boolneed1=tube<start+1.0+m&&(tail||tube+U_BEAM_FPH>start-m);", "boolneed1=tail||(tube<start+1.0+m&&tube+U_BEAM_FPH>start-m);"},
				{"boolneed0=tube+U_BEAM_FPH<start+1.0+m&&(tail||tube+2.0*U_BEAM_FPH>start-m);", "boolneed0=tail||(tube+U_BEAM_FPH<start+1.0+m&&tube+2.0*U_BEAM_FPH>start-m);"},
			} {
				if strings.Count(units["beam_emission"], change[0]) != 1 {
					t.Fatal("unexpected history fetch predicate")
				}
				units["beam_emission"] = strings.Replace(units["beam_emission"], change[0], change[1], 1)
			}
			// The output fix changes only the non-finite fallback. Restore that exact
			// statement so all finite arithmetic retains the original token gate.
			from := "if(isnan(nits[ch])||isinf(nits[ch]))nits[ch]=0.0;"
			if strings.Count(units["physical_nits"], from) != 1 {
				t.Fatal("unexpected non-finite fallback statement")
			}
			units["physical_nits"] = strings.Replace(units["physical_nits"], from,
				"if(isnan(nits[ch])||isinf(nits[ch]))nits[ch]=BP_HEADROOM*U_PEAK_NITS;", 1)
			if strings.Contains(units["halo_nits"], "vec3halo_nits(ivec2pos,vec3halo_grille)") {
				restoreHaloTokens(t, units)
			}
			if _, extracted := units["decay_light"]; extracted {
				restoreFlashTokens(t, units)
			}
		}
		got := map[string]string{}
		for name, tokens := range units {
			got[name] = shaderHash(tokens)
		}
		for name, hash := range want[stage] {
			if got[name] != hash {
				t.Errorf("%s/%s tokens changed: got %s want %s", stage, name, got[name], hash)
			}
		}
		for name := range got {
			if want[stage][name] == "" {
				t.Errorf("%s adds %s", stage, name)
			}
		}
	}
}

func TestGlassHaloShaderTokens(t *testing.T) {
	// TestShaderTokensUnchanged continues to pin both legacy headers. The
	// glass kernel's separate program contains only its three functions
	// and its own uniform aliases.
	source := shaders.GlassHaloHeader()
	for _, definition := range []string{
		"#define U_GLASS_HALO_RADIUS_0 q0.xyzw\n",
		"#define U_GLASS_HALO_RADIUS_1 q1.xyzw\n",
		"#define U_GLASS_HALO_RADIUS_2 q2.xyzw\n",
		"#define U_GLASS_HALO_WEIGHT_0 q3.xyzw\n",
		"#define U_GLASS_HALO_WEIGHT_1 q4.xyzw\n",
		"#define U_GLASS_HALO_WEIGHT_2 q5.xyzw\n",
		"#define U_GLASS_HALO_SCALE q6.x\n",
	} {
		if strings.Count(source, definition) != 1 {
			t.Fatalf("unexpected glass halo alias definition %q", definition)
		}
		source = strings.Replace(source, definition, "", 1)
	}
	want := map[string]string{
		"@declarations":   shaderHash(""),
		"glass_halo_tap":  "3ebb27d6f1a0ca4f13b1dc2f0050f23b3c8f3ed1efbae1edc4f774b85d180d36",
		"glass_halo_band": "3d72b8b449c853541952f3396a07d91689cee3b6f2e518b909a9278724decafd",
		"look_glass_halo": "d62c3ca6db48e423099b199fb380c81777e74049f787a01f9356aa576775d8dd",
	}
	if got := shaderUnits(t, source); !reflect.DeepEqual(got, want) {
		t.Fatalf("glass halo tokens changed: got %v want %v", got, want)
	}
}

func shaderHash(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(shaderSpace.ReplaceAllString(text, ""))))
}

func shaderUnits(t *testing.T, source string) map[string]string {
	out := map[string]string{}
	for name, tokens := range shaderUnitTokens(t, source) {
		out[name] = shaderHash(tokens)
	}
	return out
}

func shaderUnitTokens(t *testing.T, source string) map[string]string {
	t.Helper()
	source = shaderComments.ReplaceAllString(source, "")
	out := map[string]string{}
	rest := ""
	end := 0
	for _, m := range functionStart.FindAllStringSubmatchIndex(source, -1) {
		rest += source[end:m[0]]
		depth := 1
		end = m[1]
		for depth > 0 && end < len(source) {
			switch source[end] {
			case '{':
				depth++
			case '}':
				depth--
			}
			end++
		}
		if depth != 0 {
			t.Fatal("unbalanced shader function")
		}
		name := source[m[2]:m[3]]
		if out[name] != "" {
			t.Fatalf("duplicate shader function %s", name)
		}
		out[name] = shaderSpace.ReplaceAllString(source[m[0]:end], "")
	}
	rest += source[end:]
	out["@declarations"] = shaderSpace.ReplaceAllString(rest, "")
	return out
}

// Guard the proof itself: body changes, signature changes, top-level declaration
// changes, omitted and extra functions must fail; whole-function moves may pass.
func TestShaderIdentityComparison(t *testing.T) {
	original := "const float X = 1.0;\nfloat a(float x) { return x+1.0; }\nfloat b(float x) { return a(x)*2.0; }\n"
	same := `// Example
// Idea: A comment can contain float fake(float x) { return x*99.0; }.
// Why: Comments do not affect tokens.
// Settings: There are no real settings here.
// Turn it on: Read the original functions.
// Proof: Compare the unchanged token hashes.
// Not known: This is only a guard fixture.
const float X = 1.0;
float b(float x) { return a(x)*2.0; }
float a(float x) { return x+1.0; }
// Details (beamplay-feature: 2)
// idea: draft
//   float fake(float x) { return x*99.0; }
// end-beamplay-feature
`
	if !reflect.DeepEqual(shaderUnits(t, original), shaderUnits(t, same)) {
		t.Fatal("whole-function reorder rejected")
	}
	for _, changed := range []string{
		"const float X=2.0;\nfloat a(float x){return x+1.0;}\nfloat b(float x){return a(x)*2.0;}",
		"const float X=1.0;\nfloat a(float x){return 1.0+x;}\nfloat b(float x){return a(x)*2.0;}",
		"const float X=1.0;\nfloat a(vec3 x){return x+1.0;}\nfloat b(float x){return a(x)*2.0;}",
		"const float X=1.0;\nfloat a(float x){return x+1.0;}",
		original + "float c(float x){return x;}\n",
	} {
		if reflect.DeepEqual(shaderUnits(t, original), shaderUnits(t, changed)) {
			t.Errorf("changed program accepted: %s", changed)
		}
	}
}

// Inverse of the separately committed flash extraction. Read each helper's
// actual body; verify its exact interface, and put its tokens back at the
// original call site. Any changed expression still changes the original hash.
func restoreFlashTokens(t *testing.T, units map[string]string) {
	t.Helper()
	body := func(name, signature string) string {
		code := units[name]
		if !strings.HasPrefix(code, signature+"{") || !strings.HasSuffix(code, "}") {
			t.Fatalf("unexpected extracted interface for %s", name)
		}
		delete(units, name)
		return strings.TrimSuffix(strings.TrimPrefix(code, signature+"{"), "}")
	}
	substitute := func(code, call, replacement string) string {
		if strings.Count(code, call) != 1 {
			t.Fatalf("expected exactly one extraction site %s", call)
		}
		return strings.Replace(code, call, replacement, 1)
	}
	pulse := body("pulse_light", "floatpulse_light(floatt,floate,floats,floatlen)")
	minimum := body("minflash_light", "floatminflash_light(floatt,floate,floats)")
	decay := body("decay_light", "floatdecay_light(floatt,floate,floats,floattau)")
	minimum = substitute(minimum, "returnpulse_light(t,e,s,len);", pulse)
	flash := substitute(units["flash_light"], "if(tau>0.0)returndecay_light(t,e,s,tau);", "if(tau>0.0){"+decay+"}")
	units["flash_light"] = substitute(flash, "returnminflash_light(t,e,s);", minimum)
}

// Inverse of the separately committed global-to-parameter change. Remove only
// the new argument plumbing and put the identical initializer back in its old
// global position; the original arithmetic tokens must still match 578a731.
func restoreHaloTokens(t *testing.T, units map[string]string) {
	t.Helper()
	substitute := func(name, from, to string) {
		if strings.Count(units[name], from) != 1 {
			t.Fatalf("expected exactly one halo interface site %s/%s", name, from)
		}
		units[name] = strings.Replace(units[name], from, to, 1)
	}
	substitute("halo_nits", "vec3halo_nits(ivec2pos,vec3halo_grille)", "vec3halo_nits(ivec2pos)")
	substitute("physical_nits", "vec3physical_nits(vec3emission,ivec2pos,vec3halo_grille)", "vec3physical_nits(vec3emission,ivec2pos)")
	substitute("physical_nits", "halo_nits(pos,halo_grille)", "halo_nits(pos)")
	substitute("output_code", "vec3output_code(vec3emission,ivec2pos,vec3halo_grille)", "vec3output_code(vec3emission,ivec2pos)")
	substitute("output_code", "physical_nits(emission,pos,halo_grille)", "physical_nits(emission,pos)")
	substitute("beamplay", "halo_nits(pos,halo_grille)", "halo_nits(pos)")
	substitute("beamplay", "output_code(light,pos,halo_grille)", "output_code(light,pos)")
	substitute("beamplay", "vec4beamplay(ivec2pos){vec3halo_grille=vec3(1.0);", "vec4beamplay(ivec2pos){")
	units["@declarations"] += "vec3halo_grille=vec3(1.0);"
}
