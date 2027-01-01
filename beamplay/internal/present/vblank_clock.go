package present

import (
	"errors"
	"fmt"
	"math"
	"os"
)

var (
	errVblankPeriod = errors.New("invalid refresh period for the selected output")
	errVblankOutput = errors.New("WRONGOUTPUT: feedback refresh differs from the selected output by more than 0.1%")
)

// VblankClock derives an integer raster index exclusively from hardware
// timestamps, preferring exact DRM vblank-sequence matches (KWin reports
// MSC 0). Nominal timing only seeds rounding; the hardware regression (Clock)
// supplies the measured rate.
type VblankClock struct {
	regression                                         Clock
	expectedPeriod                                     float64
	lastTimestamp                                      int64
	index, missed, discontinuities                     uint64
	kernelRaw, kernelIndex                             uint64
	kernelMapped, haveLast, wrongOutput, discontinuity bool
	source, reason                                     string
}

func NewVblankClock(expectedPeriodNS float64) (*VblankClock, error) {
	if expectedPeriodNS <= 0 || math.IsNaN(expectedPeriodNS) || math.IsInf(expectedPeriodNS, 0) {
		return nil, errVblankPeriod
	}
	return &VblankClock{expectedPeriod: expectedPeriodNS, source: "unavailable", reason: "warming up hardware feedback"}, nil
}
func (c *VblankClock) period() float64 {
	if hz, ok := c.regression.RefreshHz(); ok {
		return 1e9 / hz
	}
	return c.expectedPeriod
}
func (c *VblankClock) reset(reason string) {
	c.regression = Clock{}
	c.haveLast = false
	c.kernelMapped = false
	c.source = "unavailable"
	c.reason = reason
	c.discontinuity = true
	c.discontinuities++
}
func (c *VblankClock) Observe(f Feedback) error {
	c.discontinuity = false
	if c.wrongOutput {
		return errVblankOutput
	}
	if f.Discarded {
		return nil
	}
	if !f.HardwareClock || !f.VSync || f.TimestampNS <= 0 {
		c.reset("hardware clock and VSYNC feedback required; requalifying")
		return nil
	}
	period := c.period()
	if f.RefreshNS == 0 || math.Abs(float64(f.RefreshNS)-c.expectedPeriod) > c.expectedPeriod*0.001 {
		c.wrongOutput = true
		reason := "WRONGOUTPUT: refresh differs from the selected output; restart player"
		if f.RefreshNS == 0 {
			reason = "WRONGOUTPUT: feedback refresh interval is zero; restart player"
		}
		c.reset(reason)
		fmt.Fprintf(os.Stderr, "event=timing_blocked reason=%q refresh_ns=%d expected_period_ns=%g\n", reason, f.RefreshNS, c.expectedPeriod)
		return errVblankOutput
	}
	if c.haveLast && f.TimestampNS <= c.lastTimestamp {
		c.reset("non-monotonic hardware timestamp; resync")
	}
	var next uint64
	source := "hardware-timestamp"
	if !c.haveLast {
		next = 1
		if c.index > 0 && c.index < math.MaxUint64 {
			next = c.index + 1
		}
		if f.RecoveredMSC > 0 {
			if c.index == 0 {
				next = f.RecoveredMSC
			}
			source = "kernel-drm"
			c.kernelRaw = f.RecoveredMSC
			c.kernelIndex = next
			c.kernelMapped = true
		}
	} else {
		delta := float64(f.TimestampNS-c.lastTimestamp) / period
		steps := math.Round(delta)
		if steps < 1 || steps >= float64(math.MaxUint64) || uint64(steps) > math.MaxUint64-c.index {
			c.reset("vblank counter overflow or invalid interval; resync")
			return c.start(f)
		}
		next = c.index + uint64(steps)
		if f.RecoveredMSC > 0 {
			source = "kernel-drm"
			if c.kernelMapped {
				if f.RecoveredMSC <= c.kernelRaw || f.RecoveredMSC-c.kernelRaw > math.MaxUint64-c.kernelIndex {
					c.reset("non-monotonic or overflowing DRM sequence; resync")
					return c.start(f)
				}
				next = c.kernelIndex + (f.RecoveredMSC - c.kernelRaw)
				if next <= c.index {
					c.reset("DRM sequence regressed; resync")
					return c.start(f)
				}
			}
			// Anchor promotion to the existing segment: raw DRM identity and
			// normalized phase index are distinct, so promotion cannot jump phase.
			c.kernelRaw = f.RecoveredMSC
			c.kernelIndex = next
			c.kernelMapped = true
		} else {
			c.kernelMapped = false
			if math.Abs(delta-steps) > 0.25 {
				c.reset("hardware timestamp residual exceeds 0.25 refresh; resync")
				return c.start(f)
			}
		}
		gap := next - c.index - 1
		if gap > math.MaxUint64-c.missed {
			c.missed = math.MaxUint64
		} else {
			c.missed += gap
		}
	}
	c.index = next
	c.lastTimestamp = f.TimestampNS
	c.haveLast = true
	c.source = source
	sample := f
	sample.MSC = next
	if err := c.regression.Observe(sample); err != nil {
		c.reset("hardware regression rejected sample; resync")
		return c.start(f)
	}
	if _, ok := c.regression.RefreshHz(); ok {
		c.reason = ""
	} else {
		c.reason = "warming up hardware feedback"
	}
	return nil
}
func (c *VblankClock) start(f Feedback) error {
	// A fresh segment intentionally changes phase, and must qualify again.
	discontinuity := c.discontinuity
	reason := c.reason
	err := c.Observe(f)
	c.discontinuity = discontinuity
	c.reason = reason
	return err
}
func (c *VblankClock) RefreshHz() (float64, bool) {
	if c.wrongOutput || !c.haveLast {
		return 0, false
	}
	return c.regression.RefreshHz()
}
func (c *VblankClock) TargetMSC() uint64 {
	if _, ok := c.RefreshHz(); !ok || c.index == math.MaxUint64 {
		return 0
	}
	return c.index + 1
}
func (c *VblankClock) Missed() uint64          { return c.missed }
func (c *VblankClock) TimingReason() string    { return c.reason }
func (c *VblankClock) PhaseSource() string     { return c.source }
func (c *VblankClock) LastIndex() uint64       { return c.index }
func (c *VblankClock) Discontinuities() uint64 { return c.discontinuities }
func (c *VblankClock) Annotate(f Feedback) Feedback {
	f.VblankIndex = c.index
	f.PhaseSource = c.source
	f.Discontinuity = c.discontinuity
	return f
}

// Requalify starts a fresh segment (the window was away from the beam
// output, its feedback never observed): timing must qualify again before
// the beam may return. The index and miss count carry on; a latched
// WRONGOUTPUT stays.
func (c *VblankClock) Requalify(reason string) {
	if !c.wrongOutput {
		c.reset(reason)
	}
}

// WrongOutput is a restart-only refusal; new samples cannot clear it.
func (c *VblankClock) WrongOutput() bool { return c.wrongOutput }

// SetExpectedPeriodNS installs the selected output's independently measured hardware period.
// It does not manufacture samples or qualify the presentation clock.
func (c *VblankClock) SetExpectedPeriodNS(period float64) error {
	if period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
		return errVblankPeriod
	}
	c.expectedPeriod = period
	return nil
}
