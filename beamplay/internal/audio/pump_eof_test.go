package audio

import (
	"io"
	"testing"
)

// finiteDecoder holds 0.5 s of audio, then reports io.EOF until seeked back.
type finiteDecoder struct{ modelDecoder }

func (d *finiteDecoder) Next() (*Block, error) {
	if d.sample >= 24000 {
		return nil, io.EOF
	}
	return d.modelDecoder.Next()
}

// A device change while the decoder sits at EOF must not lose audio for good:
// a later seek back into the file reopens a device and plays (finding 7).
func TestPumpDeviceChangeAtDecoderEOFThenSeekBack(t *testing.T) {
	var devices []*modelDevice
	pump := playbackPump{decoder: &finiteDecoder{}, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) {
		d := &modelDevice{backend: .02, paused: true}
		devices = append(devices, d)
		return d, nil
	}}
	defer pump.close()
	clock := Clock{PlannedSpeed: 1, Generation: 1, MediaPTS: .45}
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if !pump.status.EOF {
		t.Fatalf("decoder not at EOF: %+v", pump.status)
	}
	// Headphones connect while the decoder is at EOF.
	if err := pump.step(clock, .01, true); err != nil {
		t.Fatal(err)
	}
	// The user seeks back into the film.
	clock.Generation, clock.MediaPTS = 2, .1
	for range 3 {
		if err := pump.step(clock, .01, false); err != nil {
			t.Fatal(err)
		}
	}
	if pump.device == nil || pump.status.EOF || devices[len(devices)-1].queuedFrames == 0 || pump.status.Paused {
		t.Fatalf("audio not restored after seek: device %v status %+v", pump.device != nil, pump.status)
	}
}
