// Package present owns Wayland/window and direct-display presentation, raw input
// and hardware feedback, plus deterministic headless timing traces.
// It reports raw keys; their plain-player meanings belong to player/keys.go.
package present

import (
	"errors"
	"math"
)

type Feedback struct {
	MSC                                     uint64
	VblankIndex                             uint64
	PhaseSource                             string
	Discontinuity                           bool
	RecoveredMSC                            uint64
	SequenceStatus                          string
	SequenceSource                          string
	OutputIdentityReason                    string
	OutputVerified                          bool
	OutputGeneration                        uint32
	TimestampNS                             int64
	RefreshNS                               uint32
	HardwareClock                           bool
	VSync                                   bool
	Discarded                               bool
	PresentID                               uint64
	SubmitNS, SubmitReturnNS, PresentCallNS int64
	// Wake chain of the refresh that rendered this present (CLOCK_MONOTONIC
	// ns; 0 = unknown). WakeScanoutNS is the hardware scanout timestamp of
	// the feedback (WakePresentID) that freed this present's slot; 0 when
	// that feedback was discarded or the slot was never used before.
	// WakeDispatchNS is when that feedback's event was dispatched, by the
	// render thread itself when WakeByRender. RenderBeginNS is the render
	// loop's tBegin, PresentReturnNS the return of vkQueuePresentKHR and
	// SwapReturnNS the return of the whole submit (incl. swap_buffers).
	// SnapshotPresentID is the input snapshot's newest feedback ID that the
	// refresh targeted from; below WakePresentID means it ran ahead of the
	// input thread (FrameTarget compensates while no refresh is missed).
	WakeScanoutNS, WakeDispatchNS, RenderBeginNS, PresentReturnNS, SwapReturnNS int64
	WakePresentID, SnapshotPresentID                                            uint64
	WakeByRender                                                                bool
}
type PresentClock interface {
	Observe(Feedback) error
	RefreshHz() (float64, bool)
	TargetMSC() uint64
}

// Clock uses centered differences to preserve precision at long uptimes.
// CPU timestamps can be logged but cannot set refresh or beam phase (§4.6).
type Clock struct {
	samples                     [4096]Feedback
	count, next                 int
	last                        Feedback
	haveLast                    bool
	missed                      uint64
	cachedHz                    float64
	cacheValid, cachedQualified bool
}

func (c *Clock) Observe(f Feedback) error {
	if f.Discarded {
		return nil
	}
	if !f.HardwareClock {
		return errors.New("presentation feedback lacks hardware clock")
	}
	if c.haveLast && (f.MSC <= c.last.MSC || f.TimestampNS <= c.last.TimestampNS) {
		return errors.New("non-monotonic presentation feedback")
	}
	if c.haveLast && f.MSC > c.last.MSC+1 {
		c.missed += f.MSC - c.last.MSC - 1
	}
	c.samples[c.next] = f
	c.next = (c.next + 1) % len(c.samples)
	if c.count < len(c.samples) {
		c.count++
	}
	c.last = f
	c.haveLast = true
	c.cacheValid = false
	return nil
}
func (c *Clock) TargetMSC() uint64 {
	if !c.haveLast {
		return 0
	}
	return c.last.MSC + 1
}
func (c *Clock) Missed() uint64 { return c.missed }
func (c *Clock) RefreshHz() (float64, bool) {
	// Hardware feedback changes far less often than the polling loop reads
	// timing. Reuse the centered regression until an accepted sample changes it.
	if !c.cacheValid {
		c.cachedHz, c.cachedQualified = c.regressionHz()
		c.cacheValid = true
	}
	return c.cachedHz, c.cachedQualified
}
func (c *Clock) regressionHz() (float64, bool) {
	if c.count < 32 {
		return 0, false
	}
	origin := c.samples[0]
	var sx, sy, sxx, sxy float64
	for i := 0; i < c.count; i++ {
		f := c.samples[i]
		// Signed differences avoid unsigned underflow when the ring wraps.
		var x float64
		if f.MSC >= origin.MSC {
			x = float64(f.MSC - origin.MSC)
		} else {
			x = -float64(origin.MSC - f.MSC)
		}
		y := float64(f.TimestampNS - origin.TimestampNS)
		sx += x
		sy += y
		sxx += x * x
		sxy += x * y
	}
	n := float64(c.count)
	d := n*sxx - sx*sx
	if d <= 0 {
		return 0, false
	}
	period := (n*sxy - sx*sy) / d
	if period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
		return 0, false
	}
	return 1e9 / period, true
}

// WaylandSequence reconstructs protocol high/low words without losing MSC bits.
func WaylandSequence(hi, lo uint32) uint64 { return uint64(hi)<<32 | uint64(lo) }
func WaylandTimestamp(secHi, secLo, nsec uint32) (int64, error) {
	s := WaylandSequence(secHi, secLo)
	if nsec >= 1e9 || s > uint64(math.MaxInt64)/1e9 {
		return 0, errors.New("invalid Wayland timestamp")
	}
	ns := s*1e9 + uint64(nsec)
	if ns > math.MaxInt64 {
		return 0, errors.New("Wayland timestamp overflow")
	}
	return int64(ns), nil
}
