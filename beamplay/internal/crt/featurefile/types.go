// Package featurefile reads editable feature metadata without GPU dependencies.
package featurefile

// Uniform describes contiguous components in one logical pass. Pass is a mode,
// not a new GPU submission: horizontal reuses scanline; match and decay reuse beam.
// Width preserves the original vector swizzles as well as scalar reads.
type Uniform struct {
	Name, GLSL, Pass string
	Slot, Width      int
	HostOnly         bool // read by the C dispatcher rather than the GLSL
}
type SharedKey struct{ Key, Reason string }

// Summary is the six single-line sentences above a feature's code.
type Summary struct {
	Idea, Why, Settings, Run, Check, Unknown string
}

type Documentation struct {
	Idea, Why, Where, Run, Check, Unknown string
}

// ShaderFile is a source unit in one existing program, not a GPU pass.
// Entries retain the existing vec4 name(ivec2 pos) dispatch functions.
// Borrowed and Exception record legacy departures from the feature-file standard.
type ShaderFile struct {
	File, Stage     string
	Order           int
	Entries         []string
	Reference, Test string   // internal package:symbol; checked against Go declarations
	Borrowed        []string // generated uniform names owned by other features
	Exception       string
}

type Feature struct {
	Shaders     []ShaderFile
	Precedence  string
	Name        string
	Keys        []string
	SharedKeys  []SharedKey
	Uniforms    []Uniform
	Uses        []string // named uniforms owned by another feature
	DraftFields []string // Documentation field names still awaiting fact-checking.
	Summary     Summary
	Doc         Documentation
}
