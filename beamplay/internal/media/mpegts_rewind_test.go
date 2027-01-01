package media

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSeekZeroPreservesFirstMPEGTSFrame(t *testing.T) {
	for _, offset := range []string{"0", "3600"} {
		t.Run(offset, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "start.ts")
			cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
				"-f", "lavfi", "-i", "testsrc2=s=32x32:r=24:d=2",
				"-c:v", "mpeg2video", "-g", "12", "-mpegts_copyts", "1", "-muxdelay", "0",
				"-avoid_negative_ts", "disabled", "-output_ts_offset", offset, path)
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
			initial := f.Metadata().Timestamp
			f.Close()
			if initial < -time.Microsecond || initial > time.Microsecond {
				t.Fatalf("fixture starts at normalized %v, want 0", initial)
			}
			if err := d.Seek(0); err != nil {
				t.Fatal(err)
			}
			f, err = d.Next()
			if err != nil {
				t.Fatal(err)
			}
			after := f.Metadata().Timestamp
			f.Close()
			if after-initial > time.Microsecond || initial-after > time.Microsecond {
				t.Errorf("first frame before seek=%v, after Seek(0)=%v; lost %v of the beginning", initial, after, after-initial)
			}
			// The ordinary open probes and rewinds automatically. It must
			// preserve the same first frame as the no-probe diagnostic.
			normal, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer normal.Close()
			f, err = normal.Next()
			if err != nil {
				t.Fatal(err)
			}
			openedAt := f.Metadata().Timestamp
			f.Close()
			if openedAt-initial > time.Microsecond || initial-openedAt > time.Microsecond {
				t.Errorf("ordinary Open starts at %v instead of %v (container origin %v)", openedAt, initial, normal.Metadata().Start.Round(time.Millisecond))
			}
		})
	}
}
