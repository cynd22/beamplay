package present

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectStartupRejectsAmbiguousOrIncompleteInventory(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "kms-startup")
	flags, err := exec.Command("pkg-config", "--cflags", "--libs", "sdl3", "libplacebo", "vulkan", "wayland-client", "libdrm").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-O1", "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections", "-o", bin, "testdata/kms_startup.c"}
	args = append(args, strings.Fields(string(flags))...)
	if out, err := exec.Command("cc", append(args, "-lm", "-lpthread")...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"duplicate", "devices", "displays", "modes", "planes", "supported", "format-count", "formats", "unique", "other-device"} {
		t.Run(name, func(t *testing.T) {
			if out, err := exec.Command(bin, name).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

func TestWrongRefreshDoesNotGuessConnector(t *testing.T) {
	c, _ := NewVblankClock(1e9 / 240)
	err := c.Observe(vblankSample(1, 60))
	if err == nil || strings.Contains(err.Error()+c.reason+errVblankPeriod.Error(), "DP-1") {
		t.Fatalf("%v, %s", err, c.reason)
	}
}
