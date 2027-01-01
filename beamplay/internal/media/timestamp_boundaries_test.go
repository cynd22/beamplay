package media

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// All frames normalize to their expected position for negative, zero, 24-hour
// and near-wrap transport-stream origins.
func TestMPEGTSNegativeAndWrappedTimestamps(t *testing.T) {
	for _, offset := range []float64{-2, 0, 24*3600 - 1, float64(uint64(1)<<33)/90000 - 1} {
		t.Run(fmt.Sprintf("offset%.6f", offset), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wrap.ts")
			cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
				"-f", "lavfi", "-i", "color=s=32x32:r=24:d=3", "-c:v", "mpeg2video",
				"-mpegts_copyts", "1", "-muxdelay", "0", "-avoid_negative_ts", "disabled", "-output_ts_offset", fmt.Sprint(offset), path)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			d, err := OpenWithOptions(path, OpenOptions{Mode: Passthrough, DisableProbes: true})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			count := 0
			var first, last time.Duration
			for {
				f, err := d.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				got := f.Metadata().Timestamp
				f.Close()
				if count == 0 {
					first = got
				}
				want := float64(count) / 24
				if math.Abs(got.Seconds()-want) > .000002 {
					t.Fatalf("frame %d at %v, want %.9fs; container origin %v", count, got, want, d.Metadata().Start)
				}
				last = got
				count++
			}
			if count != 72 {
				t.Fatalf("decoded %d frames, want 72", count)
			}
			t.Logf("origin=%v duration=%v first=%v last=%v", d.Metadata().Start, d.Metadata().Duration, first, last)
		})
	}
}

// A zero-byte file cannot be opened as playable video.
func TestZeroLengthFileReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.mkv")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if d, err := Open(path); err == nil {
		d.Close()
		t.Fatal("zero-byte file was accepted as playable video")
	}
}

// A 2^32-second MP4 origin preserves wide raw timestamps and zero-based frame
// positions through Seek(0).
func TestMediaLargeTimestampOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large-origin.mp4")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=s=32x32:r=24:d=2", "-c:v", "mpeg4",
		"-output_ts_offset", "4294967296", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := d.Metadata().Start; got != time.Duration(1<<32)*time.Second {
		t.Fatalf("fixture origin %v, want 2^32 seconds", got)
	}
	if err := d.Seek(0); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 48; n++ {
		f, err := d.Next()
		if err != nil {
			t.Fatalf("frame %d: %v", n, err)
		}
		m := f.Metadata()
		f.Close()
		if m.PTS <= 1<<32 || math.Abs(m.Timestamp.Seconds()-float64(n)/24) > .000002 {
			t.Fatalf("frame %d: raw PTS %d normalized %v", n, m.PTS, m.Timestamp)
		}
	}
}
