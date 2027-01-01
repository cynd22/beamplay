package look

import (
	"math"
	"slices"
	"time"
)

// Deflicker (look key deflicker, 0-1) cancels film-scan exposure flicker:
// fast whole-frame brightness swings of a few percent, several times a
// second, that come from the scan, not the scene. Per source frame the GPU
// measures the mean linear luma of DeflickerGrid x DeflickerGrid cells of
// the picture (gpu.LookMean); Update turns them into a gain for that same
// frame, applied in linear light before scanlines and beam (gpu.LookGain).
//
// The model: flicker scales the whole frame by one factor, so the frame's
// exposure step is the light-weighted median of the cells' log changes
// (motion, burned-in text or a moving highlight move only some cells; the
// subtitles beamplay draws are added after the gain, never measured), and its
// spread (the weighted median absolute deviation) is small. Steps add up
// to an exposure level R. Its base P is a 3-tap filter (3/4, 1/2, -1/4 of
// the last three levels) with a zero at the frame rate (frame-to-frame
// alternation, a common pattern in flickering Blu-ray animation, goes
// completely) that follows a ramp with no lag, held between this level and
// the last (so a step is followed after one frame and a fade's end doesn't
// overshoot). An exponential smoother S with time constant window evens
// out slower swings, held within a band of P. The band is the flicker the
// footage has shown, not a constant: twice the mean |R - P| (alternation)
// plus twice the part of P's movement that went nowhere (mean |dP| minus
// |mean dP|: slow and random flicker; a fade or a step moves one way), at
// most deflickerBand. The evidence describes the footage, not the scene:
// it is kept across cuts and seeks, but fades with time (deflickerMemory,
// whatever the window, and over reset frames too: a fade from black resets
// on its dark frames), rises faster than it fades (deflickerRise: a
// flickering show is corrected within a few frames), starts at none (a
// file opening on a fade from black is left alone) and is forgotten on a
// file load (Forget). On clean footage the band closes, so a fade or an
// exposure step passes untouched; on flickering footage a fade lags by at
// most about the flicker removed, and the first frames of a flickering
// file, before any flicker was seen, pass uncorrected.
// (A fixed 4 % band on a 2-frame mean held fades and steps up to ~9 % off
// the source; a trend-following smoother overshot by ~7 % after a fade.)
// The gain moves the frame from R to S, scaled by strength and clamped to
// DeflickerMaxGain and to deflickerReach x the flicker seen: footage that
// doesn't flicker is left alone (an in-scene flash or step under the cut
// threshold is not spread over its neighbours by P), flickering footage
// gets what it needs.
//
// A cut resets the filter (gain 1 on the cut frame, nothing carried over):
// a step bigger than deflickerJump, a spread bigger than deflickerSpread
// (the picture changed shape, not exposure), a frame too dark to measure,
// or a gap of more than deflickerGap between frames. The player also resets
// it on every seek to another frame (a paused redraw of the frame on screen
// re-runs that frame's own step instead: picture/deflicker.go).
type Deflicker struct {
	prev   [DeflickerCells]float64 // last frame's cell levels (log)
	light  [DeflickerCells]float64 // last frame's cell means (weights)
	order  [DeflickerCells]int
	step   [DeflickerCells]float64
	weight [DeflickerCells]float64
	have   bool
	at     time.Duration
	// r is the exposure level (r1, r2 the two frames before), s its
	// smoothing, n the steps since the last reset, pLast the last base.
	r, r1, r2, s, pLast float64
	n                   int
	// The footage's flicker (kept across resets): amp is the mean |R - P|,
	// wander and drift the mean |dP| and mean dP.
	amp, wander, drift float64
}

const (
	// DeflickerGrid is the measurement grid's cells per side.
	DeflickerGrid  = 16
	DeflickerCells = DeflickerGrid * DeflickerGrid
	// DeflickerMaxGain bounds the gain to [1/DeflickerMaxGain,
	// DeflickerMaxGain]: about +/-10 %, well above real scan flicker (3-4 %).
	DeflickerMaxGain = 1.1

	deflickerFloor  = 1e-3   // linear light added before the log (black cells)
	deflickerDark   = 2e-3   // frame mean below this: too dark to measure (reset)
	deflickerJump   = 0.15   // |exposure step| above this (~16 %) is a cut
	deflickerSpread = 0.2    // cells' weighted MAD above this is a cut
	deflickerGap    = 0.25e9 // ns between frames above this: reset
	deflickerBand   = 0.04   // the smoother stays at most this far from the base P (log)
	deflickerMemory = 0.5    // s: the flicker evidence fades with this time constant
	deflickerRise   = 0.35   // s: and rises with this one
	// s: P's moves (wander, drift) are remembered this long, so a fade's
	// one-way movement has gone before a later step the other way.
	deflickerMoveMemory = 0.25
	deflickerReach      = 1.5 // the gain corrects at most this x the flicker seen (log)
)

// DeflickerStep is one frame's measurement and decision (for logs/tests).
type DeflickerStep struct {
	Gain, Step, Spread, Mean float64
	Reset                    bool
}

// Reset forgets every frame seen: the next frame passes at gain 1. The
// flicker evidence (the footage's) stays.
func (f *Deflicker) Reset() { f.have = false }

// Forget is Reset for another file: the flicker evidence goes too.
func (f *Deflicker) Forget() { f.have, f.amp, f.wander, f.drift = false, 0, 0, 0 }

// Update takes frame t's cell means (linear luma, DeflickerCells of them,
// row by row) and returns its gain. strength 0-1 scales the correction;
// window (seconds, > 0) is the smoothing time constant.
func (f *Deflicker) Update(cells []float32, t time.Duration, strength, window float64) DeflickerStep {
	var mean float64
	for i := range DeflickerCells {
		c := 0.0
		if i < len(cells) && cells[i] > 0 && !math.IsInf(float64(cells[i]), 0) {
			c = float64(cells[i])
		}
		f.weight[i] = c // this frame's light, kept below
		mean += c
	}
	mean /= DeflickerCells
	s := DeflickerStep{Gain: 1, Mean: mean}
	dt := float64(t - f.at)
	// The evidence fades with the time since the last frame (a seek or a
	// gap keeps it as it was).
	fade, rise, fadeMove := 1.0, 0.0, 1.0
	if f.have && dt > 0 && dt <= deflickerGap {
		fade, rise = math.Exp(-dt/1e9/deflickerMemory), 1-math.Exp(-dt/1e9/deflickerRise)
		fadeMove = math.Exp(-dt / 1e9 / deflickerMoveMemory)
	}
	reset := !f.have || len(cells) != DeflickerCells || mean < deflickerDark || !(dt > 0) || dt > deflickerGap || !(window > 0)
	total := 0.0
	for i := range DeflickerCells {
		c := f.weight[i]
		level := math.Log(c + deflickerFloor)
		if !reset {
			f.step[i] = level - f.prev[i]
			f.order[i] = i
			total += c + f.light[i]
		}
		// The medians use step and light, so retain this level now instead
		// of computing its logarithm again after sorting.
		f.prev[i] = level
	}
	if !reset {
		s.Step = f.median(total, func(i int) float64 { return f.step[i] })
		s.Spread = f.median(total, func(i int) float64 { return math.Abs(f.step[i] - s.Step) })
		reset = math.Abs(s.Step) > deflickerJump || s.Spread > deflickerSpread
	}
	f.light = f.weight
	f.at, f.have = t, true
	if reset {
		f.r, f.r1, f.r2, f.s, f.n = 0, 0, 0, 0, 0
		// What wandered stays as evidence (fading); the direction belongs
		// to the old scene.
		f.amp *= fade
		f.wander, f.drift = fadeMove*max(f.wander-math.Abs(f.drift), 0), 0
		s.Reset = true
		return s
	}
	f.n++
	f.r2, f.r1, f.r = f.r1, f.r, f.r+s.Step
	a := 1 - math.Exp(-dt/1e9/window)
	// The band and reach come from the flicker seen before this frame, so a
	// lone step or flash doesn't license its own correction.
	seen := 2*f.amp + 2*max(f.wander-math.Abs(f.drift), 0)
	var p float64
	if f.n == 1 { // two levels: the 2-frame mean, as far as flicker was seen
		p = min(max((f.r+f.r1)/2, f.r-f.amp), f.r+f.amp)
	} else {
		p = .75*f.r + .5*f.r1 - .25*f.r2
		p = min(max(p, min(f.r, f.r1)), max(f.r, f.r1))
		if e := math.Abs(f.r - p); e > f.amp {
			f.amp += rise * (e - f.amp)
		} else {
			f.amp = e + fade*(f.amp-e)
		}
		if f.n > 2 {
			// A move bigger than the band isn't flicker's (a fade, a step).
			d := min(max(p-f.pLast, -deflickerBand), deflickerBand)
			f.wander = math.Abs(d) + fadeMove*(f.wander-math.Abs(d))
			f.drift = d + fadeMove*(f.drift-d)
		}
		f.pLast = p
	}
	band := min(deflickerBand, seen)
	f.s += a * (p - f.s)
	f.s = min(max(f.s, p-band), p+band)
	limit := min(math.Log(DeflickerMaxGain), deflickerReach*seen)
	g := min(max(f.s-f.r, -limit), limit) * min(max(strength, 0), 1)
	s.Gain = math.Exp(g)
	return s
}

// median is the light-weighted median of v over the cells (weights: the
// cell's light in this and the last frame, so black cells and bars don't
// vote). f.order is sorted in place.
func (f *Deflicker) median(total float64, v func(int) float64) float64 {
	slices.SortFunc(f.order[:], func(a, b int) int {
		x, y := v(a), v(b)
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	half, acc := total/2, 0.0
	for _, i := range f.order {
		acc += f.weight[i] + f.light[i]
		if acc >= half {
			return v(i)
		}
	}
	return 0
}
