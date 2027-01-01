package featurefile

import (
	"strings"
	"testing"
	"testing/fstest"
)

const example = `// Example
// Idea: Explain the effect.
// Why: Explain its purpose.
// Settings: Name its settings.
// Turn it on: Enable the example.
// Proof: Name the checks.
// Not known: State its limits.

vec4 example(ivec2 pos) { return vec4(U_EXAMPLE); }

` + Start + Legend + `// feature-order: 1
// part: 1
// keys: example
// shared-key: setting=other reason=The other feature owns it.
// uniform: name=Example glsl=U_EXAMPLE pass=beam slot=0 width=1 host_only=false
// uses: Other
// precedence:
// idea: reviewed
//   First line: punctuation stays literal.
//
//     Indentation and trailing spaces stay too.
// why: draft
//   Why.
// where: reviewed
//   Here.
// run: reviewed
//   Run.
// check: draft
//   Check.
// unknown: reviewed
//   Unknown.
// stage: native
// order: 10
// entries: example
// borrowed: U_OTHER
// reference: budget:Clamp
// test: gpu:TestClampCounterAndEncodedCeiling
// exception:
// end-beamplay-feature
`

func TestParsePreservesText(t *testing.T) {
	r, err := Parse("example.glsl", []byte(strings.Replace(example, "spaces stay too.", "spaces stay too.  ", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Feature.Doc.Idea != "First line: punctuation stays literal.\n\n  Indentation and trailing spaces stay too.  " {
		t.Fatalf("changed prose: %q", r.Feature.Doc.Idea)
	}
	if strings.Join(r.Feature.DraftFields, ",") != "Why,Check" {
		t.Fatalf("draft fields: %v", r.Feature.DraftFields)
	}
	if r.Feature.Summary != (Summary{"Explain the effect.", "Explain its purpose.", "Name its settings.", "Enable the example.", "Name the checks.", "State its limits."}) {
		t.Fatalf("changed summary: %+v", r.Feature.Summary)
	}
	// Shader text is outside the metadata grammar, including comment-like strings.
	if _, err := Parse("example.glsl", []byte(strings.Replace(example, Start, "not parsed as metadata\n"+Start, 1))); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsBrokenMetadata(t *testing.T) {
	cases := map[string]string{
		"missing block":           strings.Replace(example, Start, "", 1),
		"wrong version":           strings.Replace(example, "beamplay-feature: 2", "beamplay-feature: 1", 1),
		"no end":                  strings.Replace(example, End, "", 1),
		"missing name":            strings.TrimPrefix(example, "// Example\n"),
		"duplicate key":           strings.Replace(example, "// keys: example", "// keys: example\n// keys: again", 1),
		"unknown key":             strings.Replace(example, "// keys: example", "// typo: example", 1),
		"bad comment":             strings.Replace(example, "// keys: example", "keys: example", 1),
		"missing separator":       strings.Replace(example, "// keys: example", "// keys:example", 1),
		"scalar continuation":     strings.Replace(example, "// keys: example", "// keys: example\n//   unexpected", 1),
		"orphan continuation":     strings.Replace(example, Legend, Legend+"//   orphan\n", 1),
		"feature zero":            strings.Replace(example, "feature-order: 1", "feature-order: 0", 1),
		"part zero":               strings.Replace(example, "part: 1", "part: 0", 1),
		"bad integer":             strings.Replace(example, "order: 10", "order: ten", 1),
		"invalid quote":           strings.Replace(example, "keys: example", "keys: \"unfinished", 1),
		"bad stage":               strings.Replace(example, "stage: native", "stage: other", 1),
		"order zero":              strings.Replace(example, "order: 10", "order: 0", 1),
		"empty name":              strings.Replace(example, "// Example\n", "// \n", 1),
		"empty doc":               strings.Replace(example, "//   Why.\n", "", 1),
		"bad draft status":        strings.Replace(example, "why: draft", "why: maybe", 1),
		"missing proof":           strings.Replace(example, "test: gpu:TestClampCounterAndEncodedCeiling", "test:", 1),
		"missing reference":       strings.Replace(example, "reference: budget:Clamp", "reference:", 1),
		"shared old label":        strings.Replace(example, "setting=other", "key"+"=other", 1),
		"shared reason absent":    strings.Replace(example, "setting=other reason=The other feature owns it.", "setting=other", 1),
		"shared inline":           strings.Replace(example, "shared-key: setting=other reason=The other feature owns it.", "shared-key: other", 1),
		"uniform fields absent":   strings.Replace(example, "name=Example glsl=U_EXAMPLE pass=beam slot=0 width=1 host_only=false", "name=Example glsl=U_EXAMPLE", 1),
		"uniform slot invalid":    strings.Replace(example, "slot=0", "slot=zero", 1),
		"uniform bool invalid":    strings.Replace(example, "host_only=false", "host_only=FALSE", 1),
		"not a shader":            strings.Replace(example, "stage: native", "stage: none", 1),
		"no legend":               strings.Replace(example, Legend, "", 1),
		"duplicate details":       strings.Replace(example, Start, Start+Start, 1),
		"code after details":      example + "void misplaced() {}\n",
		"inline details":          strings.Replace(example, "\n\n"+Start, Start, 1),
		"missing summary":         strings.Replace(example, "// Why: Explain its purpose.\n", "", 1),
		"wrapped summary":         strings.Replace(example, "// Why: Explain its purpose.\n", "// Why: Explain\n// its purpose.\n", 1),
		"wrong summary label":     strings.Replace(example, "// Proof:", "// Check:", 1),
		"empty summary":           strings.Replace(example, "Explain its purpose.", "", 1),
		"punctuation alone":       strings.Replace(example, "Explain its purpose.", ".", 1),
		"unfinished summary":      strings.Replace(example, "Explain its purpose.", "Explain its purpose", 1),
		"uniform unlabelled":      strings.Replace(example, "name=Example glsl=U_EXAMPLE pass=beam slot=0 width=1 host_only=false", "Example U_EXAMPLE beam 0 1 false", 1),
		"uniform unknown label":   strings.Replace(example, "width=1", "size=1", 1),
		"uniform duplicate label": strings.Replace(example, "width=1", "slot=1", 1),
		"uniform continuation":    strings.Replace(example, "host_only=false\n", "host_only=false\n//   unexpected\n", 1),
		"shared duplicate":        strings.Replace(example, "// uses:", "// shared-key: setting=other reason=Another reason.\n// uses:", 1),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse("example.glsl", []byte(data)); err == nil || !strings.Contains(err.Error(), "example.glsl:") {
				t.Fatalf("expected file-specific error, got %v", err)
			}
		})
	}
}

func TestLoadGroupsPartsAndRejectsDisagreement(t *testing.T) {
	first := strings.Replace(example, "part: 1", "part: 2", 1)
	second := strings.Replace(example, "order: 10", "order: 20", 1)
	files := fstest.MapFS{"a.glsl": {Data: []byte(first)}, "z.glsl": {Data: []byte(second)}, "uniforms.glsl": {Data: []byte("generated")}}
	table, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(table) != 1 || len(table[0].Shaders) != 2 || table[0].Shaders[0].File != "z.glsl" {
		t.Fatalf("lost feature/part order: %+v", table)
	}
	for name, change := range map[string]string{
		"different name":         strings.Replace(first, "// Example\n", "// Different\n", 1),
		"different summary":      strings.Replace(first, "Explain the effect.", "Explain another effect.", 1),
		"different prose":        strings.Replace(first, "//   Why.", "//   Changed.", 1),
		"different draft":        strings.Replace(first, "why: draft", "why: reviewed", 1),
		"different slots":        strings.Replace(first, "slot=0", "slot=1", 1),
		"different owner":        strings.Replace(first, "keys: example", "keys: other", 1),
		"duplicate part":         strings.Replace(first, "part: 2", "part: 1", 1),
		"missing part":           strings.Replace(first, "part: 2", "part: 3", 1),
		"missing feature":        strings.Replace(first, "feature-order: 1", "feature-order: 3", 1),
		"duplicate feature name": strings.Replace(strings.Replace(first, "feature-order: 1", "feature-order: 2", 1), "part: 2", "part: 1", 1),
	} {
		t.Run(name, func(t *testing.T) {
			files["a.glsl"] = &fstest.MapFile{Data: []byte(change)}
			if _, err := Load(files); err == nil {
				t.Fatal("accepted inconsistent features")
			}
		})
	}
	if _, err := Load(fstest.MapFS{}); err == nil {
		t.Fatal("accepted empty registry")
	}
}

func TestDescriptorIsNotShader(t *testing.T) {
	descriptor := strings.Replace(strings.Replace(example, "vec4 example(ivec2 pos) { return vec4(U_EXAMPLE); }\n", "", 1), "stage: native", "stage: none", 1)
	descriptor = strings.Replace(descriptor, "order: 10", "order: 0", 1)
	descriptor = strings.Replace(descriptor, "entries: example", "entries:", 1)
	descriptor = strings.Replace(descriptor, "borrowed: U_OTHER", "borrowed:", 1)
	if _, err := Parse("cpu.feature", []byte(strings.Replace(descriptor, Start, "vec4 unused;\n"+Start, 1))); err == nil {
		t.Fatal("accepted GLSL body in a CPU descriptor")
	}
	files := fstest.MapFS{"cpu.feature": {Data: []byte(descriptor)}}
	table, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(table) != 1 || table[0].Shaders != nil || len(table[0].Uniforms) != 1 {
		t.Fatalf("invalid CPU feature: %+v", table)
	}
	files["extra.glsl"] = &fstest.MapFile{Data: []byte(strings.Replace(example, "part: 1", "part: 2", 1))}
	if _, err := Load(files); err == nil {
		t.Fatal("accepted CPU descriptor mixed with a shader")
	}
}

func TestLabelledUniformFieldsMayReorder(t *testing.T) {
	ordered, err := Parse("example.glsl", []byte(example))
	if err != nil {
		t.Fatal(err)
	}
	reordered, err := Parse("example.glsl", []byte(strings.Replace(example,
		"name=Example glsl=U_EXAMPLE pass=beam slot=0 width=1 host_only=false",
		"slot=0 host_only=false name=Example width=1 glsl=U_EXAMPLE pass=beam", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if len(reordered.Feature.Uniforms) != 1 || reordered.Feature.Uniforms[0] != ordered.Feature.Uniforms[0] {
		t.Fatal("field order changed the uniform contract")
	}
}
