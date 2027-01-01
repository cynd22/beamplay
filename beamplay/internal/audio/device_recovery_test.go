package audio

import (
	"errors"
	"math"
	"testing"
	"time"
)

type faultsOnceGainDevice struct {
	modelDevice
	gainCalls int
}

func (d *faultsOnceGainDevice) SetGain(float64) error {
	d.gainCalls++
	if d.gainCalls == 1 {
		return errors.New("injected first SDL gain failure")
	}
	return nil
}

// A failed initialization call must either discard the half-open device or
// finish initializing it on retry. In particular it must still identify the
// device and use that device's saved synchronization offset.
func TestGainFailureDoesNotSkipDeviceCalibration(t *testing.T) {
	release := make(chan struct{})
	device := &faultsOnceGainDevice{modelDevice: modelDevice{name: "headphones", paused: true, backend: .02}}
	p, err := NewPlayback("fake", PlaybackOptions{
		DeviceOffset: .1, DeviceOffsets: map[string]float64{"headphones": -.2}, OffsetExtra: .05,
		TickInterval: 2 * time.Millisecond,
		DecoderFactory: func(string) (PCMDecoder, error) {
			<-release
			return &modelDecoder{}, nil
		},
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) { return device, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	p.SetGain(.25)
	close(release)
	defer closePlayback(t, p)
	failed := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error != "" })
	t.Logf("failure: ready=%t name=%q offset=%g error=%q", failed.Ready, failed.DeviceName, failed.DeviceOffset, failed.Error)
	recovered := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.Error == "" })
	if recovered.DeviceName != "headphones" || math.Abs(recovered.BaseOffset-(-.2)) > 1e-9 || math.Abs(recovered.DeviceOffset-(-.15)) > 1e-9 {
		t.Fatalf("recovery skipped device initialization: ready=%t name=%q base=%g offset=%g; want headphones, base=-0.2, offset=-0.15", recovered.Ready, recovered.DeviceName, recovered.BaseOffset, recovered.DeviceOffset)
	}
}
