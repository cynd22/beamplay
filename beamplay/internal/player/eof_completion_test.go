package player

import (
	"beamplay/internal/audio"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// EOF is also the library's autoplay signal. Decoding the final video frame
// does not mean its display duration, or a longer audio track, has elapsed.
// The output is an offscreen texture; the audio sink never opens a device.
func TestEOFWaitsForFinalFrameAndAudio(t *testing.T) {
	for _, withAudio := range []bool{false, true} {
		name := "final-frame"
		if withAudio {
			name = "audio-tail"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tail.mkv")
			args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "color=s=32x32:r=1:d=2"}
			if withAudio {
				args = append(args, "-f", "lavfi", "-i", "sine=d=3:sample_rate=48000", "-c:a", "flac")
			}
			args = append(args, "-c:v", "ffv1", path)
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			h := startFakeRunAudio(t, path, false, func(path string) (Audio, error) {
				if !withAudio {
					// Keep this EOF test independent of the separate default
					// no-audio teardown panic (TestVideoOnlyPlaybackClosesCleanly in internal/audio).
					return NewAudioWithOptions(path, audio.PlaybackOptions{DecoderFactory: func(string) (audio.PCMDecoder, error) {
						return nil, audio.ErrNoAudio
					}})
				}
				return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
					DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
						return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true}, nil
					}})
			})
			h.until("EOF status", func() bool {
				h.r.mu.Lock()
				defer h.r.mu.Unlock()
				return strings.HasPrefix(h.r.latest.Message, "END OF FILE")
			})
			position := float64(h.r.pictureLive.Load().wanted.Load()) / float64(time.Second)
			duration := h.r.MediaDuration()
			audioState := h.r.AudioEvents(AudioInput{})
			t.Logf("EOF published at position %.3fs of %.3fs; has_audio=%t audio_eof=%t", position, duration, audioState.HasAudio, audioState.EOF)
			h.quit("")
			if position < duration-.05 {
				t.Errorf("autoplay EOF is %.3fs early: final frame/audio has not finished", duration-position)
			}
		})
	}
}
