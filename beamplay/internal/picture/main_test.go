package picture

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// env.sh puts Go's build work under the module. Tests must make their
	// disposable fixtures outside it: cleanup opens the temporary parent,
	// and a changing go-build directory would invalidate every cached result.
	temporary, err := os.MkdirTemp("/tmp", "beamplay-picture-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TMPDIR", temporary); err != nil {
		panic(err)
	}
	result := m.Run()
	os.RemoveAll(temporary)
	os.Exit(result)
}

func TestPictureTestInputs(t *testing.T) {
	if os.Getenv("BEAMPLAY_NO_GPU") == "1" {
		t.Skip("GPU test inputs are unused in the worker tier")
	}
	if os.Getenv("BEAMPLAY_PICTURE_FIXTURE_PROBE") == "1" {
		t.Skip("missing-fixture subprocess uses an empty checkout")
	}
	// Read during m.Run: Go starts input logging after entering TestMain.
	// This records native/external input hashes in the actual test-cache key.
	if _, err := os.ReadFile("../../.cache/picture-test-inputs.json"); err != nil {
		t.Fatal("picture test inputs:", err, "; from beamplay/: python3 -I scripts/picture-test-inputs.py")
	}
}
