package player

import "beamplay/internal/audio"

// NewAudioWithOptions creates the SDL3/FFmpeg audio owner asynchronously; the
// player's clock starts paused, so construction cannot play sound. Device
// changes reopen and re-anchor it without blocking video or Esc.
func NewAudioWithOptions(path string, options audio.PlaybackOptions) (Audio, error) {
	return audio.NewPlayback(path, options)
}
