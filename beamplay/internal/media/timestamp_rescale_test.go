package media

import (
	"io"
	"math/big"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A representable result must not overflow while rescaling a valid FFmpeg
// time base. NUT preserves non-unit numerators (see the decoder test below).
func TestTimestampRescaleWideIntermediate(t *testing.T) {
	for _, pts := range []int64{0, 4163, 9_000_000, 9_500_000, -9_500_000, 8_640_000_000} {
		tb := Rate{1001, 100_000_000}
		want := new(big.Int).Mul(big.NewInt(pts), big.NewInt(tb.Num))
		want.Mul(want, big.NewInt(int64(time.Second)))
		want.Quo(want, big.NewInt(tb.Den))
		if !want.IsInt64() {
			t.Fatal("invalid test: expected timestamp does not fit time.Duration")
		}
		if got := timestamp(pts, tb); int64(got) != want.Int64() {
			t.Errorf("PTS %d at %s = %v, want %v", pts, tb, got, time.Duration(want.Int64()))
		}
	}
}

func TestDecodeNonunitNUTTimebase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonunit-timebase.nut")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=s=16x16:r=24:d=100",
		"-enc_time_base", "1001/100000000", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := OpenWithOptions(path, OpenOptions{Mode: Passthrough, DisableProbes: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Metadata().TimeBase != (Rate{1001, 100_000_000}) {
		t.Fatalf("fixture time base changed: %+v", d.Metadata())
	}
	var previous time.Duration
	for n := 0; ; n++ {
		f, err := d.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		m := f.Metadata()
		f.Close()
		if n > 0 && m.Timestamp <= previous {
			t.Fatalf("frame %d: increasing PTS %d became timestamp %v after %v", n, m.PTS, m.Timestamp, previous)
		}
		previous = m.Timestamp
	}
	if previous < 99*time.Second {
		t.Fatalf("100-second clip ends at %v", previous)
	}
}
