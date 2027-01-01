package present

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueSlotsSurviveManyDisplays(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "queue-slots")
	flags, err := exec.Command("pkg-config", "--cflags", "sdl3", "libplacebo", "vulkan", "wayland-client", "libdrm").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-O1", "-Wall", "-o", bin, "testdata/queue_slots.c"}, strings.Fields(string(flags))...)
	if out, err := exec.Command("cc", append(args, "-lpthread")...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"lifetimes", "recycled", "hole", "full"} {
		t.Run(name, func(t *testing.T) {
			if out, err := exec.Command(bin, name).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
