package audio

import "math"

// Drift correction for free-run audio.
//
// Free-run plays audio at the planned speed. The sound device's clock and the
// panel's clock can differ by a few tens of ppm; SDL's whole-Hz rate also
// leaves a rounding residual. The queue-based A/V offset
// (PlaybackStatus.AVOffsetSeconds: video minus estimated audible audio)
// crept by ~45-77 ms per hour before nearest-Hz rounding. driftCorrector
// bends the resampling ratio by a tiny, slowly changing amount to cancel it:
//
//	ratio = planned speed × (1 + Correction)
//
// A positive offset (video ahead) needs faster audio, so Correction > 0.
//
// What it acts on is the offset *relative to a baseline* taken after each
// anchor (seek, resume, track/file switch, device offset change, error
// recovery), averaged over driftWindow seconds. So it never acts on a static
// offset the anchor left; it only removes what accumulates while playing.
// The learned rate (the integral) survives anchors, because the clock
// mismatch belongs to the device, not the position; a new device starts over.
//
// It never snaps: Correction moves at most driftStep per driftWindow and is
// capped at ±driftMax, and an accumulated error is worked off at that rate.
type driftCorrector struct {
	// Correction is the fraction applied to the ratio; Error the windowed
	// offset minus the baseline (what the loop drives to zero), seconds.
	Correction, Error float64
	// Updates counts ratio updates; Jumps counts window-to-window offset
	// steps too big to be drift (absorbed into the baseline, not corrected).
	Updates, Jumps uint64
	integral       float64
	baseline, last float64
	haveBaseline   bool
	settled        float64 // seconds of clean playback since anchor/interrupt
	sum, span      float64 // current window: Σ offset·dt and Σ dt
}

const (
	// driftMax caps the correction at 200 ppm (0.02 %, 0.35 cent of pitch):
	// five times below the old loop's ±0.1 %, ~10× the largest need measured
	// (45-77 ms/h, i.e. 12-21 ppm) and 2× a worst-case pair of
	// ±50 ppm crystals.
	driftMax = 200e-6
	// driftStep is the most Correction moves per update: 6 ppm per 30 s,
	// i.e. 0.2 ppm/s on average; zero to the full cap takes 1000 s. This
	// limits the requested correction: SDL's applied rate changes in whole
	// Hz (20.8 ppm, 0.036 cent at 48 kHz), not in 6 ppm steps.
	driftStep = 6e-6
	// driftDeadband: closer than 1 ppm to the target the ratio is left
	// alone, so measurement noise does not nudge it every window (the
	// integral still removes the residual).
	driftDeadband = 1e-6
	// driftWindow is the averaging window and the shortest interval
	// between ratio updates, seconds of playback.
	driftWindow = 30.0
	// driftSettle is the playback skipped after an anchor or interruption
	// before a window counts. Real logs show the estimate stepping by up to
	// ~0.3 s within 30 s of every anchor and then holding (reviews/
	// 2026-11-12-av-drift.md); that step is not drift and lands in the
	// baseline, never in the correction.
	driftSettle = 30.0
	// driftJump: a window mean that moves more than this from the previous
	// one is a discontinuity (underrun, clock step), not drift: 15 ms per
	// 30 s window is 500 ppm, far past anything two clocks do. It shifts the
	// baseline so the loop neither chases nor forgets the drift so far.
	// A 15-30 ms step split across two windows can stay below this threshold
	// in both; it is then worked off slowly instead of absorbed.
	driftJump = .015
	// PI gains on Error (seconds): critically damped, natural period
	// ~1 h (ω = 1/600 s). A steady 30 ppm mismatch peaks near 7 ms.
	driftKp = 1 / 300.0
	driftKi = 1 / 360000.0
)

// reset forgets everything: a new device has a clock of its own.
func (d *driftCorrector) reset() { *d = driftCorrector{} }

// anchor starts a new baseline after audio was re-anchored to the video
// clock; the learned rate is kept.
func (d *driftCorrector) anchor() {
	d.haveBaseline, d.Error = false, 0
	d.interrupt()
}

// interrupt drops the window in progress and waits driftSettle again: the
// video clock went stale, audio hit EOF, or the audio owner missed ticks.
// The baseline stays; a step across the gap is caught as a jump.
func (d *driftCorrector) interrupt() { d.settled, d.sum, d.span = 0, 0, 0 }

// target is the correction the PI loop wants for the current Error.
func (d *driftCorrector) target() float64 {
	return math.Max(-driftMax, math.Min(driftMax, driftKp*d.Error+d.integral))
}

// sample feeds one clean offset measurement covering dt seconds of
// playback. It reports whether Correction changed.
func (d *driftCorrector) sample(offset, dt float64) bool {
	if dt <= 0 || math.IsNaN(offset) || math.IsInf(offset, 0) {
		return false
	}
	if d.settled < driftSettle {
		d.settled += dt
		return false
	}
	d.sum += offset * dt
	d.span += dt
	if d.span < driftWindow {
		return false
	}
	mean := d.sum / d.span
	d.sum, d.span = 0, 0
	if !d.haveBaseline {
		d.baseline, d.last, d.haveBaseline = mean, mean, true
		return false
	}
	if math.Abs(mean-d.last) > driftJump {
		d.baseline += mean - d.last
		d.Jumps++
	}
	d.last = mean
	d.Error = mean - d.baseline
	d.integral = math.Max(-driftMax, math.Min(driftMax, d.integral+driftKi*d.Error*driftWindow))
	want := d.target() - d.Correction
	if math.Abs(want) < driftDeadband {
		return false
	}
	next := d.Correction + math.Max(-driftStep, math.Min(driftStep, want))
	d.Correction = next
	d.Updates++
	return true
}
