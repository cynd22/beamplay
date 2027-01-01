package audio

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// Optional retained-file probe: real decoder and packets, independent PCM
// segment sink, advancing video and consumption through measured decode work.
// No SDL device or display is opened. The file remains local and uncommitted.
type startTimedDecoder struct {
	PCMDecoder
	advance func(float64)
}

func (d *startTimedDecoder) Next() (*Block, error) {
	at := time.Now()
	b, err := d.PCMDecoder.Next()
	d.advance(time.Since(at).Seconds())
	return b, err
}
func (d *startTimedDecoder) Seek(s float64) error {
	at := time.Now()
	err := d.PCMDecoder.Seek(s)
	d.advance(time.Since(at).Seconds())
	return err
}
func TestStartOffsetRetainedAACPackets(t *testing.T) {
	path := os.Getenv("BEAMPLAY_START_OFFSET_FILE")
	if path == "" {
		t.Skip("BEAMPLAY_START_OFFSET_FILE not set (silent retained-file probe)")
	}
	for _, target := range []float64{0, 600} {
		f := newRestartFixture(t)
		f.base, f.speed = target, 1.0009766
		dev := &segDevice{modelDevice: *f.device}
		dev.rate, dev.nearest = 48000, true
		f.device = &dev.modelDevice
		dec, err := OpenDecoder(path, "#2")
		if err != nil {
			t.Fatal(err)
		}
		advance := func(seconds float64) { dev.consume(seconds); f.wall += seconds }
		f.pump.decoder = &startTimedDecoder{PCMDecoder: dec, advance: advance}
		f.pump.queueTarget = .25
		f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
		for ticks := 0; ticks < 500 && f.pump.status.Restarts == 0; ticks++ {
			f.step(t)
			if f.pump.status.Restarts == 0 {
				advance(.01)
			}
		}
		if f.pump.status.Restarts != 1 {
			t.Fatalf("target %g did not restart: %+v", target, f.pump.status)
		}
		initial := f.pump.status.AVOffsetSeconds
		for range 200 {
			advance(.01)
			f.step(t)
		}
		front, ok := dev.front()
		physical := f.clock().MediaPTS - front + dev.backend*f.speed
		t.Logf("start %.0f: initial estimate %.3f ms, after two seconds estimate %.3f ms, independent PCM %.3f ms, restarts %d", target, initial*1000, f.pump.status.AVOffsetSeconds*1000, physical*1000, f.pump.status.Restarts)
		if !ok || math.Abs(physical) > .005 || math.Abs(f.pump.status.AVOffsetSeconds) > .005 || f.pump.status.Restarts != 1 {
			t.Fatalf("target %g offset %+v, PCM %g", target, f.pump.status, physical)
		}
	}
}

// A device can acknowledge Resume before it starts taking queued samples.
// This reproduces the retained rows' shape, but is a hypothesis about the
// live backend, not proof that this delay occurred on the test machine's device.
func TestStartOffsetDelayedSinkConsumption(t *testing.T) {
	f := newRestartFixture(t)
	f.base = 0
	f.pump.queueTarget = .25
	var rows []offsetStep
	f.pump.logOffsetStep = func(r offsetStep) { rows = append(rows, r) }
	f.step(t)
	for tick := 0; tick < 200; tick++ {
		if tick >= 8 {
			f.device.advance(.01)
		}
		f.wall += .01
		f.step(t)
	}
	if math.Abs(f.pump.status.AVOffsetSeconds-.08) > .001 || f.pump.status.Restarts != 1 || len(rows) == 0 {
		t.Fatalf("delay not reproduced: %+v rows %+v", f.pump.status, rows)
	}
	for _, r := range rows {
		if math.Abs(r.ClockResidual) > .001 || math.Abs(r.TimestampGap) > .001 || r.EmptyTicks != 0 {
			t.Fatalf("wrong startup signature %+v", r)
		}
	}
	t.Logf("80 ms delayed consumption: initial aligned, two-second offset %.3f ms; no clock/timestamp step or empty queue", f.pump.status.AVOffsetSeconds*1000)
}

type coldStartDevice struct {
	*segDevice
	wall                       *float64
	readyAt                    float64
	warm                       bool
	silenceBlocks, mediaBlocks int
}

func (*coldStartDevice) NeedsStartupWarmup() bool { return true }
func (d *coldStartDevice) Resume() error {
	if !d.warm {
		d.readyAt, d.warm = *d.wall+.08, true
	}
	return d.segDevice.Resume()
}
func (d *coldStartDevice) consume(seconds float64) {
	start := *d.wall
	*d.wall += seconds
	if d.paused {
		return
	}
	// Only the first cold Resume has delayed consumption; hot resumes and
	// seeks use the already running device.
	consume := math.Max(0, *d.wall-math.Max(start, d.readyAt))
	d.segDevice.consume(consume)
}
func (d *coldStartDevice) QueueBlock(b *Block) error {
	if b.pcm.data != nil {
		for _, value := range b.samples() {
			if value != 0 {
				return fmt.Errorf("startup PCM is not silent")
			}
		}
		d.silenceBlocks++
	} else {
		d.mediaBlocks++
	}
	return d.segDevice.QueueBlock(b)
}
func TestStartOffsetWaitsForColdDeviceConsumption(t *testing.T) {
	for _, speed := range []float64{1, 1.001} {
		f := newRestartFixture(t)
		f.base, f.speed = 0, speed
		d := &coldStartDevice{segDevice: &segDevice{modelDevice: *f.device}, wall: &f.wall}
		f.device = &d.modelDevice
		f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return d, nil }
		f.pump.queueTarget = .25
		var warmed time.Duration
		f.pump.logWarmup = func(d time.Duration) { warmed = d }
		f.step(t)
		for tick := 0; tick < 8; tick++ {
			if f.pump.status.Ready || f.pump.status.Restarts != 0 || d.mediaBlocks != 0 {
				t.Fatalf("real PCM before consumption: %+v", f.pump.status)
			}
			d.consume(.01)
			f.step(t)
		}
		for ticks := 0; ticks < 100 && f.pump.status.Restarts == 0; ticks++ {
			d.consume(.01)
			f.step(t)
		}
		if warmed < 80*time.Millisecond || d.silenceBlocks != 1 || d.resumes != 2 || f.pump.status.Restarts != 1 {
			t.Fatalf("warmup %s, silent %d resume %d status %+v", warmed, d.silenceBlocks, d.resumes, f.pump.status)
		}
		coldWait := warmed
		for tick := 0; tick < 1000; tick++ {
			d.consume(.01)
			f.step(t)
			front, ok := d.front()
			if !ok || math.Abs(f.clock().MediaPTS-front+d.backend*speed) > .005 || math.Abs(f.pump.status.AVOffsetSeconds) > .005 {
				t.Fatalf("late after cold start: %+v front %g", f.pump.status, front)
			}
		}
		// A later restart verifies consumption again (a long pause may cool
		// the device), but a hot device needs no second 80 ms delay.
		f.base, f.generation = 100, 2
		f.step(t)
		for ticks := 0; ticks < 30 && f.pump.status.Restarts < 2; ticks++ {
			d.consume(.01)
			f.step(t)
		}
		if d.silenceBlocks != 2 || d.resumes != 4 || f.pump.status.Restarts != 2 || math.Abs(f.pump.status.AVOffsetSeconds) > .005 {
			t.Fatal("hot seek did not align")
		}
		t.Logf("speed %g: cold wait %s, hot wait %s, final offset %.3f ms; no steady-playback silence", speed, coldWait, warmed, f.pump.status.AVOffsetSeconds*1000)
	}
}
func TestStartOffsetPauseDuringWarmupAndTimeout(t *testing.T) {
	f := newRestartFixture(t)
	d := &coldStartDevice{segDevice: &segDevice{modelDevice: *f.device}, wall: &f.wall}
	f.device = &d.modelDevice
	f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return d, nil }
	f.step(t)
	f.paused = true
	f.step(t)
	if !d.paused || d.queue != 0 || f.pump.warmup != nil || d.mediaBlocks != 0 {
		t.Fatal("pause left warmup running")
	}
	f.paused = false
	f.step(t)
	for ticks := 0; ticks < 100 && f.pump.status.Restarts == 0; ticks++ {
		d.consume(.01)
		f.step(t)
	}
	if f.pump.status.Restarts != 1 {
		t.Fatal("warmup did not resume after pause")
	}
	// A long pause can make the same device cold again.
	f.paused = true
	f.step(t)
	f.wall += 3
	d.warm = false
	f.paused = false
	f.step(t)
	for ticks := 0; ticks < 30 && f.pump.status.Restarts < 2; ticks++ {
		d.consume(.01)
		f.step(t)
	}
	if f.pump.status.Restarts != 2 || math.Abs(f.pump.status.AVOffsetSeconds) > .005 {
		t.Fatal("cold resume was not realigned")
	}
	// A new sink that never pulls must fail visibly, not resume stale PCM.
	f.pump.warmup = nil
	f.pump.anchored = false
	f.step(t)
	f.wall += 2.1
	if err := f.pump.step(f.clock(), .01, false); err == nil || !d.paused || d.queue != 0 {
		t.Fatal("dead device silently resumed")
	}
}
