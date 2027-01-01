package audio

import (
	"math"
	"testing"
)

// A drained queue cannot play the missed audio interval in real time while
// also staying synchronized to the independently advancing video clock.
func TestUnderrunRecoversSync(t *testing.T) {
	dec := &modelDecoder{}
	dev := &segDevice{modelDevice: modelDevice{paused: true, backend: .02}}
	p := playbackPump{decoder: dec, freeRun: true, driftOn: true, queueTarget: .08,
		status:  PlaybackStatus{HasAudio: true, Paused: true},
		factory: func(DeviceFormat) (PlaybackDevice, error) { return dev, nil },
	}
	defer p.close()
	clock := Clock{PlannedSpeed: 1, Generation: 1}
	step := func(dt float64) {
		dev.consume(dt)
		clock.MediaPTS += dt
		if err := p.step(clock, dt, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		step(.01)
	}
	step(.5) // owner stalls for half a second, exhausting the 80 ms queue
	for range 3000 {
		step(.01)
	} // thirty seconds of otherwise ideal playback
	front, ok := dev.front()
	if !ok {
		t.Fatal("no samples after recovery")
	}
	offset := clock.MediaPTS + dev.backend - front
	if math.Abs(offset) > .02 {
		t.Fatalf("30 s after underrun audio is %.1f ms late; seeks=%d, restarts=%d, ratio=%.9f", offset*1000, dec.seeks, p.status.Restarts, p.ratio)
	}
}
