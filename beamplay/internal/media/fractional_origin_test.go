package media

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// FFmpeg exposes the container origin in whole microseconds, while the frame
// timestamp has a finer time base. Rounding that origin upward must not turn
// the real first frame into negative preroll that Seek(0) silently discards.
func TestFractionalOriginSeekZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fractional-origin.mp4")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=s=32x32:r=24:d=2", "-c:v", "mpeg4",
		"-output_ts_offset", "0.0416666666667", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := OpenWithOptions(path, OpenOptions{Mode: Passthrough, DisableProbes: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	initial := f.Metadata()
	f.Close()
	if initial.Timestamp < -time.Microsecond || initial.Timestamp > time.Microsecond {
		t.Fatalf("fixture starts at %v, not near zero", initial.Timestamp)
	}
	if err := d.Seek(0); err != nil {
		t.Fatal(err)
	}
	f, err = d.Next()
	if err != nil {
		t.Fatal(err)
	}
	after := f.Metadata()
	f.Close()
	if after.PTS != initial.PTS {
		t.Errorf("Seek(0) dropped first frame: PTS %d (%v) -> %d (%v); time base %s, origin %v",
			initial.PTS, initial.Timestamp, after.PTS, after.Timestamp, initial.TimeBase, d.Metadata().Start)
	}
}
