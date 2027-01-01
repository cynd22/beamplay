package crt

import "sort"

// ShaderFiles is the table's source order for an existing native or look program.
// The documentation and embedded assembler use the same parsed stage/order values.
func ShaderFiles(stage string) []ShaderFile {
	var out []ShaderFile
	for _, f := range Features {
		for _, s := range f.Shaders {
			if s.Stage == stage {
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}
