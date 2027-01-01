// Command generate writes feature documentation and shader uniform definitions.
// It keeps Go, C and GLSL layouts derived from the same embedded metadata.
// Sources live in shaders/; the crt package renders the derived artifacts.
// From beamplay/, run go generate ./internal/crt, then go test ./internal/crt.
// Passing staleness tests means the generated files match their sources.
// Generation alone does not verify GPU pixels or display appearance.
package main

import (
	"beamplay/internal/crt"
	"os"
	"path/filepath"
)

func main() {
	// go generate runs in internal/crt.
	for path, data := range crt.Artifacts() {
		if err := os.WriteFile(filepath.Join("../..", path), data, 0644); err != nil {
			panic(err)
		}
	}
}
