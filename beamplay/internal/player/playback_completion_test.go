package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"testing"
	"time"
)

func TestPlaybackEndIncludesLastFrameDuration(t *testing.T) {
	for _, tc := range []struct {
		name                string
		duration, container time.Duration
		want                time.Duration
	}{
		{"frame duration", time.Second, 0, 2 * time.Second},
		{"rate fallback", 0, 0, 2 * time.Second},
		{"longer container", time.Second, 3 * time.Second, 3 * time.Second},
		{"short container", time.Second, time.Second, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := playbackEnd(media.FrameMetadata{Timestamp: time.Second, Duration: tc.duration}, media.Metadata{Duration: tc.container, FrameRate: media.Rate{Num: 1, Den: 1}})
			if got != tc.want {
				t.Fatalf("end=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestPlaybackCompletionWaitsForAudioTail(t *testing.T) {
	// The final sample is due at video time 3.25, including the device offset.
	s := audio.PlaybackStatus{Ready: true, HasAudio: true, EOF: true, Generation: 4, AudioPTS: 3, Ratio: 1, Latency: audio.Latency{QueueSeconds: .2, BackendBufferSeconds: .05}}
	for _, tc := range []struct {
		name     string
		change   func(*audio.PlaybackStatus)
		position float64
		want     bool
	}{
		{"queued tail", func(*audio.PlaybackStatus) {}, 3.2, false},
		{"last sample due", func(*audio.PlaybackStatus) {}, 3.25, true},
		{"decoder still running", func(s *audio.PlaybackStatus) { s.EOF = false }, 4, false},
		{"old generation", func(s *audio.PlaybackStatus) { s.Generation = 3 }, 4, false},
		{"opening", func(s *audio.PlaybackStatus) { s.Ready = false }, 4, false},
		{"no sound", func(s *audio.PlaybackStatus) { s.HasAudio = false }, 4, true},
		{"failed optional sound", func(s *audio.PlaybackStatus) { s.Error = "device lost"; s.Ready = false }, 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := s
			tc.change(&state)
			if got := audioTailComplete(state, 4, tc.position); got != tc.want {
				t.Fatalf("complete=%t, want %t", got, tc.want)
			}
		})
	}
}

// A delayed picture owner may announce completion after the render clock has
// passed the endpoint. Navigation still starts at the file endpoint.
func TestCompletedPlaybackClampsLateClock(t *testing.T) {
	r := &NativeRenderer{Config: config.Default()}
	r.media.Store(&mediaState{message: "END OF FILE - ESC QUITS", endSeconds: 120})
	l := renderLoop{r: r, p: &pictureState{}, started: true, anchorSeconds: 119, integratedSeconds: 30, fph: clock.New(5, 2)}
	_, position, _ := l.advance(&Snapshot{ElapsedSeconds: 60}, 0, 0)
	if position != 120 {
		t.Fatalf("completed position=%g, want 120", position)
	}
}
