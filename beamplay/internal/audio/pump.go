package audio

import (
	"errors"
	"io"
	"math"
	"time"
)

type playbackPump struct {
	decoder                       PCMDecoder
	factory                       func(DeviceFormat) (PlaybackDevice, error)
	offsetForDevice               func(string) (offset, base float64)
	device                        PlaybackDevice
	pending                       *Block
	controller                    Controller
	status                        PlaybackStatus
	queueTarget, queuedEnd, ratio float64
	anchored, freeRun             bool
	// Restart preparation belongs to the audio owner, never the refresh path.
	restart       *audioRestart
	clockNow      func() (Clock, bool)
	timeNow       func() time.Time
	logRestart    func(uint64, time.Duration, float64, bool)
	logOffsetStep func(offsetStep)
	offsetTrace   offsetTrace
	warmup        *deviceWarmup
	logWarmup     func(time.Duration)
	// driftOn enables drift (in free-run only): the ratio is the planned
	// speed bent by drift.Correction, a few ppm (drift.go).
	driftOn bool
	drift   driftCorrector
	// idleEOF records the clock generation at which the decoder was found at
	// EOF with no device open, so it is rewound once per generation.
	idleEOF           bool
	idleEOFGeneration uint64
	lastDeviceOffset  float64
	format            DeviceFormat
	// gain is the wanted output gain; appliedGain what the open device has
	// (a new SDL stream starts at unity, so unity needs no call).
	gain, appliedGain float64
}

// applyGain sets the wanted gain on the open device when it differs.
func (p *playbackPump) applyGain() error {
	if p.device == nil || p.gain == p.appliedGain {
		return nil
	}
	g, ok := p.device.(interface{ SetGain(float64) error })
	if !ok {
		return nil
	}
	if err := g.SetGain(p.gain); err != nil {
		return err
	}
	p.appliedGain = p.gain
	return nil
}

func validClock(c Clock) bool {
	return !math.IsNaN(c.MediaPTS) && !math.IsInf(c.MediaPTS, 0) && c.MediaPTS >= 0 && !math.IsNaN(c.PlannedSpeed) && !math.IsInf(c.PlannedSpeed, 0) && c.PlannedSpeed >= .01 && c.PlannedSpeed <= 100
}
func (p *playbackPump) closeDevice() {
	p.warmup = nil
	p.discardRestart()
	if p.device != nil {
		p.device.Pause()
		p.device.Clear()
		p.device.Close()
		p.device = nil
	}
	p.appliedGain = 1
	p.status.Ready, p.status.Paused = false, true
	p.status.Latency = Latency{}
	p.status.DeviceName, p.status.Driver = "", ""
}
func (p *playbackPump) close() {
	p.closeDevice()
	if p.pending != nil {
		p.pending.Close()
		p.pending = nil
	}
	if p.decoder != nil {
		p.decoder.Close()
	}
}

// switchDecoder replaces the decoder with one on another track and drops
// the anchor, so the next unpaused step pauses, clears, seeks the new
// decoder to the video clock and refills: the same re-anchor a seek does.
// The device is kept when the new track has the same PCM format (one block
// is decoded here to learn it); otherwise it is reopened for the new format.
// A nil decoder (a loaded file without audio) closes the device.
func (p *playbackPump) switchDecoder(decoder PCMDecoder, track int) {
	p.discardRestart()
	if p.pending != nil {
		p.pending.Close()
		p.pending = nil
	}
	if p.decoder != nil {
		p.decoder.Close()
	}
	p.decoder = decoder
	p.anchored, p.idleEOF = false, false
	p.status.EOF, p.status.HasAudio, p.status.Track = false, true, track
	p.controller.Reset()
	if decoder == nil { // a loaded file without audio: silent, as ErrNoAudio
		p.closeDevice()
		p.status.HasAudio, p.status.Ready, p.status.Track = false, true, -1
		return
	}
	if p.device == nil {
		return
	}
	block, err := decoder.Next()
	if err != nil || block == nil {
		// No format to compare (empty track or a decode error): reopen; the
		// device-less path reports what is wrong.
		p.closeDevice()
		return
	}
	if block.Rate != p.format.Rate || block.Channels != p.format.Channels {
		p.closeDevice()
		p.pending = block
		return
	}
	block.Close()
}

func (p *playbackPump) step(clock Clock, dt float64, reopen bool) error {
	stepStarted := p.now()
	var observedAt time.Time
	if p.logOffsetStep != nil {
		observedAt = stepStarted
	}
	if !validClock(clock) {
		return errors.New("audio: invalid video cycle clock")
	}
	p.status.VideoPTS, p.status.DeviceOffset = clock.MediaPTS, p.controller.DeviceOffset
	if p.lastDeviceOffset != p.controller.DeviceOffset {
		p.anchored = false
		p.controller.Reset()
		p.lastDeviceOffset = p.controller.DeviceOffset
	}
	if reopen {
		p.closeDevice()
		p.anchored = false
		p.controller.Reset()
		p.status.DeviceChanges++
	}
	if p.device == nil {
		if p.pending == nil {
			block, err := p.decoder.Next()
			// The decoder may have read ahead to EOF before the device was
			// closed (device change near the end, then a seek back). Rewind
			// it to the video clock once per device change or clock
			// generation; the anchoring below then seeks precisely.
			if errors.Is(err, io.EOF) && (reopen || !p.idleEOF || p.idleEOFGeneration != clock.Generation) {
				if err = p.decoder.Seek(clock.MediaPTS); err != nil {
					return err
				}
				block, err = p.decoder.Next()
			}
			if errors.Is(err, io.EOF) {
				p.idleEOF, p.idleEOFGeneration = true, clock.Generation
				p.status.Ready, p.status.EOF = true, true
				return nil
			}
			if err != nil {
				return err
			}
			if block == nil {
				return errors.New("audio: decoder returned nil PCM block")
			}
			p.pending = block
			p.idleEOF = false
		}
		p.format = DeviceFormat{p.pending.Rate, p.pending.Channels, clock.PlannedSpeed}
		device, err := p.factory(p.format)
		if err != nil {
			if device != nil {
				device.Close()
			}
			return err
		}
		if device == nil {
			return errors.New("audio: device factory returned nil")
		}
		p.device = device
		p.appliedGain = 1
		if err := p.applyGain(); err != nil { // before any sample can play
			p.closeDevice() // retry must repeat all device initialization
			return err
		}
		p.status.Paused = true
		if named, ok := device.(interface{ DeviceName() string }); ok {
			p.status.DeviceName = named.DeviceName()
		}
		if driver, ok := device.(interface{ Driver() string }); ok {
			p.status.Driver = driver.Driver()
		}
		if p.offsetForDevice != nil {
			p.controller.DeviceOffset, p.status.BaseOffset = p.offsetForDevice(p.status.DeviceName)
			p.lastDeviceOffset = p.controller.DeviceOffset
			p.status.DeviceOffset = p.controller.DeviceOffset
		}
		// A new device has a clock of its own: relearn its rate.
		p.drift.reset()
		p.ratio = clock.PlannedSpeed
		if err := p.device.SetSpeed(p.ratio); err != nil {
			p.closeDevice()
			return err
		}
	}
	if clock.Paused {
		p.discardRestart()
		if !p.status.Paused || p.anchored || p.warmup != nil {
			if err := p.device.Pause(); err != nil {
				return err
			}
			if err := p.device.Clear(); err != nil {
				return err
			}
			p.anchored = false
			p.warmup = nil
			p.controller.Reset()
		}
		p.status.Paused, p.status.Ready, p.status.Generation = true, true, clock.Generation
		p.status.Ratio = p.ratio
		return nil
	}
	// Once ongoing playback exhausts its queue, refilling old PCM would
	// preserve the entire interruption as a permanent A/V offset. Reuse
	// fresh-clock restart alignment; EOF draining must stay stopped.
	if p.anchored && p.restart == nil && !p.status.Paused && !p.status.EOF {
		latency, err := p.device.Latency()
		if err != nil {
			return err
		}
		// Queue estimates can carry a few milliseconds of noise. A
		// nearly empty queue plus a clear timestamp deficit is also an
		// interruption, rather than the small drift we correct by rate.
		late := clock.MediaPTS - (p.queuedEnd - latency.Seconds()*clock.PlannedSpeed + p.controller.DeviceOffset)
		if latency.QueueSeconds <= 0 || (latency.QueueSeconds < .015 && late > .030) {
			p.anchored = false
		}
	}
	if !p.anchored || p.status.Generation != clock.Generation {
		if cold, ok := p.device.(interface{ NeedsStartupWarmup() bool }); ok && cold.NeedsStartupWarmup() {
			ready, err := p.warmDevice()
			if err != nil {
				p.warmup = nil
			}
			if err != nil || !ready {
				return err
			}
		}
		p.discardRestart()
		p.restart = &audioRestart{started: p.now()}
		p.status.Paused, p.status.Ready = true, false
		if err := p.device.Pause(); err != nil {
			return err
		}
		if err := p.device.Clear(); err != nil {
			return err
		}
		latency, err := p.device.Latency()
		if err != nil {
			return err
		}
		// Skip unavailable startup/seek audio preroll so the first audible
		// sample follows the independently running video clock. Unreported
		// acoustic delay is represented by the saved signed device offset.
		target := math.Max(0, clock.MediaPTS+latency.BackendBufferSeconds*clock.PlannedSpeed-p.controller.DeviceOffset)
		if p.pending != nil {
			p.pending.Close()
			p.pending = nil
		}
		if err := p.decoder.Seek(target); err != nil {
			return err
		}
		p.queuedEnd, p.status.Generation, p.status.EOF = target, clock.Generation, false
		p.status.AudioPTS = target
		p.controller.Reset()
		// A new baseline; the learned rate is kept, so the ratio does not
		// step back to the bare planned speed here.
		p.drift.anchor()
		p.ratio = p.freeRunRatio(clock.PlannedSpeed)
		if err := p.device.SetSpeed(p.ratio); err != nil {
			return err
		}
		p.format.PlannedSpeed = clock.PlannedSpeed
		p.anchored = true
	}
	restart := p.restart
	if restart != nil {
		var ready bool
		var err error
		clock, ready, err = p.prepareRestart(clock, stepStarted)
		if err != nil || !ready {
			return err
		}
	}
	latency, err := p.device.Latency()
	if err != nil {
		return err
	}
	queueBefore := latency.QueueSeconds
	queued, timestampGap := 0.0, 0.0
	// Audio work is bounded per update, independent of the refresh owner. SDL
	// copies each block; its C PCM allocation can retire immediately afterward.
	for count := 0; restart == nil && count < 16 && latency.QueueSeconds < p.queueTarget && !p.status.EOF; count++ {
		block, err := p.nextTimelineBlock(p.queuedEnd, true)
		if errors.Is(err, io.EOF) {
			p.status.EOF = true
			break
		}
		if err != nil {
			return err
		}
		if block == nil {
			return errors.New("audio: decoder returned nil PCM block")
		}
		// Free-run: a block starting a few ms before the previous one ended
		// is container timestamp rounding, not overlap; trimming it cut
		// samples out of nearly every block (crackle). Seek preroll overlaps
		// by far more and is still trimmed.
		if !p.freeRun || p.queuedEnd-block.PTS > .01 {
			block.TrimBefore(p.queuedEnd)
		}
		if block.Frames == 0 {
			block.Close()
			continue
		}
		if block.Rate != p.format.Rate || block.Channels != p.format.Channels {
			block.Close()
			return errors.New("audio: mid-stream PCM format change requires track re-open")
		}
		err = p.device.QueueBlock(block)
		if err == nil {
			queued += block.Duration()
			timestampGap += block.PTS - p.queuedEnd
			p.queuedEnd = block.PTS + block.Duration()
			p.status.QueuedFrames += uint64(block.Frames)
		}
		block.Close()
		if err != nil {
			return err
		}
		latency, err = p.device.Latency()
		if err != nil {
			return err
		}
	}
	if p.status.Paused {
		if err := p.device.Resume(); err != nil {
			return err
		}
	}
	p.status.Paused, p.status.Ready = false, true
	// A gap of more than 100 ms between owner ticks means the audio owner
	// stalled; drift measurement skips across it.
	gap := dt > .1
	if dt > .1 {
		dt = .1
	}
	p.status.AudioPTS = p.queuedEnd - latency.Seconds()*clock.PlannedSpeed + p.controller.DeviceOffset
	p.status.VideoPTS = clock.MediaPTS
	p.status.AVOffsetSeconds = clock.MediaPTS - p.status.AudioPTS
	if p.freeRun {
		if p.driftOn {
			// Only clean playback measures drift: a stale (extrapolated)
			// video clock, a draining queue at EOF or a stalled owner
			// restarts the settle time instead.
			if p.status.StaleClock || p.status.EOF || gap {
				p.drift.interrupt()
			} else {
				p.drift.sample(p.status.AVOffsetSeconds, dt)
			}
		}
		p.ratio = p.freeRunRatio(clock.PlannedSpeed)
	} else {
		p.ratio = p.controller.Ratio(clock.PlannedSpeed, clock.MediaPTS, p.queuedEnd, latency.Seconds(), dt)
	}
	if err := p.device.SetSpeed(p.ratio); err != nil {
		return err
	}
	p.status.Ratio, p.status.Latency = p.ratio, latency
	p.status.RateCorrection, p.status.DriftError, p.status.DriftJumps = p.drift.Correction, p.drift.Error, p.drift.Jumps
	if restart != nil {
		p.status.Restarts++
		if p.logRestart != nil {
			p.logRestart(clock.Generation, p.now().Sub(restart.started), p.status.AVOffsetSeconds, restart.aligned)
		}
	}
	if p.logOffsetStep != nil {
		p.offsetTrace.record(p, observedAt, clock, queueBefore, queued, timestampGap, restart != nil)
	}
	return nil
}

// freeRunRatio is the free-run resampling ratio: the planned speed, bent by
// the drift correction when it is on (zero otherwise).
func (p *playbackPump) freeRunRatio(planned float64) float64 {
	if !p.freeRun || !p.driftOn {
		return planned
	}
	return planned * (1 + p.drift.Correction)
}
