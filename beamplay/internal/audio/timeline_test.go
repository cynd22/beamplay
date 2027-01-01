package audio

import (
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

// Removing packets, while retaining timestamps, describes a silent interval;
// it must not move every later sound half a second earlier in the picture.
func TestAudioTimestampGapPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gap.mka")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-af", "aselect=not(between(t\\,0.5\\,1.0))", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	dec, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	dev := &segDevice{modelDevice: modelDevice{paused: true, backend: .02}}
	p := playbackPump{decoder: dec, freeRun: true, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }}
	defer p.close()
	clock := Clock{PlannedSpeed: 1, Generation: 1}
	if err := p.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	// At 1.2 s both clocks are beyond the hole, where sample PTS should again
	// match the video clock (plus the backend's 20 ms of buffering).
	for tick := 1; tick <= 120; tick++ {
		dev.consume(.01)
		clock.MediaPTS = float64(tick) * .01
		if err := p.step(clock, .01, false); err != nil {
			t.Fatal(err)
		}
	}
	front, ok := dev.front()
	if !ok {
		t.Fatal("no audio queued")
	}
	if offset := front - clock.MediaPTS - dev.backend; math.Abs(offset) > .02 {
		t.Fatalf("post-gap samples play %.1f ms early: next PCM PTS %.3f, video %.3f", offset*1000, front, clock.MediaPTS)
	}
}

// A corrupt or very distant timestamp must not allocate the entire gap.
func TestTimelineSilenceIsBounded(t *testing.T) {
	future := &Block{PTS: 3600, Rate: 48000, Channels: 2, Frames: 480}
	p := playbackPump{pending: future, queueTarget: .08, ratio: 1,
		format: DeviceFormat{Rate: 48000, Channels: 2}}
	defer p.close()
	b, err := p.nextTimelineBlock(1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.PTS != 1 || b.Duration() > .08 || p.pending != future {
		t.Fatalf("unbounded gap block %+v", b)
	}
	for _, sample := range b.samples() {
		if sample != 0 {
			t.Fatal("gap contains nonzero samples")
		}
	}
}
