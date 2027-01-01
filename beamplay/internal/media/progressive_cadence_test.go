package media_test

import (
	"beamplay/internal/clock"
	"beamplay/internal/media"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProgressiveFilmKeepsFilmCadence(t *testing.T) {
	checkProgressiveCadence(t, "320x240", 24, 4, 96)
}

func TestProgressivePALKeepsPALCadence(t *testing.T) {
	checkProgressiveCadence(t, "720x480", 25, 2, 100)
}

func checkProgressiveCadence(t *testing.T, size string, fps, seconds int, tube float64) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s", tool)
		}
	}
	path := filepath.Join(t.TempDir(), "progressive.avi")
	// The generator produces complete progressive pictures; no
	// field or telecine filter is used. AVI does not declare a field order.
	if output, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=s=%s:r=%d:d=%d", size, fps, seconds), "-c:v", "mpeg4",
		"-threads", "1", path).CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, output)
	}
	output, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_frames", "-show_entries", "frame=interlaced_frame", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Frames []struct {
			Interlaced int `json:"interlaced_frame"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(output, &probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Frames) != fps*seconds {
		t.Fatalf("want %d independently decoded pictures, got %d", fps*seconds, len(probe.Frames))
	}
	for _, frame := range probe.Frames {
		if frame.Interlaced != 0 {
			t.Fatal("fixture is not progressive")
		}
	}
	d, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	m := d.Metadata()
	plan, err := clock.Plan(clock.New(uint64(m.FrameRate.Num), uint64(m.FrameRate.Den)), 240, 240, 0)
	if err != nil {
		t.Fatal(err)
	}
	// README: film runs at 96 Hz and 25p at 100 Hz. Default auto detection
	// must preserve the complete pictures and their documented cadence.
	if m.Cadence != media.Progressive || m.FrameRate != (media.Rate{Num: int64(fps), Den: 1}) || plan.CRTHz != tube {
		t.Fatalf("progressive %dp was changed to %s at %s, default tube %.0f Hz; want progressive %dp and %.0f Hz",
			fps, m.Cadence, m.FrameRate.String(), plan.CRTHz, fps, tube)
	}
}

// An image detector can mistake fine progressive detail for fields. Known
// decoder flags take precedence; explicit container fields and genuinely
// missing flags still allow coherent detector evidence to supply a fallback.
func TestCadenceFieldEvidence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		known bool
		order int
		mixed bool
		want  media.Cadence
	}{
		{"decoded progressive", true, 0, false, media.Progressive},
		{"declared fields", true, 2, false, media.Interlaced},
		{"missing flags", false, 0, false, media.Interlaced},
		{"contradictory orders", false, 0, true, media.Progressive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := make([]media.FrameMetadata, 90)
			for i := range frames {
				frames[i].HasDecodedFieldFlags = tc.known
				frames[i].IDetMultiple = "tff"
				if tc.mixed && i%2 == 1 {
					frames[i].IDetMultiple = "bff"
				}
			}
			if got := media.Classify(frames, media.Rate{Num: 24, Den: 1}, tc.order); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
