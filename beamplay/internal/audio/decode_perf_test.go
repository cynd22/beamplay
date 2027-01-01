package audio

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func decodePerformanceFile(t testing.TB, codec string, channels int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audio.mka")
	cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i",
		"sine=frequency=440:sample_rate=48000:duration=4", "-ac", fmt.Sprint(channels), "-c:a", codec, path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("audio fixture: %v: %s", err, out)
	}
	return path
}

// Includes decode, sample-format conversion, block allocation and release.
// EOF rewinds the same decoder. Fixture creation and opening are not timed.
func BenchmarkAudioDecode(b *testing.B) {
	for _, codec := range []string{"flac", "aac", "pcm_f32le"} {
		for _, channels := range []int{2, 6} {
			b.Run(fmt.Sprintf("%s/%d", codec, channels), func(b *testing.B) {
				d, err := OpenDecoder(decodePerformanceFile(b, codec, channels), "")
				if err != nil {
					b.Fatal(err)
				}
				defer d.Close()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					block, err := d.Next()
					if err == io.EOF {
						if err = d.Seek(0); err == nil {
							block, err = d.Next()
						}
					}
					if err != nil {
						b.Fatal(err)
					}
					block.Close()
				}
			})
		}
	}
}

// Optional comparison with fingerprints from the same test on the baseline:
// every PCM bit, block boundary and PTS, including EOF and repeated seeks.
func TestAudioDecodeBytes(t *testing.T) {
	var lines []string
	for _, codec := range []string{"flac", "aac", "pcm_f32le"} {
		for _, channels := range []int{2, 6} {
			d, err := OpenDecoder(decodePerformanceFile(t, codec, channels), "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			hash := sha256.New()
			for _, seek := range []float64{-1, 1.25, 2.75, 0} {
				if seek >= 0 {
					if err := d.Seek(seek); err != nil {
						t.Fatal(err)
					}
				}
				for {
					block, err := d.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(hash, "%d/%d/%d/%x:", block.Frames, block.Rate, block.Channels, math.Float64bits(block.PTS))
					if err := binary.Write(hash, binary.LittleEndian, block.samples()); err != nil {
						t.Fatal(err)
					}
					block.Close()
				}
			}
			lines = append(lines, fmt.Sprintf("%s/%d %x", codec, channels, hash.Sum(nil)))
		}
	}
	actual := strings.Join(lines, "\n") + "\n"
	if path := os.Getenv("BEAMPLAY_AUDIO_PERF_BASELINE"); path != "" {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if actual != string(want) {
			t.Fatal("decoded audio differs from baseline")
		}
	}
	t.Log("decoded audio fingerprints:\n" + actual)
}

// One AAC stream changes both rate and channel layout between frames. The
// converter must rebuild for those changes and after a seek, then reuse only
// within an unchanged segment. No SDL device is opened.
func TestAudioConverterFormatChanges(t *testing.T) {
	dir := t.TempDir()
	var joined []byte
	for i, format := range [][2]int{{48000, 2}, {44100, 6}, {48000, 6}, {48000, 2}} {
		path := filepath.Join(dir, fmt.Sprintf("segment-%d.aac", i))
		cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i",
			fmt.Sprintf("sine=frequency=440:sample_rate=%d:duration=0.5", format[0]),
			"-ac", fmt.Sprint(format[1]), "-c:a", "aac", "-f", "adts", path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("AAC fixture: %v: %s", err, out)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		joined = append(joined, data...)
	}
	path := filepath.Join(dir, "changing.aac")
	if err := os.WriteFile(path, joined, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hash := sha256.New()
	for pass := range 2 {
		if pass > 0 {
			if err := d.Seek(0); err != nil {
				t.Fatal(err)
			}
		}
		formats := make(map[[2]int]bool)
		for {
			block, err := d.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			formats[[2]int{block.Rate, block.Channels}] = true
			fmt.Fprintf(hash, "%d/%d/%d/%x:", block.Frames, block.Rate, block.Channels, math.Float64bits(block.PTS))
			if err := binary.Write(hash, binary.LittleEndian, block.samples()); err != nil {
				t.Fatal(err)
			}
			block.Close()
		}
		if len(formats) != 3 || !formats[[2]int{48000, 2}] || !formats[[2]int{44100, 6}] || !formats[[2]int{48000, 6}] {
			t.Fatalf("pass %d: missing format changes: %v", pass, formats)
		}
	}
	actual := fmt.Sprintf("formats %x\n", hash.Sum(nil))
	if path := os.Getenv("BEAMPLAY_AUDIO_FORMAT_BASELINE"); path != "" {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if actual != string(want) {
			t.Fatal("audio across format changes differs from baseline")
		}
	}
	t.Log(strings.TrimSpace(actual))
}
