package picture

import (
	"beamplay/internal/testenv"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPhase0ClipsFailBeforeGPU(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	// Run the actual tests in an empty checkout-shaped directory. Even on a
	// worker without Vulkan, every failure must name the clip and remedy,
	// without reaching GPU creation or waiting for worker metadata.
	tests := []string{"TestDebandGrainPerSourceFrame", "TestDrawPictureClears", "TestDrawPictureClampsTunedHorizontalSigma", "TestDVDTubeLetterboxIsBlack", "TestDVDTubeBarsArePQZero"}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Linux's self link starts exactly this test binary without making Go's
	// short-lived, in-module build filename a runtime cache dependency.
	exe = "/proc/self/exe"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.run=^("+strings.Join(tests, "|")+")$")
	cmd.Dir = filepath.Join(t.TempDir(), "beamplay", "internal", "picture")
	if err := os.MkdirAll(cmd.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Exercise missing-file failures even in the worker tier. Every selected
	// case must fail its fixture check before it could create a GPU.
	cmd.Env = append(os.Environ(), "BEAMPLAY_NO_GPU=0", "BEAMPLAY_PICTURE_FIXTURE_PROBE=1")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("missing clips hung the tests: %v\n%s", ctx.Err(), out)
	}
	if err == nil {
		t.Fatalf("tests passed without clips:\n%s", out)
	}
	text := string(out)
	for _, name := range tests {
		if !strings.Contains(text, "--- FAIL: "+name+" (") {
			t.Errorf("missing failure for %s:\n%s", name, out)
		}
	}
	if strings.Count(text, "generate from beamplay/: "+makePhase0Clips) != len(tests) ||
		strings.Count(text, "test clip ../../../phase0/clips/") != len(tests) ||
		strings.Contains(text, "Vulkan") || strings.Contains(text, "vulkan") {
		t.Fatalf("expected a clip path and generation command before GPU creation for each test:\n%s", out)
	}
}
