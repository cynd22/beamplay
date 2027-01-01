package present

import "errors"

// WaylandClock is a test fixture that replays raw wp_presentation words;
// production timing uses VblankClock.
type WaylandClock struct {
	Clock
	clockID      uint32
	timingReason string
}

const TimingNoMSC = "HARDWARE REFRESH COUNTER UNAVAILABLE - BEAM OFF"
const TimingWarmingUp = "HARDWARE PRESENT TIMING WARMING UP - BEAM OFF"

func NewWaylandClock(clockID uint32) (*WaylandClock, error) {
	if clockID != 1 {
		return nil, errors.New("present: wp_presentation clock must be CLOCK_MONOTONIC")
	}
	return &WaylandClock{clockID: clockID}, nil
}

// This literal protocol-counter adapter is retained for trace fixtures. Native
// playback uses VblankClock, which qualifies matched/derived HW_CLOCK+VSYNC
// timestamps under the revised §4.6 even when protocol MSC is unavailable.
func (c *WaylandClock) Observe(f Feedback) error {
	if f.Discarded {
		return nil
	}
	if f.MSC == 0 {
		c.invalidate(TimingNoMSC)
		return nil
	}
	if err := c.Clock.Observe(f); err != nil {
		c.invalidate(err.Error())
		return err
	}
	c.timingReason = ""
	return nil
}

func (c *WaylandClock) invalidate(reason string) {
	// Reset eligibility without clearing the large sample ring every refresh.
	// New samples overwrite its prefix before regression can use it again.
	c.count, c.next = 0, 0
	c.cacheValid = false
	c.last = Feedback{}
	c.haveLast = false
	// Missed is a lifetime cumulative diagnostic consumed by Model.missed;
	// resetting it would hide later bursts after timing requalification.
	c.timingReason = reason
}

func (c *WaylandClock) TimingReason() string {
	if c.timingReason != "" {
		return c.timingReason
	}
	return TimingWarmingUp
}
func (c *WaylandClock) ObserveWords(secHi, secLo, nsec, refresh, mscHi, mscLo, flags uint32) error {
	ns, err := WaylandTimestamp(secHi, secLo, nsec)
	if err != nil {
		return err
	}
	return c.Observe(Feedback{MSC: WaylandSequence(mscHi, mscLo), TimestampNS: ns, RefreshNS: refresh, HardwareClock: flags&2 != 0})
}
