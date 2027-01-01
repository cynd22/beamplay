package media

import (
	"beamplay/internal/testenv"
	"io"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// MPEG-TS stores a 33-bit 90 kHz timestamp, wrapping every 26h30m43.717689s.
// Tiny one-fps pictures make a 27-hour timeline quick to encode and decode. The
// expected timeline is known before muxing; FFmpeg must not turn the first
// wrap of a file starting at zero into a backwards media-time jump.
func TestMPEGTSFirstWrapAfter26Hours(t *testing.T) {
	testenv.RequireEncoder(t, "libx264")
	path := filepath.Join(t.TempDir(), "27hours.ts")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=s=32x32:r=1",
		"-frames:v", "97201", "-c:v", "libx264",
		"-threads", "1", "-preset", "ultrafast", "-tune", "zerolatency", "-bf", "0", "-g", "1",
		"-mpegts_copyts", "1", "-muxdelay", "0", "-avoid_negative_ts", "disabled", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var previous time.Duration
	for n := 0; n < 97201; n++ {
		f, err := d.Next()
		if err == io.EOF {
			t.Fatalf("only decoded %d frames", n)
		}
		if err != nil {
			t.Fatal(err)
		}
		m := f.Metadata()
		f.Close()
		want := time.Duration(n) * time.Second
		if m.Timestamp != want {
			t.Fatalf("frame %d: PTS %d became %v after %v; want %v on the 27h timeline", n, m.PTS, m.Timestamp, previous, want)
		}
		previous = m.Timestamp
	}
	for _, seconds := range []int{0, 1} {
		target := time.Duration(seconds) * time.Second
		if err := d.Seek(target); err != nil {
			t.Fatalf("seek %v: %v", target, err)
		}
		f, err := d.Next()
		if err != nil {
			t.Fatalf("read after seek %v: %v", target, err)
		}
		got := f.Metadata().Timestamp
		f.Close()
		if got != target {
			t.Fatalf("seek %v got %v", target, got)
		}
	}

}
