package main

import (
	"beamplay/internal/config"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// The input owner publishes a bounded mailbox; its worker owns encoding and
// filesystem writes. Neither rendering nor input waits for diagnostic output.
type presentLog struct {
	pacingEnabled atomic.Bool
	pacingMu      sync.Mutex
	pacingRows    [64]struct {
		id       uint64
		decision player.PacingDecision
	}
	*present.NativeDisplay
	rows                   chan presentLogRow
	dropped                atomic.Uint64
	done                   chan struct{}
	all                    bool
	lastNS, maxLatencyNS   int64
	diagnostics            func() player.Diagnostics
	refreshTiming          func() player.RefreshTiming
	plan                   func() *player.PlanInfo
	lastPlan               *player.PlanInfo
	file                   func() string
	lastFile               string
	outputWatch            *outputWatch
	lastState              player.Snapshot
	stateSeen              bool
	decaySeen              bool
	lastDecay              float64
	wakeBegin, wakePresent latencyHistogram
	health                 healthLog
}
type presentLogRow struct {
	Pacing                                          *player.PacingDecision `json:",omitempty"`
	Event                                           string                 `json:"event"`
	Feedback                                        present.Feedback       `json:"feedback"`
	SubmissionToPresentNS, MaxSubmissionToPresentNS int64
	LatencyAvailable                                bool
	// Wake latency of the refresh that rendered this present (see
	// present.WakeLatency): scanout of the feedback that freed its slot ->
	// render loop begin, and -> vkQueuePresentKHR return.
	WakeLatencyAvailable                 bool  `json:",omitempty"`
	WakeToBeginNS, WakeToPresentReturnNS int64 `json:",omitempty"`
	// WakeSummary is set only on the event=wake_latency_summary row.
	WakeSummary            *wakeSummary `json:",omitempty"`
	TimingReady            bool
	HardwareTimingReady    bool `json:",omitempty"`
	TimingReason           string
	PhaseSource            string
	Discontinuities        uint64
	Beam                   bool
	WhiteNits              float64
	MeasuredHz             float64
	TargetMSC              uint64
	Missed, LogRowsDropped uint64
	ClampDiagnostics       player.Diagnostics
	RefreshTiming          player.RefreshTiming
	// Plan is the file's cadence (CRT Hz, fph, flashes) when known, so each
	// log identifies which CRT rate was being viewed.
	Plan *player.PlanInfo `json:",omitempty"`
	// File is the media file on the event=media row: at startup and after
	// each control-socket load.
	File string `json:",omitempty"`
	// Look is the layered config on event=look_settings, never per-present.
	Look *lookSettings `json:",omitempty"`
	// Only display_state carries pause state and its CLOCK_MONOTONIC time.
	// A pointer preserves false while omitting the field on present rows.
	Paused           *bool            `json:",omitempty"`
	StateTimestampNS int64            `json:",omitempty"`
	Decay            *decayLogStep    `json:",omitempty"`
	Window           *windowLogChange `json:",omitempty"`
}

type windowLogChange struct {
	Timestamp   string `json:"wall_utc"`
	MonotonicNS int64  `json:"monotonic_ns"`
	On          bool   `json:"on"`
	Dropped     uint64 `json:"dropped,omitempty"`
}

type decayLogStep struct {
	Timestamp   string  `json:"timestamp"`
	MonotonicNS int64   `json:"monotonic_ns"`
	Scene       string  `json:"scene"`
	Value       float64 `json:"phosphor_decay"`
	TargetMSC   uint64  `json:"target_msc"`
	Beam        bool    `json:"beam"`
}

type lookSettings struct {
	Path          string  `json:"path"`
	PhosphorDecay float64 `json:"phosphor_decay"`
	BlackLift     float64 `json:"black_lift"`
	FPHSlew       float64 `json:"fph_slew"`
	CRTHz         float64 `json:"crt_hz"`
	Gain          float64 `json:"gain"`
	WhiteNits     float64 `json:"white_nits"`
	MinFlash      float64 `json:"min_flash"`
	SeamSoften    float64 `json:"seam_soften"`
	TubeLines     int     `json:"tube_lines"`
	Mask          bool    `json:"mask"`
	MaskType      string  `json:"mask_type"`
}

// LookChanged implements player.LookObserver. Only launch and successful
// switches call it; JSON encoding stays with the existing log worker.
func (p *presentLog) LookChanged(path string, c config.Config) {
	if path == "" {
		path = "none"
	}
	s := &lookSettings{Path: path, PhosphorDecay: c.PhosphorDecay, BlackLift: c.BlackLift,
		FPHSlew: c.FPHSlew, CRTHz: c.CRTHz, Gain: c.Gain, WhiteNits: c.WhiteNits,
		MinFlash: c.MinFlash, SeamSoften: c.SeamSoften, TubeLines: c.TubeLines,
		Mask: c.Mask, MaskType: c.MaskType}
	fmt.Fprintf(os.Stderr, "event=look_settings path=%q phosphor_decay=%g black_lift=%g fph_slew=%g crt_hz=%g gain=%g white_nits=%g min_flash=%g seam_soften=%g tube_lines=%d mask=%t mask_type=%q\n",
		s.Path, s.PhosphorDecay, s.BlackLift, s.FPHSlew, s.CRTHz, s.Gain, s.WhiteNits, s.MinFlash, s.SeamSoften, s.TubeLines, s.Mask, s.MaskType)
	if !p.all { // No timing file: stderr already has the settings line.
		return
	}
	select {
	case p.rows <- presentLogRow{Event: "look_settings", Look: s}:
	default:
		p.dropped.Add(1)
	}

}

func newPresentLog(display *present.NativeDisplay, w io.Writer, all bool) *presentLog {
	p := &presentLog{NativeDisplay: display, rows: make(chan presentLogRow, 256), done: make(chan struct{}), all: all, health: healthLog{w: os.Stderr}}
	go func() {
		defer close(p.done)
		encoder := json.NewEncoder(w)
		failed := false
		for row := range p.rows {
			if failed {
				p.dropped.Add(1)
				continue
			}
			if err := encoder.Encode(row); err != nil {
				failed = true
				p.dropped.Add(1)
				fmt.Fprintf(os.Stderr, "event=timing_log_error error=%q recording=stopped\n", err)
			}
		}
	}()
	return p
}
func (p *presentLog) Hide() {
	p.recordPhase("display_hide_begin")
	p.NativeDisplay.Hide()
	p.recordPhase("display_hide_end")
}
func (p *presentLog) recordPhase(event string) {
	select {
	case p.rows <- presentLogRow{Event: event}:
	default:
		p.dropped.Add(1)
	}
}

// SetFullscreen records the window transition before handing it to the display.
func (p *presentLog) SetFullscreen(on bool, width, height int) error {
	p.recordPhase(fmt.Sprintf("fullscreen_%t", on))
	return p.NativeDisplay.SetFullscreen(on, width, height)
}
func (p *presentLog) StateChanged(s player.Snapshot) {
	if s.DecayScene != "" && (!p.decaySeen || p.lastDecay != s.DecayValue) {
		p.decaySeen, p.lastDecay = true, s.DecayValue
		step := &decayLogStep{Timestamp: time.Now().UTC().Format(time.RFC3339Nano), MonotonicNS: present.MonotonicNS(), Scene: s.DecayScene, Value: s.DecayValue, TargetMSC: s.MSC, Beam: s.Beam}
		fmt.Fprintf(os.Stderr, "event=decay_step timestamp=%s monotonic_ns=%d scene=%q phosphor_decay=%g target_msc=%d beam=%t\n", step.Timestamp, step.MonotonicNS, step.Scene, step.Value, step.TargetMSC, step.Beam)
		if p.all {
			select {
			case p.rows <- presentLogRow{Event: "decay_step", Decay: step}:
			default:
				p.dropped.Add(1)
			}
		}
	}
	if p.stateSeen && p.lastState.Beam == s.Beam && p.lastState.Paused == s.Paused && p.lastState.TimingReady == s.TimingReady && p.lastState.PhaseSource == s.PhaseSource {
		return
	}
	p.lastState, p.stateSeen = s, true
	paused := s.Paused // Allocate only after the unchanged-state fast return.
	select {
	case p.rows <- presentLogRow{Event: "display_state", Beam: s.Beam, Paused: &paused, StateTimestampNS: present.MonotonicNS(), WhiteNits: s.WhiteNits, TimingReady: s.TimingReady, PhaseSource: s.PhaseSource, MeasuredHz: s.MeasuredHz, TargetMSC: s.MSC}:
	default:
		p.dropped.Add(1)
	}
}

// RecordPacing stores bounded, ID-matched decisions before native submission.
func (p *presentLog) RecordPacing(id uint64, x player.PacingDecision) {
	p.pacingEnabled.Store(true)
	p.pacingMu.Lock()
	defer p.pacingMu.Unlock()
	p.pacingRows[id%64].id = id
	p.pacingRows[id%64].decision = x
}
func (p *presentLog) pacingFor(id uint64) *player.PacingDecision {
	p.pacingMu.Lock()
	defer p.pacingMu.Unlock()
	x := p.pacingRows[id%64]
	if id == 0 || x.id != id {
		return nil
	}
	return &x.decision
}
func (p *presentLog) PollEvents() (present.Events, error) {
	e, err := p.NativeDisplay.PollEvents()
	if watchErr := p.outputWatch.poll(&e); watchErr != nil {
		err = watchErr
	}
	p.record(e)
	return e, err
}

// Without --timing-log, a full record this often is enough beside healthLog.
const summaryEveryNS = 10e9

func (p *presentLog) record(e present.Events) {
	for _, change := range e.WindowChanges[:e.WindowChangeCount] {
		p.recordWindowChange(change, e.WindowChangesDropped, os.Stderr)
	}
	if p.file != nil {
		if f := p.file(); f != p.lastFile {
			p.lastFile = f
			select {
			case p.rows <- presentLogRow{Event: "media", File: f}:
			default:
				p.dropped.Add(1)
			}
		}
	}
	var plan *player.PlanInfo
	if p.plan != nil {
		plan = p.plan()
	}
	if plan != nil && plan != p.lastPlan {
		p.lastPlan = plan
		select {
		case p.rows <- presentLogRow{Event: "plan", Plan: plan}:
		default:
			p.dropped.Add(1)
		}
	}
	count := e.FeedbackCount
	if count == 0 && e.Presented {
		e.Feedbacks[0] = e.Feedback
		count = 1
	}
	for i := 0; i < count; i++ {
		feedback := e.Feedbacks[i]
		latency, latencyErr := present.SubmissionLatency(feedback)
		if latencyErr == nil && latency > p.maxLatencyNS {
			p.maxLatencyNS = latency
		}
		toBegin, toPresent, wakeOK := present.WakeLatency(feedback)
		if wakeOK {
			p.wakeBegin.add(toBegin)
			p.wakePresent.add(toPresent)
		}
		p.health.refresh(feedback, latency, latencyErr == nil, p.lastState.Beam)
		if i == count-1 {
			p.health.total(e.Missed, feedback, latency, p.lastState.Beam)
		}
		var pacing *player.PacingDecision
		if p.pacingEnabled.Load() {
			pacing = p.pacingFor(feedback.PresentID)
		}
		if pacing != nil || p.all || feedback.Discarded || feedback.Discontinuity || feedback.TimestampNS-p.lastNS >= summaryEveryNS || p.lastNS == 0 {
			row := presentLogRow{Event: "present", Feedback: feedback, SubmissionToPresentNS: latency, MaxSubmissionToPresentNS: p.maxLatencyNS, LatencyAvailable: latencyErr == nil, WakeLatencyAvailable: wakeOK, WakeToBeginNS: toBegin, WakeToPresentReturnNS: toPresent, TimingReady: e.TimingReady, TimingReason: e.TimingReason, PhaseSource: e.PhaseSource, Discontinuities: e.Discontinuities, MeasuredHz: e.MeasuredHz, TargetMSC: e.TargetMSC, Missed: e.Missed, LogRowsDropped: p.dropped.Load()}
			// Beam/white come from the newest input-owned state, so each
			// present row shows whether the beam was on when it was rendered.
			row.Pacing = pacing
			row.Beam, row.WhiteNits = p.lastState.Beam, p.lastState.WhiteNits
			row.HardwareTimingReady = e.TimingReady
			if p.stateSeen {
				row.TimingReady, row.TimingReason = p.lastState.TimingReady, p.lastState.TimingReason
			}
			row.Plan = plan
			if p.diagnostics != nil {
				row.ClampDiagnostics = p.diagnostics()
			}
			if p.refreshTiming != nil {
				row.RefreshTiming = p.refreshTiming()
			}
			select {
			case p.rows <- row:
			default:
				p.dropped.Add(1)
			}
			p.lastNS = feedback.TimestampNS
		}
	}
}

func (p *presentLog) recordWindowChange(change present.WindowChange, dropped uint64, stderr io.Writer) {
	event := "window_focus"
	if change.Fullscreen {
		event = "window_fullscreen"
	}
	// Keep wall time aligned with capture time if SDL/input was delayed.
	wall := time.Now().Add(-time.Duration(max(0, present.MonotonicNS()-change.TimestampNS)))
	w := &windowLogChange{Timestamp: wall.UTC().Format(time.RFC3339Nano), MonotonicNS: change.TimestampNS, On: change.On, Dropped: dropped}
	_ = json.NewEncoder(stderr).Encode(struct {
		Event string `json:"event"`
		*windowLogChange
	}{event, w})
	select {
	case p.rows <- presentLogRow{Event: event, Window: w}:
	default:
		p.dropped.Add(1)
	}
}

// latencyHistogram keeps exact count/max and 10 µs buckets up to 50 ms, so a
// multi-hour session costs a fixed 40 KB. Percentiles report the bucket's
// upper edge (never optimistic); values past the last bucket report max.
const latencyBucketNS, latencyBuckets = 10_000, 5000

type latencyHistogram struct {
	count, negative uint64
	max             int64
	buckets         [latencyBuckets + 1]uint64
}

func (h *latencyHistogram) add(ns int64) {
	h.count++
	if h.count == 1 || ns > h.max {
		h.max = ns
	}
	if ns < 0 {
		h.negative++
		ns = 0
	}
	h.buckets[min(ns/latencyBucketNS, latencyBuckets)]++
}

// percentile is nearest-rank: the smallest bucket edge covering q of samples.
func (h *latencyHistogram) percentile(q float64) int64 {
	if h.count == 0 {
		return 0
	}
	rank := uint64(math.Ceil(q * float64(h.count)))
	rank = max(rank, 1)
	seen := uint64(0)
	for i, n := range h.buckets {
		seen += n
		if seen >= rank {
			if i == latencyBuckets {
				return h.max
			}
			return min(int64(i+1)*latencyBucketNS, h.max)
		}
	}
	return h.max
}

type latencyStats struct {
	Count, Negative     uint64
	P50NS, P99NS, MaxNS int64
}

func (h *latencyHistogram) stats() latencyStats {
	return latencyStats{Count: h.count, Negative: h.negative, P50NS: h.percentile(.5), P99NS: h.percentile(.99), MaxNS: h.max}
}

type wakeSummary struct{ ScanoutToBegin, ScanoutToPresentReturn latencyStats }

// summary is called by the input owner (record's thread) once it has returned.
func (p *presentLog) summary() wakeSummary {
	return wakeSummary{p.wakeBegin.stats(), p.wakePresent.stats()}
}

// writeSummary emits the wake-latency summary as a JSONL row and a stderr line.
func (p *presentLog) writeSummary(stderr io.Writer) {
	p.health.endMinute()
	s := p.summary()
	select {
	case p.rows <- presentLogRow{Event: "wake_latency_summary", WakeSummary: &s, LogRowsDropped: p.dropped.Load()}:
	default:
		p.dropped.Add(1)
	}
	b, t := s.ScanoutToBegin, s.ScanoutToPresentReturn
	fmt.Fprintf(stderr, "event=wake_latency_summary samples=%d negative=%d begin_p50_ms=%.3f begin_p99_ms=%.3f begin_max_ms=%.3f present_p50_ms=%.3f present_p99_ms=%.3f present_max_ms=%.3f\n",
		b.Count, b.Negative, float64(b.P50NS)/1e6, float64(b.P99NS)/1e6, float64(b.MaxNS)/1e6, float64(t.P50NS)/1e6, float64(t.P99NS)/1e6, float64(t.MaxNS)/1e6)
}
