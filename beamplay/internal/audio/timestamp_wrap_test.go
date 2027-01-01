package audio

import (
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

// Sparse sound packets cover a transport-counter epoch without encoding a
// day's worth of samples. Each AAC block is 128 seconds after the previous
// block, while its samples still describe 128 ms of sound.
func TestTransportTimestampWrap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse.ts")
	out, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-y",
		"-f", "lavfi", "-i", "sine=r=8000:d=100", "-af", "asetpts=PTS*1000",
		"-c:a", "aac", "-threads", "1", "-mpegts_copyts", "1", "-muxdelay", "0",
		"-avoid_negative_ts", "disabled", path).CombinedOutput()
	if err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var previous, last float64
	for n := 0; ; n++ {
		b, err := d.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pts := b.PTS
		b.Close()
		if n > 1 && (pts < previous || math.Abs(pts-previous-128) > 0.001) {
			t.Fatalf("block %d: timestamp %v after %v, want another 128 seconds", n, pts, previous)
		}
		previous, last = pts, pts
	}
	if last < 99000 {
		t.Fatalf("fixture ended at %v, did not cross the wrap", last)
	}
	if err := d.Seek(0); err != nil {
		t.Fatal(err)
	}
	b, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.PTS > 128 {
		t.Fatalf("rewind retained old epoch: %v", b.PTS)
	}
}
