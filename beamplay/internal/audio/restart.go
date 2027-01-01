package audio

import (
	"errors"
	"io"
	"math"
	"time"
)

// PCM stays here while the device is paused. Seek/decode work can take long
// enough for the video to move: trim prepared PCM against a fresh clock before
// committing it, rather than seeking again against another moving target.
type audioRestart struct {
	started      time.Time
	blocks       []*Block
	failedChecks int
	aligned      bool
}

func (p *playbackPump) now() time.Time {
	if p.timeNow != nil {
		return p.timeNow()
	}
	return time.Now()
}

func (p *playbackPump) discardRestart() {
	if p.restart != nil {
		for _, b := range p.restart.blocks {
			b.Close()
		}
		p.restart = nil
	}
}

// A changed generation or a pause during preparation must retire the old PCM.
// The next owner tick will adopt that clock normally. Never resume old audio.
func (p *playbackPump) restartClock(clock Clock) (Clock, bool, error) {
	if p.clockNow == nil {
		return clock, true, nil
	}
	fresh, valid := p.clockNow()
	if valid && validClock(fresh) && !fresh.Paused && fresh.Generation == clock.Generation {
		return fresh, true, nil
	}
	p.anchored = false
	p.status.Paused, p.status.Ready = true, false
	p.discardRestart()
	if err := p.device.Pause(); err != nil {
		return clock, false, err
	}
	return clock, false, p.device.Clear()
}

func (r *audioRestart) trim(target float64) float64 {
	for len(r.blocks) > 0 {
		b := r.blocks[0]
		b.TrimBefore(target)
		if b.Frames > 0 {
			break
		}
		b.Close()
		r.blocks[0] = nil
		r.blocks = r.blocks[1:]
	}
	seconds := 0.0
	for _, b := range r.blocks {
		seconds += b.Duration()
	}
	return seconds
}

func (p *playbackPump) prepareRestart(clock Clock, stepStarted time.Time) (Clock, bool, error) {
	// Preroll blocks are often much cheaper than a tick: a fixed 16-block
	// limit made a 1-3 ms decode wait through many 10 ms ticks. Spend at most
	// 2 ms here (plus one indivisible decoder/device call), then yield so
	// pause/seek/device changes remain prompt even on slow input. Include
	// the seek/device work already done this tick in the same budget, but
	// always give prepared audio one chance to commit.
	deadline := stepStarted.Add(2 * time.Millisecond)
	for count := 0; count < 256 && (count == 0 || p.now().Before(deadline)); count++ {
		var ok bool
		var err error
		clock, ok, err = p.restartClock(clock)
		if !ok || err != nil {
			return clock, false, err
		}
		latency, err := p.device.Latency()
		if err != nil {
			return clock, false, err
		}
		// Keep the signed due time: before file zero, sample zero is
		// still in the future. Only the decoder seek is clamped to zero.
		target := clock.MediaPTS + latency.BackendBufferSeconds*clock.PlannedSpeed - p.controller.DeviceOffset
		seconds := p.restart.trim(target)
		if len(p.restart.blocks) > 0 {
			// A track may start later than the seek target. Hold its first
			// block until it is due, allowing 2 ms for clock-read jitter.
			// The final 5 ms check still decides whether to commit.
			if p.restart.blocks[0].PTS > target+.002 {
				return clock, false, nil
			}
			if seconds >= p.queueTarget*p.ratio || p.status.EOF {
				return p.commitRestart(clock)
			}
		}
		if p.status.EOF {
			return clock, false, nil // no PCM: no Resume and no false ready
		}
		end := target
		if n := len(p.restart.blocks); n > 0 {
			last := p.restart.blocks[n-1]
			end = last.PTS + last.Duration()
		}
		b, err := p.nextTimelineBlock(end, len(p.restart.blocks) > 0)
		if errors.Is(err, io.EOF) {
			p.status.EOF = true
			continue
		}
		if err != nil {
			return clock, false, err
		}
		if b == nil {
			return clock, false, errors.New("audio: decoder returned nil PCM block")
		}
		if b.Rate != p.format.Rate || b.Channels != p.format.Channels {
			b.Close()
			return clock, false, errors.New("audio: mid-stream PCM format change requires track re-open")
		}
		p.restart.blocks = append(p.restart.blocks, b)
	}
	return clock, false, nil // bounded work; continue preparation next tick
}

func (p *playbackPump) commitRestart(clock Clock) (Clock, bool, error) {
	for _, b := range p.restart.blocks {
		if err := p.device.QueueBlock(b); err != nil {
			return clock, false, err
		}
		p.queuedEnd = b.PTS + b.Duration()
	}
	latency, err := p.device.Latency()
	if err != nil {
		return clock, false, err
	}
	var ok bool
	clock, ok, err = p.restartClock(clock)
	if !ok || err != nil {
		return clock, false, err
	}
	offset := clock.MediaPTS - (p.queuedEnd - latency.Seconds()*clock.PlannedSpeed + p.controller.DeviceOffset)
	// Queue submission itself can stall. Keep the PCM to trim/refill on the
	// next tick, without another decoder seek. This bound applies only while
	// paused at restart; never drop PCM to chase the clock during playback.
	p.restart.aligned = math.Abs(offset) <= .005
	if !p.restart.aligned {
		p.restart.failedChecks++
		// Broken timestamps may never agree with the queued sample count.
		// After ten attempts (normally about 100 ms), use the current
		// trimmed queue rather than leaving audio silently paused forever.
		if p.restart.failedChecks < 10 {
			return clock, false, p.device.Clear()
		}
	}
	if err := p.device.Resume(); err != nil {
		return clock, false, err
	}
	clock, ok, err = p.restartClock(clock)
	if !ok || err != nil {
		return clock, false, err
	}
	for _, b := range p.restart.blocks {
		p.status.QueuedFrames += uint64(b.Frames)
	}
	p.discardRestart()
	p.status.Paused = false
	return clock, true, nil
}
