package picture

import (
	"os"
	"path/filepath"
	"testing"
)

const makePhase0Clips = "sh ../tools/phase0/make_patterns.sh ../phase0/clips"

// Check before starting a GPU or picture worker: a failed open in the worker
// reports media failure instead of sending the metadata some tests await.
func phase0Clip(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("../../../phase0/clips", name)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("test clip %s: %v; generate from beamplay/: %s", path, err, makePhase0Clips)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("test clip %s is not a regular file; generate from beamplay/: %s", path, makePhase0Clips)
	}
	return path
}
