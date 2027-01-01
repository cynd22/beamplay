package audio

import (
	"math"
	"testing"
)

type gainDevice struct {
	modelDevice
	gains []float64
}

func (d *gainDevice) SetGain(g float64) error { d.gains = append(d.gains, g); return nil }

// Volume reaches a new device before any sample is queued, changes reach the
// open device once, and unity on a fresh stream needs no SDL call.
func TestPumpAppliesGainOnOpenAndChange(t *testing.T) {
	var devices []*gainDevice
	pump := playbackPump{decoder: &modelDecoder{}, queueTarget: .08, gain: 1, appliedGain: 1, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) {
		d := &gainDevice{modelDevice: modelDevice{backend: .02, paused: true}}
		devices = append(devices, d)
		return d, nil
	}}
	defer pump.close()
	clock := Clock{PlannedSpeed: 1, Generation: 1}
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if err := pump.applyGain(); err != nil || len(devices[0].gains) != 0 {
		t.Fatalf("unity gain called SDL: %v %v", devices[0].gains, err)
	}
	pump.gain = .25
	if err := pump.applyGain(); err != nil {
		t.Fatal(err)
	}
	if err := pump.applyGain(); err != nil {
		t.Fatal(err)
	}
	if len(devices[0].gains) != 1 || devices[0].gains[0] != .25 {
		t.Fatalf("gain changes %v, want [0.25]", devices[0].gains)
	}
	if err := pump.step(clock, .01, true); err != nil { // device change
		t.Fatal(err)
	}
	if len(devices) != 2 || len(devices[1].gains) != 1 || devices[1].gains[0] != .25 {
		t.Fatalf("reopened device did not get the gain before playing: %d %v", len(devices), devices[len(devices)-1].gains)
	}
}

func TestPlaybackSetGainClamps(t *testing.T) {
	p := &Playback{}
	p.gain.Store(math.Float64bits(1))
	for _, tc := range [][2]float64{{.5, .5}, {-1, 0}, {1.5, 1}, {2, 1}, {math.Inf(1), 1}, {math.NaN(), 1}} {
		p.SetGain(tc[0])
		if p.Gain() != tc[1] {
			t.Errorf("SetGain(%v) -> %v, want %v", tc[0], p.Gain(), tc[1])
		}
	}
}
