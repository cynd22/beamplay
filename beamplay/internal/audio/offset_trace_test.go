package audio

import (
	"math"
	"testing"
)

// Independent segment consumption checks reported offsets after a video clock
// step. Queue underruns and timestamp gaps have separate recovery regressions.
func TestOffsetStepDiscriminators(t *testing.T) {
	for _, cause := range []string{"clock-forward", "clock-backward"} {
		t.Run(cause, func(t *testing.T) {
			f := newRestartFixture(t)
			dev := &segDevice{modelDevice: *f.device}
			f.device = &dev.modelDevice
			f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
			f.pump.queueTarget = .25
			var rows []offsetStep
			f.pump.logOffsetStep = func(row offsetStep) { rows = append(rows, row) }
			f.step(t)
			_, ok := dev.front()
			if !ok {
				t.Fatal("no initial PCM")
			}
			switch cause {
			case "clock-forward":
				f.base += .08
			case "clock-backward":
				f.base -= .08
			}
			f.step(t)
			for ticks := 0; ticks < 30 && len(rows) == 0; ticks++ {
				dev.consume(.01)
				f.wall += .01
				f.step(t)
			}
			if len(rows) != 1 {
				t.Fatalf("rows %+v", rows)
			}
			r := rows[0]
			front, ok := dev.front()
			physical := f.clock().MediaPTS - (front - dev.backend)
			if !ok || r.Restarts != 1 || dev.resumes != 1 {
				t.Fatal("step restarted playback")
			}
			switch cause {
			case "clock-forward", "clock-backward":
				want := .08
				if cause == "clock-backward" {
					want = -.08
				}
				if math.Abs(r.ClockResidual-want) > .001 || math.Abs(physical-want) > .001 || math.Abs(r.Change-want) > .001 || r.EmptyTicks != 0 {
					t.Fatalf("clock step: physical %g row %+v", physical, r)
				}
			}
			t.Logf("physical offset %.1f ms; diagnostic %+v", physical*1000, r)
			for range 1000 {
				dev.consume(.01)
				f.wall += .01
				f.step(t)
				front, _ := dev.front()
				if math.Abs((f.clock().MediaPTS-front+dev.backend)-physical) > .001 {
					t.Fatal("static offset did not persist for ten seconds")
				}
			}
			// A new aligned restart must not be mistaken for another step.
			f.generation++
			for ticks := 0; ticks < 100 && f.pump.status.Restarts < 2; ticks++ {
				f.step(t)
				if f.pump.status.Restarts < 2 {
					dev.consume(.01)
					f.wall += .01
				}
			}
			if f.pump.status.Restarts != 2 || len(rows) != 1 {
				t.Fatalf("restart trace %+v", rows)
			}
		})
	}
}
