package main

import (
	"beamplay/internal/audio"
	"beamplay/internal/testenv"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplicitMissingAudioTrackDoesNotFallBack(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "two-tracks.mkv")
	if output, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-y",
		"-f", "lavfi", "-i", "color=gray:s=64x48:r=24:d=1",
		"-f", "lavfi", "-i", "sine=f=440:d=1",
		"-f", "lavfi", "-i", "sine=f=880:d=1",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "ffv1", "-c:a", "pcm_s16le",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "-threads", "1", path).CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, output)
	}
	// Existing explicit-track contract: unavailable tracks return an error.
	if d, err := audio.OpenTrack(path, 2); err == nil {
		d.Close()
		t.Fatal("fixture must have only tracks 0 and 1")
	}
	o, err := parsePlay([]string{"--check", "--config", filepath.Join(dir, "config.toml"),
		"--output", "test-output", "--audio-lang", "jpn", "--audio-track", "2", path})
	if err != nil {
		if strings.Contains(err.Error(), "audio") && strings.Contains(err.Error(), "track") {
			return // rejecting the invalid explicit track during parsing is fine
		}
		t.Fatal(err)
	}
	// Exercise the actual launch factory, including any future explicit-track
	// handling there. SDL's dummy device cannot produce sound; its clock also
	// starts paused. No player window or GPU is opened.
	t.Setenv("SDL_AUDIO_DRIVER", "dummy")
	makeAudio := audioFactory(o.Config, o.NoAudio, o.AudioOffsetExtra)
	if makeAudio == nil {
		t.Fatal("an invalid explicit track silently disabled audio")
	}
	a, err := makeAudio(path)
	if err != nil {
		if strings.Contains(err.Error(), "track") {
			return
		}
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-a.CloseAsync():
		case <-time.After(3 * time.Second):
			t.Error("audio factory teardown timed out")
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state := a.Status()
		if state.Error != "" {
			if !strings.Contains(state.Error, "track") {
				t.Fatalf("unrelated audio failure: %s", state.Error)
			}
			return
		}
		if state.HasAudio && state.Track >= 0 {
			t.Fatalf("--audio-track 2 silently opens track %d in a two-track file; want an unavailable-track error", state.Track)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("audio factory reported neither the invalid track nor an opened stream")
}
