package audio

import (
	"beamplay/internal/media/mediatest"
	"math"
	"sync"
	"testing"
	"time"
)

// seekRecorder records where a real decoder is sought.
type seekRecorder struct {
	PCMDecoder
	mu    sync.Mutex
	seeks []float64
}

func (d *seekRecorder) Seek(s float64) error {
	d.mu.Lock()
	d.seeks = append(d.seeks, s)
	d.mu.Unlock()
	return d.PCMDecoder.Seek(s)
}
func (d *seekRecorder) Track() int { return d.PCMDecoder.(interface{ Track() int }).Track() }
func (d *seekRecorder) firstSeek() (float64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.seeks) == 0 {
		return 0, false
	}
	return d.seeks[0], true
}

// SwitchFile (control-socket load): the new file's decoder is opened off
// the owner (OpenFile), waits for the new seek generation, then anchors at
// that clock (start); gain and device offset are kept, the device too for
// the same PCM format, and Status follows. A file without audio goes
// silent; a SwitchTrack afterwards opens the new file.
func TestPlaybackSwitchFile(t *testing.T) {
	a := mediatest.Clip(t, "a", 64, 48, "24", 6, "gray", 440)
	b := mediatest.Clip(t, "b", 64, 48, "24", 6, "gray", 1000)
	silent := mediatest.Clip(t, "silent", 64, 48, "24", 6, "gray", 0)
	var mu sync.Mutex
	var devices []*recDevice
	var opened []string
	p, err := NewPlayback(a, PlaybackOptions{FreeRun: true, DeviceOffset: .03,
		DeviceFactory: func(f DeviceFormat) (PlaybackDevice, error) {
			mu.Lock()
			defer mu.Unlock()
			d := &recDevice{modelDevice: modelDevice{backend: .02, paused: true}, rate: f.Rate, channels: f.Channels}
			devices = append(devices, d)
			return d, nil
		},
		TrackDecoderFactory: func(path string, track int) (PCMDecoder, error) {
			mu.Lock()
			opened = append(opened, path)
			mu.Unlock()
			return OpenTrack(path, track)
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { <-p.CloseAsync() }()
	clock := Clock{MediaPTS: 1, PlannedSpeed: 1, Generation: 1}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s (status %+v)", what, p.Status())
			}
			p.UpdateClock(clock)
			time.Sleep(5 * time.Millisecond)
			clock.MediaPTS += .005
		}
	}
	waitFor("file a playing", func() bool { s := p.Status(); return s.Ready && !s.Paused && s.Track == 0 })
	p.SetGain(.5)
	waitFor("gain", func() bool { mu.Lock(); defer mu.Unlock(); _, _, g := devices[0].snapshot(); return g == .5 })

	d, track, err := p.OpenFile(b, -1)
	if err != nil || d == nil || track != 0 {
		t.Fatalf("OpenFile: %v %v track %d", d, err, track)
	}
	rec := &seekRecorder{PCMDecoder: d}
	if err := p.SwitchFile(b, rec, track, 2); err != nil {
		t.Fatal(err)
	}
	// Still generation 1: the old file plays on, the new decoder untouched.
	for range 20 {
		p.UpdateClock(clock)
		time.Sleep(5 * time.Millisecond)
	}
	if _, sought := rec.firstSeek(); sought {
		t.Fatal("new file's decoder used before its generation")
	}
	// The load's generation starts at 2.5 s.
	mu.Lock()
	_, before, _ := devices[0].snapshot()
	mu.Unlock()
	clock = Clock{MediaPTS: 2.5, PlannedSpeed: 1, Generation: 2}
	waitFor("file b anchored", func() bool { _, ok := rec.firstSeek(); return ok && p.Status().Ready && !p.Status().Paused })
	at, _ := rec.firstSeek()
	if at < 2.4 || at > 2.7 {
		t.Fatalf("new decoder sought to %.3f s, want the load start 2.5", at)
	}
	waitFor("1000 Hz", func() bool {
		mu.Lock()
		defer mu.Unlock()
		_, s, _ := devices[len(devices)-1].snapshot()
		return len(s) > len(before)+48000/4
	})
	mu.Lock()
	dev := devices[len(devices)-1]
	mu.Unlock()
	_, samples, gain := dev.snapshot()
	if len(devices) != 1 {
		t.Fatalf("devices %d: the same PCM format should keep the device", len(devices))
	}
	tail := samples[len(samples)-48000/8:]
	if f := frequency(tail, 1, 48000); math.Abs(f-1000) > 30 {
		t.Fatalf("after the load the tone is %g Hz", f)
	}
	if s := p.Status(); gain != .5 || s.DeviceOffset != .03 || s.Track != 0 {
		t.Fatalf("gain %g offset %g track %d", gain, s.DeviceOffset, s.Track)
	}
	// SwitchTrack now opens the new file.
	if err := p.SwitchTrack(0); err != nil {
		t.Fatal(err)
	}
	waitFor("track reopen", func() bool { mu.Lock(); defer mu.Unlock(); return len(opened) > 0 })
	mu.Lock()
	if opened[0] != b {
		t.Fatalf("SwitchTrack opened %q, want the loaded file", opened[0])
	}
	mu.Unlock()

	// A file without audio: OpenFile gives nil, SwitchFile silences.
	nd, ntrack, err := p.OpenFile(silent, -1)
	if nd != nil || ntrack != -1 || err != nil {
		t.Fatalf("OpenFile(no audio) = %v %d %v", nd, ntrack, err)
	}
	if err := p.SwitchFile(silent, nil, -1, 3); err != nil {
		t.Fatal(err)
	}
	clock = Clock{MediaPTS: 0, PlannedSpeed: 1, Generation: 3}
	waitFor("silent", func() bool { s := p.Status(); return !s.HasAudio && s.Track == -1 && s.Ready })
	mu.Lock()
	closed := devices[len(devices)-1].closed
	mu.Unlock()
	if !closed {
		t.Fatal("device left open for a file without audio")
	}
	// And back to a file with audio.
	d, track, err = p.OpenFile(a, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.SwitchFile(a, d, track, 4)
	clock = Clock{MediaPTS: 1, PlannedSpeed: 1, Generation: 4}
	waitFor("audio again", func() bool { s := p.Status(); return s.HasAudio && s.Ready && !s.Paused && s.Track == 0 })
}

// A SwitchFile supersedes a SwitchTrack still opening for the old file:
// its decoder never lands.
func TestSwitchFileSupersedesTrackOpen(t *testing.T) {
	old := &modelDecoder{}
	p := &Playback{options: PlaybackOptions{}}
	path := "/old"
	p.path.Store(&path)
	stale := &trackSwap{generation: p.trackGeneration.Add(1), decoder: old}
	next := &modelDecoder{}
	if err := p.SwitchFile("/new", next, 0, 5); err != nil {
		t.Fatal(err)
	}
	p.offerSwap(stale) // the old track's opener finishing late
	if s := p.trackReady.Load(); s == nil || s.decoder != next || s.minGeneration != 5 || !old.closed {
		t.Fatalf("waiting swap %+v, old closed %t", s, old.closed)
	}
	if *p.path.Load() != "/new" || p.fileGeneration.Load() != 5 {
		t.Fatal("path/generation not switched")
	}
}
