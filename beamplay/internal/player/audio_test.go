package player

import (
	"beamplay/internal/audio"
	"sync/atomic"
	"testing"
	"time"
)

func TestAudioFactoryAdapterKeepsNoAudioPlaybackAndCalibration(t *testing.T) {
	var deviceOpens atomic.Int32
	lines := make(chan string, 1)
	a, err := NewAudioWithOptions("video-only", audio.PlaybackOptions{
		DeviceOffset:   -.2,
		OnConfigLine:   func(line string) { lines <- line },
		DecoderFactory: func(string) (audio.PCMDecoder, error) { return nil, audio.ErrNoAudio },
		DeviceFactory:  func(audio.DeviceFormat) (audio.PlaybackDevice, error) { deviceOpens.Add(1); return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-a.CloseAsync():
		case <-time.After(time.Second):
			t.Fatal("audio adapter blocked teardown")
		}
	}()
	a.UpdateClock(audio.Clock{MediaPTS: 5, PlannedSpeed: 1.001, Generation: 3, Paused: true})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		state := a.Status()
		if state.Ready && state.Generation == 3 {
			if state.HasAudio || state.Error != "" || state.DeviceOffset != -.2 || deviceOpens.Load() != 0 {
				t.Fatalf("adapter lostnoaudio/saved calibration: %+v", state)
			}
			a.Nudge(.025)
			select {
			case line := <-lines:
				if line != "audio_offset_seconds = -0.175000" {
					t.Fatalf("savedoffsetnudge not printable: %s", line)
				}
			case <-time.After(time.Second):
				t.Fatal("adapter did not deliver nudge")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("audio adapter did not expose ready clock diagnostics", a.Status())
}
