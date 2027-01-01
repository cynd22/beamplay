package present

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The existing native window-operation fixture replaces every SDL operation;
// no SDL window, Vulkan device, compositor or display is created. Including
// the production translation unit lets this test make its fullscreen call
// fail without adding a production-only test hook.
func TestFailedFullscreenLeaveKeepsNativeState(t *testing.T) {
	native, err := filepath.Abs("native.c")
	if err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf(`#include %q
static bool fail_fullscreen(SDL_Window *w, bool on) { (void)w; (void)on; return false; }
int main(void) {
    bp_display d = {0};
    atomic_init(&d.pixel_size, ((uint64_t)3840 << 32) | 2160);
    atomic_init(&d.geometry_started, true);
    atomic_init(&d.windowed, 0);
    d.fullscreen = 1;
    d.target_output = 3;
    fixture_window_display = 3;
    struct bp_window_ops ops = fixture_window_ops;
    ops.set_fullscreen = fail_fullscreen;
    d.ops = &ops;
    int result = bp_display_set_fullscreen(&d, 0, 1280, 720);
    printf("leave failed: result=%%d fullscreen=%%d windowed=%%d restoring=%%d\n", result, d.fullscreen, atomic_load(&d.windowed), d.restoring);
    fixture_window_display = 4;
    int guard = display_check(&d, 0, "test");
    printf("foreign-output guard=%%d; want 16 while the SDL fullscreen change failed\n", guard);
    return result != 0 || !d.fullscreen || atomic_load(&d.windowed) || guard != 16;
}
`, native)
	dir := t.TempDir()
	src, bin := filepath.Join(dir, "fullscreen.c"), filepath.Join(dir, "fullscreen")
	if err := os.WriteFile(src, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	flags, err := exec.Command("pkg-config", "--cflags", "--libs", "sdl3", "libplacebo", "vulkan", "wayland-client", "libdrm").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections", "-o", bin, src}
	args = append(args, strings.Fields(string(flags))...)
	args = append(args, "-lm", "-lpthread")
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile native fixture: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("failed native call committed a windowed state: %v\n%s", err, out)
	}
}
