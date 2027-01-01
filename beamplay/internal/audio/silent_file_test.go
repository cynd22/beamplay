package audio

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Keep the asynchronous owner panic in a child, so the other tests in this package still
// run. Use the real default decoder factory: returning a nil interface from a
// test factory does not reproduce its typed-nil *Decoder.
func TestVideoOnlyPlaybackClosesCleanly(t *testing.T) {
	if path := os.Getenv("BEAMPLAY_TEST_SILENT_FILE_CHILD_PATH"); path != "" {
		p, err := NewPlayback(path, PlaybackOptions{FreeRun: true, DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			return &modelDevice{backend: .02, paused: true}, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(time.Second)
		for !p.Status().Ready && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if !p.Status().Ready || p.Status().HasAudio {
			t.Fatalf("video-only owner did not become ready: %+v", p.Status())
		}
		if sound := os.Getenv("BEAMPLAY_TEST_SILENT_FILE_SWITCH_PATH"); sound != "" {
			d, track, err := p.OpenFile(sound, -1)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.SwitchFile(sound, d, track, 1); err != nil {
				t.Fatal(err)
			}
			p.UpdateClock(Clock{MediaPTS: .1, PlannedSpeed: 1, Generation: 1})
			deadline = time.Now().Add(time.Second)
			for !(p.Status().Ready && p.Status().HasAudio) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !p.Status().HasAudio || !p.Status().Ready {
				t.Fatalf("could not switch from silent file to sound: %+v", p.Status())
			}
		}
		select {
		case <-p.CloseAsync():
		case <-time.After(time.Second):
			t.Fatal("video-only owner did not close")
		}
		if !p.Status().Closed {
			t.Fatal("owner done closed before clean teardown was published")
		}
		return
	}
	path := filepath.Join(t.TempDir(), "video-only.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=s=32x32:r=24:d=0.2", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, out)
	}
	sound := filepath.Join(t.TempDir(), "sound.wav")
	cmd = exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=d=2:sample_rate=48000", "-c:a", "pcm_s16le", sound)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sound fixture: %v: %s", err, out)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"close", "switch-file"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, exe, "-test.run=^TestVideoOnlyPlaybackClosesCleanly$", "-test.v")
			switchPath := ""
			if scenario == "switch-file" {
				switchPath = sound
			}
			child.Env = append(os.Environ(), "BEAMPLAY_TEST_SILENT_FILE_CHILD_PATH="+path,
				"BEAMPLAY_TEST_SILENT_FILE_SWITCH_PATH="+switchPath)
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("%s of a valid video-only file must not crash: %v\n%s", scenario, err, out)
			}
		})
	}
}
