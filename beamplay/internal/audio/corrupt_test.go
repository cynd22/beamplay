package audio

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// corruptAudioPacket encodes 2 s of AAC and overwrites the middle of the
// payload of packet n, so FFmpeg's decoder rejects exactly that packet with
// AVERROR_INVALIDDATA while the container stays intact.
func corruptAudioPacket(t *testing.T, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "corrupt.mkv")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=2", "-c:a", "aac", path).CombinedOutput(); err != nil {
		t.Fatalf("fixture encode: %v %s", err, out)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "packet=pos,size", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) <= n {
		t.Fatalf("only %d packets", len(lines))
	}
	fields := strings.Split(lines[n], ",")
	size, _ := strconv.Atoi(fields[0])
	pos, _ := strconv.Atoi(fields[1])
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := pos + 12; i < pos+size/2; i++ {
		b[i] = 0xff
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// One damaged packet is skipped, not returned as a stream error that ends
// audio for the rest of the file (review finding 6).
func TestNativeAudioDecoderSkipsCorruptPacket(t *testing.T) {
	d, err := OpenDecoder(corruptAudioPacket(t, 40), "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var seconds float64
	for {
		b, err := d.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("after %.3f s: %v", seconds, err)
		}
		seconds += b.Duration()
		b.Close()
	}
	if seconds < 1.9 {
		t.Fatalf("decoded only %.3f s of 2 s", seconds)
	}
}

// flakyDecoder fails exactly once, after a few blocks, then decodes normally.
type flakyDecoder struct {
	modelDecoder
	calls, failAt int
}

func (d *flakyDecoder) Next() (*Block, error) {
	d.calls++
	if d.calls == d.failAt {
		return nil, errors.New("audio: FFmpeg: transient failure")
	}
	return d.modelDecoder.Next()
}

// A single failed step must not silence audio until the next device change:
// playback retries, re-anchors and resumes (review finding 6).
func TestPlaybackRecoversFromOneStepError(t *testing.T) {
	device := &modelDevice{backend: .02, paused: true, name: "speakers"}
	var opens atomic.Int32
	p, err := NewPlayback("fake", PlaybackOptions{
		DecoderFactory: func(string) (PCMDecoder, error) { return &flakyDecoder{failAt: 3}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			opens.Add(1)
			return device, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		start := time.Now()
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			p.UpdateClock(Clock{PlannedSpeed: 1, Generation: 1, MediaPTS: time.Since(start).Seconds()})
		}
	}()
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error != "" })
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error == "" && s.Ready && !s.Paused })
	if state.DeviceChanges != 0 || opens.Load() != 1 {
		t.Fatalf("recovered only through a device change: %+v opens %d", state, opens.Load())
	}
}
