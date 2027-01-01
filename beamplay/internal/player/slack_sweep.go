package player

import (
	"beamplay/internal/pipeline"
	"beamplay/internal/present"
	"cmp"
	"fmt"
	"math"
	"os"
	"slices"
	"sync/atomic"
	"time"
)

const (
	slackNotice   = "SLACK SWEEP - FLASHES ON PURPOSE NEAR THE LIMIT\nB BEAM  ESC QUITS"
	slackFineStep = 250 * time.Microsecond
	slackRepeats  = 3
	// SlackSweepDefault is the run length without --slack-sweep-for; one
	// search cycle takes about slackCycle of it.
	SlackSweepDefault = 30 * time.Second
	slackCycle        = 27 * time.Second
	slackNoticeTime   = 2 * time.Second
)

type slackSweepTiming struct {
	notice, baseline, block, recovery time.Duration
	// duration is the measuring time after the notice, split into cycles
	// equal search cycles of duration/cycles each.
	duration time.Duration
	cycles   int
	// beamWait is how long the notice stays up past its usual time while the
	// beam is still off, before the sweep measures with the beam off.
	beamWait time.Duration
}

// SlackSweep is shared by the input owner and the native renderer. Only the
// immutable schedule crosses to the render thread. Feedback and results stay
// on the input thread, including when it exits and the CLI writes the result.
type SlackSweep struct {
	schedule                            atomic.Pointer[slackSchedule]
	waitUntil                           func(int64) int64
	timing                              slackSweepTiming
	mode                                string
	queue                               uint64
	started, noticeUntil                time.Time
	period, originNS                    int64
	blockFrames, recoveryFrames, steady int
	lastNormal                          present.Feedback
	active                              *slackBlock
	c                                   slackCycleState
	cycles                              []SlackSweepCycle
	result                              *SlackSweepResult
	// The beam behaves as in normal playback. measuring latches once the
	// notice is down.
	measuring        bool
	beam, beamSeen   bool
	ownFirst, ownEnd uint64 // present IDs whose misses the sweep caused
	missIndex        uint64 // last hardware refresh index seen by the miss counter
	shadow           pipeline.Safety
	burstsSuspended  int
	// Refreshes and misses outside the delayed spans: the test did not
	// provoke these. normalBursts counts real beam cut-offs among them;
	// rearmed is how many of those a later cycle has re-armed after.
	normalRefreshes, normalMisses uint64
	normalBursts, rearmed         int
	baselines                     int
}

// slackCycleState is one complete coarse-then-fine search. Each cycle
// measures its own normal lead after a stretch at normal timing.
type slackCycleState struct {
	originNS, baselineSum, normalLead, fineStep int64
	baselineFrames, beamOn, beamOff             int
	delays                                      []int64
	results                                     map[int64]slackBlocks
	fineStarted, confirmUpper                   bool
}

type slackSchedule struct {
	first, end          uint64 // end is exclusive
	anchor              present.Feedback
	period, lead, delay int64
}

func (b *slackSchedule) flip(id uint64) int64 {
	return b.anchor.TimestampNS + int64(id-b.anchor.PresentID)*b.period
}

func (s *SlackSweep) releaseNS(id uint64) int64 {
	b := s.schedule.Load()
	if b == nil || id < b.first || id >= b.end || b.delay == 0 {
		return 0
	}
	return b.flip(id) - b.lead + b.delay
}

func (s *SlackSweep) waitBeforeSubmit(id uint64) int64 {
	release := s.releaseNS(id)
	if release == 0 {
		return 0
	}
	return s.waitUntil(release)
}

func slackWait(release int64) int64 {
	now := present.MonotonicNS()
	// A schedule is at most six queued refreshes ahead. Guard against
	// waiting on an invalid clock anchor, including while Esc retires us.
	if release <= now || release > now+int64(100*time.Millisecond) {
		return 0
	}
	present.WaitUntilMonotonic(release)
	return present.MonotonicNS() - now
}

// A block is indexed by present ID so a discard or batched, out-of-order
// feedback cannot be credited to a different delay.
type slackBlock struct {
	*slackSchedule
	rows     []present.Feedback
	received int
	beamOff  bool
}

type slackBlocks struct {
	blocks, frames, misses, unverified int
	leadSum                            int64
}

type SlackSweepResult struct {
	Event           string  `json:"event"`
	Mode            string  `json:"mode"`
	Beam            bool    `json:"beam"`
	QueueDepth      uint64  `json:"present_queue"`
	RefreshPeriodMS float64 `json:"refresh_period_ms"`
	// With several cycles, the lead and spare figures are medians over the
	// clean cycles; the stats give their minimum, median and maximum.
	NormalLeadMS      float64           `json:"normal_lead_ms"`
	MinimumLeadMS     *float64          `json:"minimum_lead_ms"`
	SlackMS           *float64          `json:"slack_ms"`
	SlackRefreshes    *float64          `json:"slack_refreshes"`
	MinimumLeadStats  *SlackSweepStats  `json:"minimum_lead_stats_ms"`
	SlackStats        *SlackSweepStats  `json:"slack_stats_ms"`
	FineStepMS        float64           `json:"fine_step_ms"`
	Cycles            int               `json:"cycles"`
	CleanCycles       int               `json:"clean_cycles"`
	Blocks            int               `json:"blocks"`
	Refreshes         int               `json:"refreshes"`
	BaselineRefreshes int               `json:"baseline_refreshes"`
	TotalBlocks       int               `json:"total_blocks"`
	TotalRefreshes    int               `json:"total_refreshes"`
	BeamOnBlocks      int               `json:"beam_on_blocks"`
	BeamOffBlocks     int               `json:"beam_off_blocks"`
	BurstsSuspended   int               `json:"burst_cutoffs_suspended"`
	NormalRefreshes   uint64            `json:"normal_timing_refreshes"`
	NormalMisses      uint64            `json:"normal_timing_missed_refreshes"`
	NormalBursts      int               `json:"normal_timing_beam_cutoffs"`
	BeamRearms        int               `json:"beam_rearms"`
	LargestCleanMS    *float64          `json:"largest_clean_delay_ms"` // smallest over clean cycles
	FirstMissMS       *float64          `json:"first_missed_delay_ms"`  // smallest over all cycles
	Delays            []SlackSweepDelay `json:"delays"`                 // all cycles together
	PerCycle          []SlackSweepCycle `json:"per_cycle"`
	Stopped           string            `json:"stopped_early,omitempty"`
	Reason            string            `json:"reason,omitempty"`
	Message           string            `json:"message"`
}

type SlackSweepStats struct {
	Min    float64 `json:"min"`
	Median float64 `json:"median"`
	Max    float64 `json:"max"`
}

// SlackSweepCycle is one search. Clean means a delay passed every refresh
// in at least three blocks; the lead and delay figures are then set.
type SlackSweepCycle struct {
	Cycle          int               `json:"cycle"`
	Clean          bool              `json:"clean"`
	NormalLeadMS   float64           `json:"normal_lead_ms"`
	MinimumLeadMS  *float64          `json:"minimum_lead_ms"`
	SlackMS        *float64          `json:"slack_ms"`
	LargestCleanMS *float64          `json:"largest_clean_delay_ms"`
	FirstMissMS    *float64          `json:"first_missed_delay_ms"`
	FineStepMS     float64           `json:"fine_step_ms"`
	Blocks         int               `json:"blocks"`
	Refreshes      int               `json:"refreshes"`
	TotalBlocks    int               `json:"total_blocks"`
	TotalRefreshes int               `json:"total_refreshes"`
	BeamOnBlocks   int               `json:"beam_on_blocks"`
	BeamOffBlocks  int               `json:"beam_off_blocks"`
	Delays         []SlackSweepDelay `json:"delays"`
	Reason         string            `json:"reason,omitempty"`
}

type SlackSweepDelay struct {
	DelayMS             float64 `json:"delay_ms"`
	Blocks              int     `json:"blocks"`
	Refreshes           int     `json:"refreshes"`
	MissedRefreshes     int     `json:"missed_refreshes"`
	UnverifiedRefreshes int     `json:"unverified_refreshes"`
}

// NewSlackSweep measures for about total (SlackSweepDefault when zero),
// including the start-up notice, in search cycles of about 27 s.
func NewSlackSweep(kms bool, queue int, total time.Duration) *SlackSweep {
	if queue == 0 {
		queue = 3
	}
	mode := "window"
	if kms {
		mode = "direct"
	}
	if total <= 0 {
		total = SlackSweepDefault
	}
	measure := max(slackCycle, total-slackNoticeTime-time.Second)
	cycles := max(1, int(math.Round(float64(measure)/float64(slackCycle))))
	s := &SlackSweep{
		mode: mode, queue: uint64(min(6, max(1, queue))), waitUntil: slackWait,
		timing: slackSweepTiming{
			notice: slackNoticeTime, duration: measure, cycles: cycles,
			baseline: 1500 * time.Millisecond, block: 450 * time.Millisecond, recovery: 150 * time.Millisecond,
			beamWait: 3 * time.Second,
		},
	}
	s.c.results = make(map[int64]slackBlocks)
	return s
}

func (s *SlackSweep) timeout() time.Duration {
	return s.timing.notice + s.timing.beamWait + s.timing.duration*11/10 + 10*time.Second
}

func (s *SlackSweep) cycleLength() int64 {
	return int64(s.timing.duration) / int64(max(1, s.timing.cycles))
}

func (s *SlackSweep) visible(now time.Time) bool {
	if s.measuring {
		return false
	}
	return s.noticeUntil.IsZero() || now.Before(s.noticeUntil) ||
		!s.beam && now.Before(s.noticeUntil.Add(s.timing.beamWait))
}

func (s *SlackSweep) owned(f present.Feedback) bool {
	return s.ownEnd != 0 && f.PresentID >= s.ownFirst && f.PresentID < s.ownEnd
}

// delayedMisses assigns each gap to the feedback that advanced the hardware
// refresh index. Use the display's miss delta as the total and leave any
// misses without evidence of a delayed present for the normal cut-off.
func (s *SlackSweep) delayedMisses(e *present.Events, misses uint64) uint64 {
	rows := e.Feedbacks[:min(e.FeedbackCount, len(e.Feedbacks))]
	if len(rows) == 0 && e.Presented {
		rows = []present.Feedback{e.Feedback}
	}
	var delayed uint64
	for _, f := range rows {
		// A discard does not advance the clock. A discontinuity, including
		// overflow of the retained rows, starts a new anchor without a gap.
		if f.Discarded && !f.Discontinuity {
			continue
		}
		if !f.Discontinuity && s.missIndex != 0 && f.VblankIndex > s.missIndex && s.owned(f) {
			delayed += min(f.VblankIndex-s.missIndex-1, misses-delayed)
		}
		s.missIndex = f.VblankIndex
	}
	return delayed
}

// missed takes the place of the burst cut-off for misses the sweep caused,
// so the beam stays on for the rest of the measurement. A shadow of the
// cut-off sees the same misses; each time it would have turned the beam
// off, that is logged and counted in the result.
func (s *SlackSweep) missed(safety *pipeline.Safety, nowNS int64, n uint64) {
	bursts := s.shadow.Bursts
	s.shadow.Missed(nowNS, n)
	if s.shadow.Bursts != bursts && safety.Beam {
		s.burstsSuspended++
		delay := int64(0)
		if b := s.active; b != nil {
			delay = b.delay
		}
		fmt.Fprintf(os.Stderr, "event=slack_sweep_burst_suspended delay_ms=%.3f missed=%d suspended=%d reason=%q\n",
			float64(delay)/1e6, n, s.burstsSuspended, "missed present burst caused by a delayed sweep block; beam left on")
	}
}

// normalMissed records misses at normal timing, after the ordinary burst
// cut-off has seen them. cut is whether that cut-off turned the beam off.
func (s *SlackSweep) normalMissed(n uint64, cut bool) {
	if !s.measuring || s.result != nil {
		return
	}
	s.normalMisses += n
	if cut {
		s.normalBursts++
		fmt.Fprintf(os.Stderr, "event=slack_sweep_normal_burst cycle=%d missed=%d normal_missed=%d reason=%q\n",
			len(s.cycles)+1, n, s.normalMisses, "missed present burst at normal timing; beam cut as in normal playback")
	}
}

// rearm reports whether the input owner should turn the beam back on: a
// new cycle started after a burst at normal timing cut a beam that the
// viewer had on. The caller turns it on only through the usual B gate.
func (s *SlackSweep) rearm() bool {
	// Leave a normal-timing cutoff in force until a fresh cycle starts.
	if len(s.cycles) == 0 || s.c.originNS != 0 {
		return false
	}
	return s.result == nil && s.beamSeen && s.rearmed < s.normalBursts && s.active == nil && s.c.normalLead == 0
}

func (s *SlackSweep) rearmedBeam() {
	s.rearmed = s.normalBursts
	fmt.Fprintf(os.Stderr, "event=slack_sweep_beam_rearmed cycle=%d reason=%q\n",
		len(s.cycles)+1, "new measuring cycle after a burst at normal timing")
}

// update consumes the same hardware samples as the normal miss counter.
// Keep a wall-time bound even when feedback stops or fails to qualify.
// beam is whether the beam is actually shown in this step.
func (s *SlackSweep) update(e *present.Events, mediaReady, beam bool, now time.Time) {
	if s.started.IsZero() {
		s.started = now
	}
	s.beam = beam
	if b := s.active; b != nil && !beam {
		b.beamOff = true
	}
	if e.FeedbackFailed {
		s.finish("hardware presentation feedback failed")
		return
	}
	if now.Sub(s.started) >= s.timeout() {
		s.finish("timed out waiting for usable refresh feedback")
		return
	}
	if mediaReady && s.noticeUntil.IsZero() {
		s.noticeUntil = now.Add(s.timing.notice)
	}
	if s.visible(now) {
		return
	}
	if !s.measuring {
		s.measuring = true
		fmt.Fprintf(os.Stderr, "event=slack_sweep_start beam=%t cycles=%d measure_s=%.0f\n", beam, s.timing.cycles, s.timing.duration.Seconds())
	}
	if s.period == 0 {
		if !e.TimingReady || e.MeasuredHz <= 0 {
			return
		}
		period := math.Round(1e9 / e.MeasuredHz)
		if !(period >= 1e6 && period <= 100e6) {
			s.finish("hardware refresh period outside the sweep's range of 1 to 100 ms")
			return
		}
		s.period = int64(period)
		s.blockFrames = max(8, int(s.timing.block/time.Duration(s.period)))
		s.recoveryFrames = max(12, int(s.timing.recovery/time.Duration(s.period)))
	}
	for i := 0; i < e.FeedbackCount; i++ {
		s.observe(e.Feedbacks[i])
	}
	if e.FeedbackCount == 0 && e.Presented {
		s.observe(e.Feedback)
	}
	// A short queue may miss at normal timing for an entire cycle. Count
	// those misses and try the next baseline on time, without injecting delays.
	if s.queue < 3 && s.c.normalLead == 0 && s.c.originNS > 0 && s.lastNormal.TimestampNS-s.c.originNS >= s.cycleLength() {
		s.endCycle("short queue could not establish steady presentation at normal timing")
		return
	}
	if s.active != nil || s.steady < s.recoveryFrames || !e.TimingReady {
		return
	}
	c := &s.c
	if c.normalLead == 0 {
		if c.baselineFrames < max(1, int(s.timing.baseline/time.Duration(s.period))) {
			return
		}
		c.normalLead = c.baselineSum / int64(c.baselineFrames)
		// Up to 16 coarse steps, with four fine steps per coarse step.
		unit := int64(slackFineStep)
		c.fineStep = max(unit, (c.normalLead+64*unit-1)/(64*unit)*unit)
		for d := 4 * c.fineStep; d < s.limit(); d += 4 * c.fineStep {
			c.delays = append(c.delays, d)
		}
		c.delays = append(c.delays, s.limit())
	}
	if len(c.delays) == 0 && !c.fineStarted {
		c.fineStarted = true
		best := max(0, s.best(1))
		for range slackRepeats {
			for d := max(0, best-3*c.fineStep); d <= min(s.limit(), best+4*c.fineStep); d += c.fineStep {
				c.delays = append(c.delays, d)
			}
		}
	}
	if len(c.delays) > 0 {
		delay := c.delays[0]
		c.delays = c.delays[1:]
		s.startBlock(delay)
		return
	}
	best := s.best(1)
	if s.lastNormal.TimestampNS-c.originNS >= s.cycleLength() && c.results[best].blocks >= slackRepeats {
		s.endCycle("")
		return
	}
	// Keep testing each side of the boundary. Verify any replacement
	// passing delay three times before it can be reported.
	if best < 0 {
		s.endCycle("no tested delay made every intended refresh with usable feedback")
		return
	}
	delay := best
	if c.confirmUpper && c.results[best].blocks >= slackRepeats {
		delay = min(s.limit(), best+c.fineStep)
	}
	c.confirmUpper = !c.confirmUpper
	s.startBlock(delay)
}

func (s *SlackSweep) limit() int64 {
	return (s.c.normalLead + s.c.fineStep - 1) / s.c.fineStep * s.c.fineStep
}

func (s *SlackSweep) best(minBlocks int) int64 {
	best := int64(-1)
	for delay, data := range s.c.results {
		if data.blocks >= minBlocks && data.misses == 0 && data.unverified == 0 {
			best = max(best, delay)
		}
	}
	return best
}

func (s *SlackSweep) startBlock(delay int64) {
	// Leave space for the full feedback queue, the currently acquired
	// image, and input polling lag before the first scheduled hand-over.
	first := s.lastNormal.PresentID + 2*s.queue + 2
	b := &slackSchedule{first: first, end: first + uint64(s.blockFrames),
		anchor: s.lastNormal, period: s.period, lead: s.c.normalLead, delay: delay}
	s.active = &slackBlock{slackSchedule: b, rows: make([]present.Feedback, s.blockFrames), beamOff: !s.beam}
	if delay > 0 {
		// The presents queued behind a late one can land late too.
		s.ownFirst, s.ownEnd = first, b.end+2*s.queue
		s.shadow = pipeline.Safety{Beam: true}
	}
	s.schedule.Store(b)
}

// slackLead accepts the same evidence as the miss counter: a hardware
// presentation timestamp and the refresh index the clock derives from it.
// It does not ask for a verified output or a refresh sequence number: a
// compositor window reports neither (MSC 0), only direct display does.
func slackLead(f present.Feedback) int64 {
	if f.Discarded || f.Discontinuity || !f.HardwareClock || !f.VSync ||
		f.PresentID == 0 || f.VblankIndex == 0 || f.PresentCallNS <= 0 || f.TimestampNS <= f.PresentCallNS {
		return 0
	}
	return f.TimestampNS - f.PresentCallNS
}

func (s *SlackSweep) observe(f present.Feedback) {
	if f.PresentID != 0 && !s.owned(f) {
		s.normalRefreshes++
	}
	if b := s.active; b != nil {
		if f.PresentID < b.first {
			return
		}
		if f.PresentID < b.end {
			row := &b.rows[f.PresentID-b.first]
			if row.PresentID == 0 {
				*row = f
				b.received++
			}
		}
		if b.received == len(b.rows) || f.PresentID >= b.end+2*s.queue {
			s.endBlock()
		}
		if f.PresentID < b.end {
			return
		}
	}
	lead := slackLead(f)
	if lead <= 0 {
		s.steady = 0
		s.lastNormal = present.Feedback{}
		return
	}
	last := s.lastNormal
	if f.PresentID == last.PresentID+1 && f.VblankIndex == last.VblankIndex+1 &&
		absNS(f.TimestampNS-last.TimestampNS-s.period) < s.period/4 {
		s.steady++
	} else {
		s.steady = 1
	}
	s.lastNormal = f
	if s.originNS == 0 {
		s.originNS = f.TimestampNS
	}
	if s.c.originNS == 0 {
		s.c.originNS = f.TimestampNS
	}
	if s.c.normalLead == 0 && s.steady > 1 {
		s.c.baselineSum += lead
		s.c.baselineFrames++
	}
}

func absNS(ns int64) int64 { return max(ns, -ns) }

func (s *SlackSweep) endBlock() {
	b := s.active
	x := s.c.results[b.delay]
	x.blocks++
	if b.beamOff {
		s.c.beamOff++
	} else {
		s.c.beamOn++
		s.beamSeen = true
	}
	x.frames += len(b.rows)
	for _, f := range b.rows {
		lead := slackLead(f)
		switch {
		case f.Discarded:
			x.misses++
		case lead == 0:
			x.unverified++
		case f.VblankIndex != b.anchor.VblankIndex+f.PresentID-b.anchor.PresentID ||
			absNS(f.TimestampNS-b.flip(f.PresentID)) >= b.period/2:
			x.misses++
		case b.delay > 0 && f.PresentCallNS < b.flip(f.PresentID)-b.lead+b.delay:
			x.unverified++
		default:
			x.leadSum += lead
		}
	}
	s.c.results[b.delay] = x
	// The renderer is already releasing normally again after b.end. Refill
	// the queue and require a new steady hardware anchor before perturbing it.
	s.active = nil
	s.schedule.Store(nil)
	s.steady = 0
	s.lastNormal = present.Feedback{}
}

// endCycle closes the current search. The next one starts at normal timing
// with a fresh baseline, which is also the recovery pause between cycles.
func (s *SlackSweep) endCycle(reason string) {
	s.closeCycle(reason)
	s.c = slackCycleState{results: make(map[int64]slackBlocks)}
	if len(s.cycles) >= s.timing.cycles {
		s.finish("")
		return
	}
	s.steady = 0
	s.lastNormal = present.Feedback{}
}

func (s *SlackSweep) closeCycle(reason string) {
	c := &s.c
	r := SlackSweepCycle{Cycle: len(s.cycles) + 1, NormalLeadMS: float64(c.normalLead) / 1e6,
		FineStepMS: float64(c.fineStep) / 1e6, BeamOnBlocks: c.beamOn, BeamOffBlocks: c.beamOff, Reason: reason}
	firstMiss := int64(-1)
	for delay, x := range c.results {
		if x.misses > 0 && (firstMiss < 0 || delay < firstMiss) {
			firstMiss = delay
		}
		r.Delays = append(r.Delays, SlackSweepDelay{float64(delay) / 1e6, x.blocks, x.frames, x.misses, x.unverified})
		r.TotalBlocks += x.blocks
		r.TotalRefreshes += x.frames
	}
	slices.SortFunc(r.Delays, func(a, b SlackSweepDelay) int { return cmp.Compare(a.DelayMS, b.DelayMS) })
	if firstMiss >= 0 {
		v := float64(firstMiss) / 1e6
		r.FirstMissMS = &v
	}
	if best := s.best(slackRepeats); best >= 0 {
		x := c.results[best]
		lead := float64(x.leadSum) / float64(x.frames) / 1e6
		slack := r.NormalLeadMS - lead
		clean := float64(best) / 1e6
		r.Clean, r.MinimumLeadMS, r.SlackMS, r.LargestCleanMS = true, &lead, &slack, &clean
		r.Blocks, r.Refreshes = x.blocks, x.frames
	} else if r.Reason == "" {
		r.Reason = "no delay made every intended refresh across repeated blocks"
	}
	s.baselines += c.baselineFrames
	s.cycles = append(s.cycles, r)
}

func slackStats(v []float64) *SlackSweepStats {
	if len(v) == 0 {
		return nil
	}
	v = slices.Clone(v)
	slices.Sort(v)
	median := v[len(v)/2]
	if len(v)%2 == 0 {
		median = (v[len(v)/2-1] + median) / 2
	}
	return &SlackSweepStats{Min: v[0], Median: median, Max: v[len(v)-1]}
}

func (s *SlackSweep) finish(reason string) {
	s.schedule.Store(nil)
	if s.result != nil {
		return
	}
	// A cycle cut short by Esc or a timeout still counts if a delay already
	// passed its repeated blocks.
	if s.c.beamOn+s.c.beamOff > 0 {
		s.closeCycle(reason)
	}
	r := &SlackSweepResult{Event: "slack_sweep", Mode: s.mode, QueueDepth: s.queue, RefreshPeriodMS: float64(s.period) / 1e6,
		Cycles: len(s.cycles), BurstsSuspended: s.burstsSuspended, PerCycle: s.cycles,
		BaselineRefreshes: s.baselines, NormalRefreshes: s.normalRefreshes, NormalMisses: s.normalMisses, NormalBursts: s.normalBursts, BeamRearms: s.rearmed}
	var leads, slacks, normals []float64
	merged := map[float64]SlackSweepDelay{}
	for _, c := range s.cycles {
		r.BeamOnBlocks += c.BeamOnBlocks
		r.BeamOffBlocks += c.BeamOffBlocks
		r.TotalBlocks += c.TotalBlocks
		r.TotalRefreshes += c.TotalRefreshes
		if r.FineStepMS == 0 {
			r.FineStepMS = c.FineStepMS
		}
		for _, d := range c.Delays {
			m := merged[d.DelayMS]
			m.DelayMS = d.DelayMS
			m.Blocks += d.Blocks
			m.Refreshes += d.Refreshes
			m.MissedRefreshes += d.MissedRefreshes
			m.UnverifiedRefreshes += d.UnverifiedRefreshes
			merged[d.DelayMS] = m
		}
		if c.FirstMissMS != nil && (r.FirstMissMS == nil || *c.FirstMissMS < *r.FirstMissMS) {
			r.FirstMissMS = c.FirstMissMS
		}
		if !c.Clean {
			continue
		}
		r.CleanCycles++
		r.Blocks += c.Blocks
		r.Refreshes += c.Refreshes
		leads, slacks, normals = append(leads, *c.MinimumLeadMS), append(slacks, *c.SlackMS), append(normals, c.NormalLeadMS)
		if r.LargestCleanMS == nil || *c.LargestCleanMS < *r.LargestCleanMS {
			r.LargestCleanMS = c.LargestCleanMS
		}
	}
	for _, d := range merged {
		r.Delays = append(r.Delays, d)
	}
	slices.SortFunc(r.Delays, func(a, b SlackSweepDelay) int { return cmp.Compare(a.DelayMS, b.DelayMS) })
	r.Beam = r.BeamOnBlocks > 0 && r.BeamOffBlocks == 0
	r.MinimumLeadStats, r.SlackStats = slackStats(leads), slackStats(slacks)
	switch {
	case r.CleanCycles > 0:
		r.Stopped = reason
		r.NormalLeadMS = slackStats(normals).Median
		lead, slack := r.MinimumLeadStats.Median, r.SlackStats.Median
		refreshes := slack / r.RefreshPeriodMS
		r.MinimumLeadMS, r.SlackMS, r.SlackRefreshes = &lead, &slack, &refreshes
	case reason != "":
		r.Reason = reason
	case len(s.cycles) > 0:
		r.Reason = s.cycles[0].Reason
	default:
		r.Reason = "no delay made every intended refresh across repeated blocks"
	}
	r.Message = slackMessage(r)
	s.result = r
}

func slackMessage(r *SlackSweepResult) string {
	beam := "beam on"
	switch {
	case r.BeamOnBlocks == 0 && r.BeamOffBlocks == 0:
		beam = "no blocks measured"
	case r.BeamOnBlocks == 0:
		beam = "beam OFF: measured with the beam off"
	case r.BeamOffBlocks > 0:
		beam = fmt.Sprintf("beam off for %d of %d blocks", r.BeamOffBlocks, r.BeamOnBlocks+r.BeamOffBlocks)
	}
	normal := fmt.Sprintf("at normal timing %d missed in %d refreshes (%d beam cut-offs, %d re-armed)",
		r.NormalMisses, r.NormalRefreshes, r.NormalBursts, r.BeamRearms)
	if r.Reason != "" {
		return fmt.Sprintf("%s slack sweep (%s): no measurement (%s); %s", r.Mode, beam, r.Reason, normal)
	}
	stat := func(v *SlackSweepStats) string {
		if r.CleanCycles == 1 {
			return fmt.Sprintf("%.2f ms", v.Median)
		}
		return fmt.Sprintf("%.2f / %.2f / %.2f ms (min / median / max)", v.Min, v.Median, v.Max)
	}
	broke := "no tested delay missed"
	if r.FirstMissMS != nil {
		broke = fmt.Sprintf("first miss at %.2f ms delay", *r.FirstMissMS)
		if r.Cycles > 1 {
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, c := range r.PerCycle {
				if c.FirstMissMS != nil {
					lo, hi = min(lo, *c.FirstMissMS), max(hi, *c.FirstMissMS)
				}
			}
			broke = fmt.Sprintf("first miss per cycle at %.2f to %.2f ms delay", lo, hi)
		}
	}
	if r.BurstsSuspended > 0 {
		broke += fmt.Sprintf("; burst cut-off held back %d times", r.BurstsSuspended)
	}
	cycles := ""
	if r.Cycles > 1 {
		cycles = fmt.Sprintf(", %d of %d cycles clean", r.CleanCycles, r.Cycles)
	}
	stopped := ""
	if r.Stopped != "" {
		stopped = fmt.Sprintf(" (stopped early: %s)", r.Stopped)
	}
	return fmt.Sprintf("%s (%s%s): frames are handed over %.2f ms early at a %.3f ms refresh period; %s early made every refresh; spare %s (%.2f refreshes), over %d blocks and %d refreshes; largest clean delay %.2f ms, %s; %s%s",
		r.Mode, beam, cycles, r.NormalLeadMS, r.RefreshPeriodMS, stat(r.MinimumLeadStats), stat(r.SlackStats), *r.SlackRefreshes,
		r.Blocks, r.Refreshes, *r.LargestCleanMS, broke, normal, stopped)
}

// Result is read by the CLI after the input loop returns, even on cancellation.
func (s *SlackSweep) Result() *SlackSweepResult {
	if s.result == nil {
		s.finish("playback ended before the measurement completed")
	}
	return s.result
}
