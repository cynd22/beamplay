package audio

import (
	"beamplay/internal/media/mediatest"
	"math"
	"sync"
	"testing"
	"time"
)

// recDevice is modelDevice that keeps every queued sample, so a test can
// tell which track (by frequency) and which media time it is hearing.
type recDevice struct {
	mu sync.Mutex
	modelDevice
	rate, channels int
	gain           float64
	firstPTS       float64
	samples        []float32
}

func (d *recDevice) QueueBlock(b *Block) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.samples) == 0 {
		d.firstPTS = b.PTS
	}
	d.samples = append(d.samples, b.samples()...)
	return d.modelDevice.QueueBlock(b)
}
func (d *recDevice) SetGain(g float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gain = g
	return nil
}
func (d *recDevice) snapshot() (float64, []float32, float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.firstPTS, append([]float32(nil), d.samples...), d.gain
}

// frequency estimates channel 0's tone from zero crossings.
func frequency(samples []float32, channels, rate int) float64 {
	crossings, n := 0, len(samples)/channels
	for i := 1; i < n; i++ {
		if (samples[(i-1)*channels] < 0) != (samples[i*channels] < 0) {
			crossings++
		}
	}
	return float64(crossings) / 2 / (float64(n) / float64(rate))
}

func openTrack(t *testing.T, path string, track int) *Decoder {
	t.Helper()
	d, err := OpenTrack(path, track)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The production pump, real decoders: after a switch from track 0 (440 Hz
// mono) to track 1 (1000 Hz stereo) at 2 s, the device is reopened for the
// new format, the first queued sample is the clock's media time, the tone is
// the new track's, and gain and device offset are kept.
func TestPumpSwitchTrackRealDecoders(t *testing.T) {
	path := mediatest.TwoAudio(t)
	first := openTrack(t, path, 0)
	if first.Track() != 0 {
		t.Fatalf("track %d", first.Track())
	}
	var devices []*recDevice
	clock := Clock{PlannedSpeed: 1, Generation: 1}
	var resumedAt float64
	pump := playbackPump{decoder: first, queueTarget: .25, freeRun: true, status: PlaybackStatus{HasAudio: true, Paused: true}, controller: Controller{DeviceOffset: .04},
		logRestart: func(_ uint64, _ time.Duration, _ float64, _ bool) { resumedAt = clock.MediaPTS },
		factory: func(f DeviceFormat) (PlaybackDevice, error) {
			d := &recDevice{modelDevice: modelDevice{backend: .02, paused: true}, rate: f.Rate, channels: f.Channels}
			devices = append(devices, d)
			return d, nil
		}}
	pump.gain, pump.appliedGain = .5, 1
	defer pump.close()
	tick := func(until float64) {
		for clock.MediaPTS < until {
			if err := pump.step(clock, .01, false); err != nil {
				t.Fatal(err)
			}
			devices[len(devices)-1].advance(.01)
			clock.MediaPTS += .01
		}
	}
	tick(2)
	_, before, _ := devices[0].snapshot()
	if f := frequency(before, 1, 48000); math.Abs(f-440) > 10 {
		t.Fatalf("track 0 tone %g Hz", f)
	}
	pump.switchDecoder(openTrack(t, path, 1), 1)
	if pump.status.Track != 1 || len(devices) != 1 || !devices[0].closed {
		t.Fatalf("after switch: track %d devices %d first closed %t", pump.status.Track, len(devices), devices[0].closed)
	}
	at := clock.MediaPTS
	tick(3)
	if len(devices) != 2 {
		t.Fatalf("devices %d, want a reopen for the stereo track", len(devices))
	}
	if resumedAt < at || resumedAt-at > .05+1e-9 {
		t.Fatalf("resumed %.0f ms after track switch, want at most 50 ms", (resumedAt-at)*1000)
	}
	t.Logf("resumed %.0f ms after track switch", (resumedAt-at)*1000)
	d := devices[1]
	firstPTS, after, gain := d.snapshot()
	if d.channels != 2 || d.rate != 48000 {
		t.Fatalf("new device %d Hz %d ch", d.rate, d.channels)
	}
	// Preroll may take several owner ticks. The first sample must match the
	// clock at resume, rather than the earlier track-switch request.
	want := resumedAt + .02 - .04
	if math.Abs(firstPTS-want) > .005 {
		t.Fatalf("first sample after switch at %.4f s, want %.4f (requested %.4f, resumed %.4f)", firstPTS, want, at, resumedAt)
	}
	if f := frequency(after, 2, 48000); math.Abs(f-1000) > 15 {
		t.Fatalf("track 1 tone %g Hz", f)
	}
	if gain != .5 || pump.controller.DeviceOffset != .04 {
		t.Fatalf("gain %g offset %g not kept", gain, pump.controller.DeviceOffset)
	}
}

// Same PCM format: the device is kept (no reopen), the old decoder closed,
// the new one seeked to the clock.
func TestPumpSwitchTrackSameFormatKeepsDevice(t *testing.T) {
	old, next := &modelDecoder{}, &modelDecoder{}
	var opened int
	device := &modelDevice{backend: .02, paused: true}
	pump := playbackPump{decoder: old, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) { opened++; return device, nil }}
	defer pump.close()
	clock := Clock{PlannedSpeed: 1, Generation: 1, MediaPTS: 1}
	for range 5 {
		if err := pump.step(clock, .01, false); err != nil {
			t.Fatal(err)
		}
		clock.MediaPTS += .01
	}
	pump.switchDecoder(next, 3)
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if opened != 1 || device.closed || !old.closed || next.seeks != 1 || pump.status.Track != 3 {
		t.Fatalf("opened %d closed %t old closed %t seeks %d track %d", opened, device.closed, old.closed, next.seeks, pump.status.Track)
	}
	if got := float64(next.sample) / 48000; got < clock.MediaPTS || got > clock.MediaPTS+.2 {
		t.Fatalf("new decoder at %g s, clock %g", got, clock.MediaPTS)
	}
	if device.paused {
		t.Fatal("device left paused after the re-anchor")
	}
}

// End to end through Playback: SwitchTrack opens off the owner, lands at a
// tick, Status().Track follows; a superseded request never lands.
func TestPlaybackSwitchTrack(t *testing.T) {
	path := mediatest.TwoAudio(t)
	var mu sync.Mutex
	var devices []*recDevice
	gate := make(chan struct{})
	opens := 0
	p, err := NewPlayback(path, PlaybackOptions{FreeRun: true, Languages: "eng",
		DeviceFactory: func(f DeviceFormat) (PlaybackDevice, error) {
			mu.Lock()
			defer mu.Unlock()
			d := &recDevice{modelDevice: modelDevice{backend: .02, paused: true}, rate: f.Rate, channels: f.Channels}
			devices = append(devices, d)
			return d, nil
		},
		TrackDecoderFactory: func(path string, track int) (PCMDecoder, error) {
			mu.Lock()
			opens++
			n := opens
			mu.Unlock()
			if n == 1 {
				<-gate // the first request is still opening when the second arrives
			}
			return OpenTrack(path, track)
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { <-p.CloseAsync() }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		started := time.Now()
		for !ok() {
			if time.Since(started) > 5*time.Second {
				t.Fatalf("timed out waiting for %s (status %+v)", what, p.Status())
			}
			// FFmpeg 8 lands a seek to 1 s on the packet 21 ms later: the
			// sound then waits for a picture clock that moves, as in playback.
			p.UpdateClock(Clock{MediaPTS: 1 + min(.03, time.Since(started).Seconds()), PlannedSpeed: 1, Generation: 1})
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor("track 0 playing", func() bool { s := p.Status(); return s.Ready && !s.Paused && s.Track == 0 })
	if err := p.SwitchTrack(1); err != nil {
		t.Fatal(err)
	}
	if err := p.SwitchTrack(0); err != nil { // supersedes the gated request
		t.Fatal(err)
	}
	waitFor("second request opened", func() bool { mu.Lock(); defer mu.Unlock(); return opens == 2 })
	close(gate)
	time.Sleep(100 * time.Millisecond)
	if s := p.Status(); s.Track != 0 {
		t.Fatalf("superseded request landed: track %d", s.Track)
	}
	if err := p.SwitchTrack(1); err != nil {
		t.Fatal(err)
	}
	waitFor("track 1 playing", func() bool {
		s := p.Status()
		mu.Lock()
		defer mu.Unlock()
		return s.Track == 1 && s.Ready && !s.Paused && devices[len(devices)-1].channels == 2
	})
	if err := p.SwitchTrack(-1); err == nil {
		t.Fatal("negative track accepted")
	}
}
