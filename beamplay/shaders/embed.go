// Package shaders embeds runtime-compiled libplacebo GLSL. There is no shader build step.
package shaders

import (
	"beamplay/internal/crt/featurefile"
	"embed"
	"sort"
	"strings"
)

//go:embed *.glsl *.feature
var files embed.FS

// Parse the embedded descriptions once, before either program is assembled.
var features = loadFeatures()

func loadFeatures() []featurefile.Feature {
	table, err := featurefile.Load(files)
	if err != nil {
		panic(err)
	}
	return table
}

// Features returns the shared feature contract; callers treat it as read-only.
func Features() []featurefile.Feature { return features }

const glassHaloFile = "glass_halo.glsl"

// Assemble once, before rendering. The skirt and glass gather use separate
// headers so existing passes keep their original shader source.
var baseUniforms, glassHaloUniforms = splitUniforms()
var nativeHeader = assemble("native", "")
var lookHeader = assemble("look", "")
var lookHeaderWithoutSkirt = assemble("look", "spot_skirt.glsl")
var glassHaloHeader = glassHaloUniforms + embeddedSource(glassHaloFile)

func embeddedSource(name string) string {
	data, err := files.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return runtimeSource(string(data))
}

func splitUniforms() (string, string) {
	var base, glass strings.Builder
	for line := range strings.SplitAfterSeq(embeddedSource("uniforms.glsl"), "\n") {
		if strings.HasPrefix(line, "#define U_GLASS_HALO_") {
			glass.WriteString(line)
		} else {
			base.WriteString(line)
		}
	}
	return base.String(), glass.String()
}

func assemble(stage, omit string) string {
	var b strings.Builder
	b.WriteString(baseUniforms)
	b.WriteByte('\n')
	var sources []featurefile.ShaderFile
	for _, f := range features {
		for _, s := range f.Shaders {
			if s.Stage == stage && s.File != omit && s.File != glassHaloFile {
				sources = append(sources, s)
			}
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Order < sources[j].Order })
	for _, source := range sources {
		b.WriteString(embeddedSource(source.File))
		b.WriteByte('\n')
	}
	return b.String()
}

func runtimeSource(source string) string {
	// A block comment or a preprocessor line splice can change where a
	// line comment ends. Keep such files verbatim instead of lexing GLSL.
	if strings.Contains(source, "/*") || strings.Contains(source, "\\\n") || strings.Contains(source, "\\\r\n") {
		return source
	}
	var b strings.Builder
	// libplacebo copies and scans this header on every dispatch. Keep
	// feature documentation in the files, but omit comment-only lines
	// from the runtime program. Retain newlines for compiler locations.
	for line := range strings.SplitAfterSeq(source, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			if strings.HasSuffix(line, "\n") {
				b.WriteByte('\n')
			}
		} else {
			b.WriteString(line)
		}
	}
	return b.String()
}

func Header() string { return nativeHeader }

// LookHeader is the per-source-frame look passes' assembled shader.
func LookHeader() string { return lookHeader }

// LookHeaderWithoutSkirt is compiled for the existing look passes. Only the
// skirt dispatch uses the header containing the optional skirt entry.
func LookHeaderWithoutSkirt() string { return lookHeaderWithoutSkirt }

// GlassHaloHeader is the source-picture glass halo gather's shader.
func GlassHaloHeader() string { return glassHaloHeader }
