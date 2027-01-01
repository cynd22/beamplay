package player

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"beamplay/internal/player/control"
	"beamplay/internal/present"
)

// The details page (/ in the player's own controls, and in the library's
// overlay through the details command). The timing rows answer "is the beam
// being fed on time, and does the picture move evenly?".

// missHistory remembers when refreshes were missed, for the details page. It
// counts by second in a fixed ring, so a bad minute cannot grow it.
type missHistory struct {
	seconds  [60]struct{ at, n int64 }
	last     time.Time
	longest  uint64 // most in one batch of display feedback
	withBeam uint64
}

func (h *missHistory) add(now time.Time, n uint64, beam bool) {
	s := now.Unix()
	b := &h.seconds[s%int64(len(h.seconds))]
	if b.at != s {
		b.at, b.n = s, 0
	}
	b.n += int64(n)
	h.last, h.longest = now, max(h.longest, n)
	if beam {
		h.withBeam += n
	}
}

func (h *missHistory) lastMinute(now time.Time) int64 {
	var n int64
	for _, b := range h.seconds {
		if age := now.Unix() - b.at; age >= 0 && age < int64(len(h.seconds)) {
			n += b.n
		}
	}
	return n
}

// TimingFacts is what only the renderer knows about timing.
type TimingFacts struct {
	Direct             bool // direct display, not a window
	PriorityGiven      bool // present.PriorityResult
	PriorityRefused    bool
	Even, Uneven       uint64
	Interrupted        uint64
	PlannedSweeps      int64
	MixedPlannedSweeps bool
}

// TimingFacts may be called from any thread.
func (r *NativeRenderer) TimingFacts() TimingFacts {
	c := &r.cadence
	given, refused := present.PriorityResult()
	f := TimingFacts{PriorityGiven: given, PriorityRefused: refused, Direct: r.Display != nil && r.Display.KMS(), Uneven: c.uneven.Load(), Interrupted: c.interrupted.Load(), PlannedSweeps: c.totalPlan.Load(), MixedPlannedSweeps: c.mixed.Load()}
	var total uint64
	for i := range c.held {
		total += c.held[i].Load()
	}
	f.Even = total - min(total, f.Uneven)
	return f
}

func thousands(n uint64) string {
	s := strconv.FormatUint(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func ago(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%d s ago", max(0, s))
	}
	return fmt.Sprintf("%d min %d s ago", s/60, s%60)
}

// timingDetails lists the timing rows.
func (m *Model) timingDetails(st *control.Status, plan *PlanInfo, facts TimingFacts, now time.Time) []control.Detail {
	shown := "Window, through the desktop"
	if facts.Direct {
		shown = "Direct display, no desktop"
	}
	if m.Config.Output != "" {
		shown += " · " + m.Config.Output
	}
	beam := "On"
	if !st.Beam {
		beam = "Off"
		if st.BeamReason != "" {
			beam += " · " + st.BeamReason
		}
	}
	panel := "Not measured yet"
	if st.PanelHz > 0 {
		panel = fmt.Sprintf("%.3f Hz expected · not measured yet", st.PanelHz)
	}
	if m.MeasuredHz > 0 {
		panel = fmt.Sprintf("%.3f Hz measured · one every %.2f ms", m.MeasuredHz, 1000/m.MeasuredHz)
	}
	sweeps := "Unknown"
	if plan != nil && plan.CRTHz > 0 {
		each := fmt.Sprintf("%d for each picture", plan.Flashes)
		if plan.Flashes == 0 { // pulldown and variable rates follow the timestamps
			each = "the number for each picture varies"
		}
		sweeps = fmt.Sprintf("%s per second · %s · %s refreshes each", decimals(plan.CRTHz, 2), each, plan.FPH)
	}
	missed, minute := "None", "None"
	if m.missed > 0 {
		missed = thousands(m.missed)
		if h := &m.misses; !h.last.IsZero() {
			missed = fmt.Sprintf("%s · %s with the beam on · last %s · most at once %d", thousands(m.missed), thousands(h.withBeam), ago(now.Sub(h.last)), h.longest)
			if n := h.lastMinute(now); n > 0 {
				minute = thousands(uint64(n))
			}
		}
	}
	even := "Nothing counted yet"
	if plan != nil && plan.Flashes == 0 {
		even = "Not counted: this film has no fixed number of sweeps for each picture"
	}
	if total := facts.Even + facts.Uneven; total > 0 {
		even = fmt.Sprintf("%s of %s pictures got their planned sweeps", thousands(facts.Even), thousands(total))
		if facts.Interrupted > 0 {
			even += fmt.Sprintf(" · %s cut by a miss or pause", thousands(facts.Interrupted))
		}
	}
	source := m.PhaseSource
	if !m.TimingReady {
		source = strings.TrimSpace("Not ready · " + m.TimingReason)
	}
	rows := [][2]string{
		{"Shown through", shown}, {"Beam", beam}, {"Beam sweeps", sweeps}, {"Panel refresh", panel},
		{"Missed refreshes", missed}, {"Missed, last minute", minute}, {"Even motion", even},
		{"System priority", priorityText(facts)},
		{"Pictures queued ahead", fmt.Sprint(m.Config.PresentQueue)}, {"Refresh times from", source},
	}
	return detailSection("Timing", rows)
}

// priorityText says whether the timing threads run ahead of other programs.
func priorityText(f TimingFacts) string {
	switch {
	case f.PriorityRefused:
		return "Refused, so other programs can hold the beam up. Close browser tabs with sound and restart the film"
	case f.PriorityGiven:
		return "Given"
	}
	return "Not asked for yet"
}

func detailSection(section string, rows [][2]string) []control.Detail {
	out := make([]control.Detail, 0, len(rows))
	for _, r := range rows {
		v := r[1]
		if strings.TrimSpace(v) == "" {
			v = "Unknown"
		}
		out = append(out, control.Detail{Section: section, Name: r[0], Value: v})
	}
	return out
}
