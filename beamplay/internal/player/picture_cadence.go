package player

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// pictureCadence counts how many beam sweeps each source picture stayed on
// screen. A steady refresh clock can hide uneven motion: with four sweeps
// planned per film picture, one that lasts three or five moves unevenly
// though no refresh was missed. The render thread writes it without
// allocating; anyone may read the totals.
type pictureCadence struct {
	planned   int
	lastPTS   int64
	sweeps    int // cycles rotated since the picture arrived
	valid     bool
	interrupt bool // a missed cycle or pause fell inside this picture

	held        [16]atomic.Uint64 // held[n]: pictures shown for n sweeps (15: or more)
	uneven      atomic.Uint64     // of those, not the number planned at the time
	mixed       atomic.Bool       // more than one planned number was used
	interrupted atomic.Uint64
	skipped     atomic.Uint64 // source pictures never shown
	totalPlan   atomic.Int64
	lateNS      atomic.Int64 // summed media time from due to shown
	late        atomic.Int64
}

// restart forgets the picture on screen (seek, new file, new plan).
func (c *pictureCadence) restart() { c.valid = false }

// cycle notes one new beam sweep; jumped says cycles were missed before it.
func (c *pictureCadence) cycle(jumped, paused bool) {
	c.sweeps++
	c.interrupt = c.interrupt || jumped || paused
}

// picture notes that a new source picture starts with this sweep.
// frameNS is the nominal picture duration.
func (c *pictureCadence) picture(pts, mediaNS int64, planned int, frameNS float64) {
	c.lateNS.Add(mediaNS - pts)
	c.late.Add(1)
	if c.valid && planned == c.planned {
		if c.interrupt {
			c.interrupted.Add(1)
		} else {
			c.held[min(c.sweeps, len(c.held)-1)].Add(1)
			if c.sweeps != planned {
				c.uneven.Add(1)
			}
		}
		if gap := float64(pts-c.lastPTS) / frameNS; frameNS > 0 && gap > 1.5 {
			c.skipped.Add(uint64(gap - .5))
		}
	}
	if c.planned != 0 && c.planned != planned {
		c.mixed.Store(true)
	}
	c.valid, c.planned, c.lastPTS, c.sweeps, c.interrupt = true, planned, pts, 0, false
	c.totalPlan.Store(int64(planned))
}

// String is the log line's fields: planned sweeps, pictures by sweeps held.
func (c *pictureCadence) String() string {
	var b strings.Builder
	total := uint64(0)
	for n := range c.held {
		if v := c.held[n].Load(); v > 0 {
			total += v
			fmt.Fprintf(&b, " sweeps_%d=%d", n, v)
		}
	}
	late := float64(c.lateNS.Load()) / 1e6 / float64(max(1, c.late.Load()))
	planned := fmt.Sprint(c.totalPlan.Load())
	if c.mixed.Load() {
		planned = "mixed"
	}
	return fmt.Sprintf("planned=%s pictures=%d uneven=%d%s interrupted=%d skipped=%d mean_late_ms=%.2f", planned, total, c.uneven.Load(), b.String(), c.interrupted.Load(), c.skipped.Load(), late)
}
