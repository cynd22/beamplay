package audio

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// A two-track file (eng first, jpn second) must open the jpn track when
// preferred, the default otherwise, and fall back when nothing matches.
func TestAudioLanguagePreference(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	path := filepath.Join(t.TempDir(), "two-langs.mkv")
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=f=440:d=1", "-f", "lavfi", "-i", "sine=f=880:d=1",
		"-map", "0", "-map", "1", "-c:a", "aac", "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, c := range []struct{ langs, want string }{{"jpn,ja", "1 jpn"}, {"", "0 eng"}, {"fre", "0 eng"}, {"ja,eng", "0 eng"}} {
		d, err := OpenDecoder(path, c.langs)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Stream(); got != c.want {
			t.Fatalf("langs %q: stream %q want %q", c.langs, got, c.want)
		}
		d.Close()
	}
}
