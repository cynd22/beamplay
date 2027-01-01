package audio

import (
	"beamplay/internal/media/mediatest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The default factory returns *Decoder as PCMDecoder. An unsuccessful open
// must not leave a typed nil for the owner's shutdown path to dereference.
func TestFailedAudioOpenCanClose(t *testing.T) {
	if path := os.Getenv("BEAMPLAY_TEST_AUDIO_OPEN_CHILD"); path != "" {
		if os.Getenv("BEAMPLAY_TEST_AUDIO_BAD_DEVICE") == "1" {
			t.Setenv("SDL_AUDIO_DRIVER", "beamplay-no-such-driver")
		}
		p, err := NewPlayback(path, PlaybackOptions{})
		if err != nil {
			t.Fatal(err)
		}
		playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error != "" || s.Ready })
		if os.Getenv("BEAMPLAY_TEST_AUDIO_SWITCH") == "1" {
			if err := p.SwitchFile("next", &modelDecoder{}, 0, 1); err != nil {
				t.Fatal(err)
			}
			p.UpdateClock(Clock{PlannedSpeed: 1, Generation: 1, Paused: true})
			playbackStatus(t, p, func(s PlaybackStatus) bool { return s.HasAudio && s.Ready })
		}
		select {
		case <-p.CloseAsync():
			// Let an owner's panic after closing done reach the process.
			time.Sleep(10 * time.Millisecond)
		case <-time.After(time.Second):
			t.Fatal("audio owner did not close")
		}
		return
	}
	silent := mediatest.Clip(t, "silent", 64, 48, "24", .2, "black", 0)
	audible := mediatest.Clip(t, "audible", 64, 48, "24", .2, "black", 440)
	for _, tc := range []struct{ name, path, badDevice, switchFile string }{
		{"missing file", filepath.Join(t.TempDir(), "missing.mkv"), "0", "0"},
		{"file without audio", silent, "0", "0"},
		{"load after file without audio", silent, "0", "1"},
		{"device open fails", audible, "1", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestFailedAudioOpenCanClose$", "-test.v")
			cmd.Env = append(os.Environ(), "BEAMPLAY_TEST_AUDIO_OPEN_CHILD="+tc.path, "BEAMPLAY_TEST_AUDIO_BAD_DEVICE="+tc.badDevice, "BEAMPLAY_TEST_AUDIO_SWITCH="+tc.switchFile)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("audio close must survive an unsuccessful decoder open: %v\n%s", err, out)
			}
		})
	}
}
