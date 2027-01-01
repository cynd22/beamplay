package player

import (
	"beamplay/internal/present"
	"time"
)

// Hardware rate qualification can finish over the initial black frames.
// Native playback additionally waits for one uninterrupted second of actual
// presents after its first decoded picture. This is a startup gate only:
// once qualified, ordinary miss-burst withdrawal still requires manual re-arm.
const startupBeamSteady = time.Second

type startupBeam struct {
	first             uint64
	since, lastNS     int64
	lastID, lastIndex uint64
	ready             bool
	required          bool
}

func (g *startupBeam) begin(first uint64) {
	if g.first == 0 && first != 0 {
		g.first = first
		g.required = true
	}
}

func (g *startupBeam) observe(e *present.Events) bool {
	if !g.required || g.ready {
		return true
	}
	if g.first == 0 {
		return false
	}
	if !e.TimingReady {
		g.since = 0
	}
	count := e.FeedbackCount
	if count == 0 && e.Presented {
		e.Feedbacks[0], count = e.Feedback, 1
	}
	for _, f := range e.Feedbacks[:count] {
		if f.PresentID < g.first || f.PresentID <= g.lastID {
			continue
		}
		index := f.VblankIndex
		if index == 0 {
			index = f.MSC
		}
		steady := e.TimingReady && !f.Discarded && !f.Discontinuity && f.HardwareClock && f.VSync && f.TimestampNS > 0
		if !steady {
			g.since = 0
		} else {
			if g.since == 0 || f.PresentID != g.lastID+1 || index != g.lastIndex+1 || f.TimestampNS <= g.lastNS {
				g.since = f.TimestampNS
			}
		}
		g.lastID, g.lastIndex, g.lastNS = f.PresentID, index, f.TimestampNS
	}
	// A later gap in the same drained batch cancels an earlier threshold
	// crossing. Report readiness only after considering its newest feedback.
	g.ready = g.since > 0 && g.lastNS-g.since >= int64(startupBeamSteady)
	return g.ready
}
