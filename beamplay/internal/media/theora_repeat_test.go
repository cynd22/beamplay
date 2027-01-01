package media_test

import (
	"beamplay/internal/media"
	"encoding/json"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The library offers Ogg video (scanner's .ogv and install-desktop's
// video/ogg), and README documents passing a video FILE to inspect/play.
// Theora uses empty packets for unchanged pictures; they are valid input.
func TestTheoraRepeatedPicturesLoad(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("needs %s", tool)
		}
	}
	path := filepath.Join(t.TempDir(), "episode.ogv")
	args := []string{"-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i",
		"testsrc2=s=64x48:r=24:d=2", "-c:v", "libtheora", "-threads", "1", path}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, output)
	}
	// Confirm the precise encoded case and an independent successful decode.
	output, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_packets", "-show_entries", "packet=size", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Packets []struct {
			Size string `json:"size"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(output, &probe); err != nil {
		t.Fatal(err)
	}
	empty := false
	for _, packet := range probe.Packets {
		empty = empty || packet.Size == "0"
	}
	if !empty {
		t.Fatal("fixture must contain a Theora unchanged-picture packet")
	}
	if output, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-threads", "2",
		"-i", path, "-vf", "idet", "-f", "null", "-").CombinedOutput(); err != nil {
		t.Fatalf("independent decode: %v: %s", err, output)
	}
	d, err := media.Open(path)
	if err != nil {
		t.Fatalf("valid Ogg/Theora video offered by the library cannot load: %v", err)
	}
	defer d.Close()
	output, err = exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-count_frames", "-show_entries", "stream=nb_read_frames", "-of", "default=nw=1:nk=1", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	want, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for {
		f, err := d.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		count++
	}
	if count != want {
		t.Fatalf("decoded %d pictures, independent decoder returned %d", count, want)
	}
}
