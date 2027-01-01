package player

import (
	"beamplay/internal/pacer"
	"beamplay/internal/present"
	"context"
	"sync"
	"time"
)

// PacingDecision is keyed to a submitted present ID by the log wrapper.
// Source counters cover jobs admitted since the preceding refresh decision.
type PacingDecision struct {
	Source                          []SourceDecision `json:",omitempty"`
	SourceDropped                   uint64
	Window                          pacer.Window
	PlannedSubmitNS, ActualSubmitNS int64
	ActualStartNS                   int64
	SourceJobs, DeferredJobs        uint64
	DeferredNS                      int64
	Fallback                        bool
}

// SourceDecision records admission, including a fallback when the estimated
// job cannot fit or feedback is missing. Times use CLOCK_MONOTONIC.
type SourceDecision struct {
	RequestedNS, PlannedNS, ActualNS, CostNS, DeferredNS int64
	Window                                               pacer.Window
	Fallback                                             bool
	Deferred                                             bool
}
type pacingRecorder interface{ RecordPacing(uint64, PacingDecision) }
type compositorPacing struct {
	sourceTail     int64
	sourceRows     []SourceDecision
	sourceDropped  uint64
	mu             sync.Mutex
	estimator      *pacer.Estimator
	feedbackID     uint64
	jobs, deferred uint64
	delay          int64
}

func newCompositorPacing() *compositorPacing {
	return &compositorPacing{estimator: pacer.New(pacer.Defaults())}
}
func waitPacing(ctx context.Context, until int64) error {
	delay := until - present.MonotonicNS()
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(time.Duration(delay))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (p *compositorPacing) feedback(f present.Feedback) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f.PresentID <= p.feedbackID || f.Discarded || !f.HardwareClock {
		return
	}
	p.feedbackID = f.PresentID
	p.estimator.Feedback(f.TimestampNS, int64(f.RefreshNS))
}
func (p *compositorPacing) source(ctx context.Context, cost int64) error {
	initial := present.MonotonicNS()
	x := SourceDecision{RequestedNS: initial, CostNS: cost}
	for {
		p.mu.Lock()
		start, w, ok := p.estimator.Job(max(present.MonotonicNS(), p.sourceTail), cost)
		p.mu.Unlock()
		x.PlannedNS, x.Window, x.Fallback = start, w, !ok
		if !ok || start <= present.MonotonicNS() {
			break
		}
		x.Deferred = true
		if err := waitPacing(ctx, start); err != nil {
			return err
		}
	}
	x.ActualNS = present.MonotonicNS()
	if x.Deferred {
		x.DeferredNS = max(0, x.ActualNS-initial)
	}
	p.mu.Lock()
	p.sourceTail = x.ActualNS + cost
	p.jobs++
	if x.Deferred {
		p.deferred++
		p.delay += x.DeferredNS
	}
	if len(p.sourceRows) < 128 {
		p.sourceRows = append(p.sourceRows, x)
	} else {
		p.sourceDropped++
	}
	p.mu.Unlock()
	return ctx.Err()
}
func (p *compositorPacing) refresh(ctx context.Context, s *Snapshot, target uint64) (PacingDecision, error) {
	p.mu.Lock()
	now := present.MonotonicNS()
	w := p.estimator.Next(now)
	f := s.PacingFeedback
	if w.Valid && f.VblankIndex > 0 && target > f.VblankIndex && target-f.VblankIndex < 16 {
		w = p.estimator.ForFlip(f.TimestampNS + int64(target-f.VblankIndex)*p.estimator.Period())
	} else {
		w.Valid = false
	}
	x := PacingDecision{Window: w, PlannedSubmitNS: w.SubmitByNS, SourceJobs: p.jobs, DeferredJobs: p.deferred, DeferredNS: p.delay, Fallback: !w.Valid}
	x.Source, x.SourceDropped = p.sourceRows, p.sourceDropped
	p.sourceRows = nil
	p.sourceDropped = 0
	p.jobs, p.deferred, p.delay = 0, 0, 0
	p.mu.Unlock()
	if w.Valid {
		if err := waitPacing(ctx, w.SubmitByNS); err != nil {
			return x, err
		}
	}
	x.ActualStartNS = present.MonotonicNS()
	return x, ctx.Err()
}
