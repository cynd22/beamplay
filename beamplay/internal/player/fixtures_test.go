package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestPhase0ClipExists(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "beamplay", "internal", "player")
	clips := filepath.Join(root, "phase0", "clips")
	for _, dir := range []string{work, clips} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(clips, "fixture.mkv"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	if got := phase0Clip(t, "fixture.mkv"); got != "../../../phase0/clips/fixture.mkv" {
		t.Fatalf("clip path %q", got)
	}
}

func TestPhase0ClipsFailBeforeGPU(t *testing.T) {
	// Run the actual tests in an empty checkout-shaped directory. Even on a
	// worker without Vulkan, every failure must name the clip and remedy,
	// without reaching GPU creation or waiting for worker metadata.
	tests := []string{
		"TestPictureWorkerReportsNaturalEOF",
		"TestPictureWorkerSeekToEndKeepsAPicture",
		"TestRenderAVMatchesCompatAndHonoursCancel",
		"TestDVDTubeCost4K",
		"TestTrackSwitchTiming",
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.run=^("+strings.Join(tests, "|")+")$")
	cmd.Dir = filepath.Join(t.TempDir(), "beamplay", "internal", "player")
	if err := os.MkdirAll(cmd.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	missingSwitchFile := filepath.Join(cmd.Dir, "missing-switch.mkv")
	// Exercise missing-file failures even in the worker tier. Every selected
	// case must fail its fixture check before it could create a GPU.
	cmd.Env = append(os.Environ(), "BEAMPLAY_NO_GPU=0", "BEAMPLAY_COST_TESTS=1", "BEAMPLAY_SWITCH_FILE="+missingSwitchFile)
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
	if strings.Count(text, "generate from beamplay/: "+makePhase0Clips) != len(tests)-1 ||
		strings.Count(text, "test clip ../../../phase0/clips/") != len(tests)-1 ||
		!strings.Contains(text, "BEAMPLAY_SWITCH_FILE "+missingSwitchFile) ||
		!strings.Contains(text, "set it to an existing media file") ||
		strings.Contains(text, "Vulkan") || strings.Contains(text, "vulkan") {
		t.Fatalf("expected a clip path and generation command before GPU creation for each test:\n%s", out)
	}
}
