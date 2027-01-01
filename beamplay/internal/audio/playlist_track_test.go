package audio

import (
	"beamplay/internal/media/mediatest"
	"testing"
	"time"
)

func TestPlaylistInitialTrackDoesNotOverrideNextAutomaticTrack(t *testing.T) {
	path := mediatest.TwoAudio(t)
	track := 1
	t.Setenv("SDL_AUDIO_DRIVER", "dummy")
	p, err := NewPlayback(path, PlaybackOptions{InitialTrack: &track, Languages: "#0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { <-p.CloseAsync() }()
	deadline := time.Now().Add(3 * time.Second)
	for p.Status().Track != 1 {
		if p.Status().Error != "" || time.Now().After(deadline) {
			t.Fatal(p.Status())
		}
		time.Sleep(time.Millisecond)
	}
	d, i, err := p.OpenFile(path, -1)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	defer d.Close()
	if i != 0 {
		t.Fatalf("automatic track = %d", i)
	}
}
