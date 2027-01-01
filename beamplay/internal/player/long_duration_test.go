package player

import (
	"beamplay/internal/media"
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// End-of-file frame recovery and presentation targets must remain correct
// beyond ordinary file and counter lengths.
func TestResumeNear26HourEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long-end.mkv")
	// Three frames, with a 26-hour hold after the first: no large fixture.
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=s=32x32:r=24:d=0.125",
		"-vf", "setpts=PTS+gte(N\\,1)*93600/TB", "-fps_mode", "passthrough", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	d, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	end := d.Metadata().Duration
	if end < 26*time.Hour {
		t.Fatalf("fixture duration %v", end)
	}
	for _, target := range []time.Duration{end - time.Millisecond, end, end + 24*time.Hour} {
		if err := d.Seek(target); err != nil {
			t.Fatal(err)
		}
		if f, err := d.Next(); err != io.EOF {
			if f != nil {
				f.Close()
			}
			t.Fatalf("expected exhausted preroll at %v, got %v", target, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		f, err := lastFrame(ctx, d, target)
		cancel()
		if err != nil {
			t.Fatalf("last frame at %v: %v", target, err)
		}
		got := f.Metadata().Timestamp
		f.Close()
		if got < end-50*time.Millisecond || got >= end {
			t.Fatalf("resume at %v: last frame %v, file end %v", target, got, end)
		}
	}
}

// Presentation targets stay exact and strictly increase across 2^31, 2^32 and
// 2^53.
func TestFrameTargetsCross32BitBoundaries(t *testing.T) {
	for _, base := range []uint64{1<<31 - 8, 1<<32 - 8, 1<<53 - 8} {
		last := uint64(0)
		for i := uint64(0); i < 32; i++ {
			s := Snapshot{MSC: base + i, PresentID: base + i - 1}
			got := FrameTarget(&s, base+i+1, last)
			if want := base + i + 2; got != want || (last != 0 && got <= last) {
				t.Fatalf("MSC %d: target %d, want %d, last %d", s.MSC, got, want, last)
			}
			last = got
		}
	}
}
