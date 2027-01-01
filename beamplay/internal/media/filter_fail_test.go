package media

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A filter graph that fails to build must be torn down, so the next frame
// request rebuilds it (and fails the same way) instead of using a half-built
// graph whose sink was never configured (review finding 5).
func TestFailedFilterGraphIsNotReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=64x48:r=25", "-t", "1", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture encode: %v %s", err, out)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.mu.Lock()
	err = d.setFilter("nosuchfilter_bp")
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for i := 0; i < 4; i++ {
		f, err := d.Next()
		if err == nil {
			f.Close()
			t.Fatalf("request %d: frame through a filter that cannot be built", i)
		}
		if i == 0 {
			first = err.Error()
		} else if err.Error() != first {
			t.Fatalf("request %d: %v, first failure was %s (half-built graph reused)", i, err, first)
		}
	}
	if !strings.Contains(first, "decode") {
		t.Fatalf("unexpected first error %s", first)
	}
}
