package audio

import (
	"fmt"
	"math"
	"testing"
)

// There is no audio before file time zero. A positive saved offset may make
// sample zero due later than video zero; it must not spend the bad-timestamp
// retry budget and then play permanently early.
func TestPositiveOffsetNearStart(t *testing.T) {
	for _, start := range []float64{0, .1, 1} {
		t.Run(fmt.Sprintf("start%g", start), func(t *testing.T) {
			f := newRestartFixture(t)
			f.base = start
			f.pump.queueTarget = .25
			f.pump.controller.DeviceOffset = .25
			dev := &segDevice{modelDevice: *f.device}
			f.device = &dev.modelDevice
			f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
			for ticks := 0; ticks < 100 && f.pump.status.Restarts == 0; ticks++ {
				f.step(t)
				if f.pump.status.Restarts == 0 {
					f.wall += .01
				}
			}
			if f.pump.status.Restarts != 1 {
				t.Fatal("did not start within one second")
			}
			first, ok := dev.front()
			// Sample PTS plus the documented device offset, less backend
			// buffering, is the corrected heard time (Controller.Offset).
			errorAtResume := f.clock().MediaPTS - (first - dev.backend + .25)
			for tick := 0; tick < 500; tick++ {
				dev.consume(.01)
				f.wall += .01
				f.step(t)
			}
			front, playing := dev.front()
			finalError := f.clock().MediaPTS - (front - dev.backend + .25)
			t.Logf("resume at video %.3fs, first sample %.3fs, initial error %.3fms, after 5s %.3fms, aligned=%t",
				start+f.logs[0].work, first, errorAtResume*1000, finalError*1000, f.logs[0].aligned)
			if !ok || !playing || math.Abs(errorAtResume) > .005 || math.Abs(finalError) > .005 {
				t.Errorf("positive offset was not honoured: resume error %.3fms; persistent error %.3fms", errorAtResume*1000, finalError*1000)
			}
		})
	}
}
