package media

import (
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Both the advertised duration and frame positions must describe the player's
// zero-based timeline. Merely shifting every packet cannot lengthen a clip.
func TestDurationIndependentOfTimestampOrigin(t *testing.T) {
	for _, offset := range []string{"0", "0.0416666666667", "3600"} {
		for _, ext := range []string{"mkv", "nut", "mp4"} {
			t.Run(ext+"/"+offset, func(t *testing.T) {
				codec := "ffv1"
				if ext == "mp4" {
					codec = "mpeg4"
				}
				path := filepath.Join(t.TempDir(), "offset."+ext)
				cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
					"-f", "lavfi", "-i", "color=s=16x16:r=24:d=2",
					"-c:v", codec, "-output_ts_offset", offset, path)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("fixture: %v: %s", err, out)
				}
				d, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				meta := d.Metadata()
				var first, last time.Duration
				count := 0
				for {
					f, err := d.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if count == 0 {
						first = f.Metadata().Timestamp
					}
					last = f.Metadata().Timestamp
					count++
					f.Close()
				}
				if count != 48 || math.Abs(first.Seconds()) > .001 || math.Abs(last.Seconds()-47.0/24) > .001 {
					t.Fatalf("fixture timeline: frames=%d first=%v last=%v", count, first, last)
				}
				t.Logf("start=%v duration=%v normalized first=%v last=%v", meta.Start, meta.Duration, first, last)
				if math.Abs(meta.Duration.Seconds()-2) > 1.0/24+.001 {
					t.Errorf("two seconds of pictures starting at position zero has duration %v, want about 2s", meta.Duration)
				}
			})
		}
	}
}
