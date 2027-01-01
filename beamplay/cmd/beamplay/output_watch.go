package main

import (
	"beamplay/internal/present"
	"beamplay/internal/probe"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

type outputSnapshot struct {
	Output probe.Output
	Reason string
	Err    error
}

// KScreen brightness changes need not produce SDL display events. Keep §4.5
// metadata queries on a separate worker; input consumes only an atomic latch.
type outputWatch struct {
	snapshot atomic.Pointer[outputSnapshot]
	blocked  atomic.Bool
}

func usableOutput(o probe.Output) bool {
	return o.Name != "" && o.Width > 0 && o.Height > 0 && o.HDR == "enabled" &&
		positiveFinite(o.NominalHz) && positiveFinite(o.Scale) &&
		positiveFinite(o.ReferenceNits) && positiveFinite(o.PeakNits)
}
func positiveFinite(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

func newOutputWatch(baseline probe.Output) *outputWatch {
	w := &outputWatch{}
	w.publish(baseline, "")
	return w
}
func (w *outputWatch) publish(o probe.Output, reason string) {
	if w.blocked.Load() {
		return
	}
	if !usableOutput(o) && reason == "" {
		reason = "output metadata unavailable (with explicit overrides, use --output-watch 0)"
	}
	s := &outputSnapshot{Output: o, Reason: reason}
	if reason != "" {
		s.Err = errors.New("OUTPUT CHANGED - RESTART TO REPROBE: " + reason)
	}
	w.snapshot.Store(s)
	if reason != "" {
		w.blocked.Store(true)
	}
}
func (w *outputWatch) poll(e *present.Events) error {
	if w != nil && w.blocked.Load() {
		e.PropertiesChanged = true
		e.TimingReady = false
		return w.snapshot.Load().Err
	}
	return nil
}

// outputWatchFailures consecutive failed queries count as lost metadata. A
// single slow or failed kscreen-doctor run (KWin or D-Bus busy) does not.
const outputWatchFailures = 3

type outputQuery func(context.Context, string) (probe.Output, error)

func queryKScreenOutput(ctx context.Context, name string) (probe.Output, error) {
	cmd := exec.CommandContext(ctx, "kscreen-doctor", "-o")
	// Bound pipe draining too if a descendant inherits stdout after cancellation.
	cmd.WaitDelay = 100 * time.Millisecond
	raw, err := cmd.Output()
	if err != nil {
		return probe.Output{}, err
	}
	for _, o := range probe.ParseOutputs(string(raw)) {
		if o.Name == name {
			return o, nil
		}
	}
	return probe.Output{}, fmt.Errorf("output %q missing", name)
}

// Cancellation intentionally has no join: Esc never waits on a subprocess.
// interval 0 disables the watch entirely, including the baseline check, so an
// output kscreen-doctor cannot describe can still run on explicit
// reference/peak/refresh overrides (test suite: it spawns a KDE client each
// tick).
func startOutputWatch(baseline probe.Output, interval time.Duration) (*outputWatch, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if interval <= 0 {
		return &outputWatch{}, cancel
	}
	w := newOutputWatch(baseline)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// Same budget as the launch probe; queries run off the input thread.
		w.run(ctx, baseline, ticker.C, 5*time.Second, queryKScreenOutput)
	}()
	return w, cancel
}

// run blocks timing as soon as a query returns metadata that differs from
// the baseline, but only after outputWatchFailures consecutive failed queries;
// a success resets the count and polling continues.
func (w *outputWatch) run(ctx context.Context, baseline probe.Output, ticks <-chan time.Time, timeout time.Duration, query outputQuery) {
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
		}
		queryCtx, cancel := context.WithTimeout(ctx, timeout)
		o, err := query(queryCtx, baseline.Name)
		cancel()
		if ctx.Err() != nil {
			return
		}
		reason := ""
		if err != nil {
			if failures++; failures < outputWatchFailures {
				fmt.Fprintf(os.Stderr, "event=output_watch_query_failed attempt=%d err=%q\n", failures, err)
				continue
			}
			reason = fmt.Sprintf("output metadata access lost (%d queries in a row): %v", failures, err)
		} else if failures = 0; o != baseline {
			reason = "output metadata changed; restart to reprobe"
		}
		w.publish(o, reason)
		if w.blocked.Load() {
			return
		}
	}
}
