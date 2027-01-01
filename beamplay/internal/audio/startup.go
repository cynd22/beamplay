package audio

import (
	"errors"
	"math"
	"time"
)

type deviceWarmup struct {
	started time.Time
	queued  float64
}

// A full queue that does not drain after Resume is not an audible clock.
// Start an asynchronous device on silence, then pause/clear and use the
// existing fresh-clock restart once it has pulled samples. A long pause can
// leave a device cold again, so verify at restarts, never in steady playback.
func (p *playbackPump) warmDevice() (bool, error) {
	p.status.Paused, p.status.Ready = true, false
	if p.warmup == nil {
		if err := p.device.Pause(); err != nil {
			return false, err
		}
		if err := p.device.Clear(); err != nil {
			return false, err
		}
		frames := max(1, int(math.Ceil(float64(p.format.Rate)*.25)))
		b, err := silenceBlock(p.format.Rate, p.format.Channels, frames)
		if err != nil {
			return false, err
		}
		err = p.device.QueueBlock(b)
		b.Close()
		if err != nil {
			return false, err
		}
		latency, err := p.device.Latency()
		if err != nil {
			return false, err
		}
		p.warmup = &deviceWarmup{started: p.now(), queued: latency.QueueSeconds}
		if err := p.device.Resume(); err != nil {
			return false, err
		}
		return false, nil
	}
	latency, err := p.device.Latency()
	if err != nil {
		return false, err
	}
	if p.warmup.queued-latency.QueueSeconds >= 1/float64(p.format.Rate) {
		if p.logWarmup != nil {
			p.logWarmup(p.now().Sub(p.warmup.started))
		}
		p.warmup = nil
		// The caller immediately pauses/clears before preparing real PCM.
		return true, nil
	}
	if p.now().Sub(p.warmup.started) > 2*time.Second {
		p.warmup = nil
		if err := p.device.Pause(); err != nil {
			return false, err
		}
		if err := p.device.Clear(); err != nil {
			return false, err
		}
		return false, errors.New("audio: device did not consume startup silence")
	}
	return false, nil
}
