package main

import (
	"beamplay/internal/present"
	"beamplay/internal/probe"
	"beamplay/internal/testenv"
	"context"
	"errors"
	"testing"
	"time"
)

func watchBaseline() probe.Output {
	return probe.Output{Name: "DP-1", Width: 3840, Height: 2160, NominalHz: 240, Scale: 1.45, ReferenceNits: 270, PeakNits: 400, HDR: "enabled", VRR: "incapable"}
}

func runWatchQuery(w *outputWatch, baseline probe.Output, query outputQuery) {
	ticks := make(chan time.Time, 1)
	ticks <- time.Time{}
	close(ticks)
	w.run(context.Background(), baseline, ticks, time.Second, query)
}

func TestOutputWatchChanges(t *testing.T) {
	changes := map[string]func(*probe.Output){
		"reference": func(o *probe.Output) { o.ReferenceNits = 250 },
		"peak":      func(o *probe.Output) { o.PeakNits = 350 },
		"HDR":       func(o *probe.Output) { o.HDR = "disabled" },
		"scale":     func(o *probe.Output) { o.Scale = 1.5 },
		"mode":      func(o *probe.Output) { o.Width = 1920 },
		"refresh":   func(o *probe.Output) { o.NominalHz = 120 },
		"output":    func(o *probe.Output) { o.Name = "HDMI-A-1" },
		"VRR":       func(o *probe.Output) { o.VRR = "enabled" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			baseline := watchBaseline()
			changed := baseline
			change(&changed)
			w := newOutputWatch(baseline)
			runWatchQuery(w, baseline, func(context.Context, string) (probe.Output, error) { return changed, nil })
			e := present.Events{TimingReady: true}
			if err := w.poll(&e); err == nil || !e.PropertiesChanged || e.TimingReady {
				t.Fatalf("unsafe metadata accepted: %+v %v", e, err)
			}
			// Returning to the initial values cannot re-arm a stale renderer.
			w.publish(baseline, "")
			if !w.blocked.Load() {
				t.Fatal("safety latch cleared")
			}
		})
	}
}

func TestOutputWatchActualBaselineAndLoss(t *testing.T) {
	baseline := watchBaseline()
	w := newOutputWatch(baseline)
	// Configured calibration is deliberately absent: actual metadata snapshots
	// are compared to each other, never to explicit R/P overrides.
	runWatchQuery(w, baseline, func(context.Context, string) (probe.Output, error) { return baseline, nil })
	e := present.Events{TimingReady: true}
	if err := w.poll(&e); err != nil || e.PropertiesChanged {
		t.Fatalf("baseline blocked: %v", err)
	}
	runWatchQueries(w, baseline, outputWatchFailures, func(context.Context, string) (probe.Output, error) {
		return probe.Output{}, errors.New("permission lost")
	})
	if err := w.poll(&e); err == nil || !e.PropertiesChanged {
		t.Fatal("query loss not fatal")
	}
	w = newOutputWatch(probe.Output{})
	if err := w.poll(&e); err == nil {
		t.Fatal("missing baseline accepted")
	}
}

func TestOutputWatchCancellationAndDeadline(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	baseline := watchBaseline()
	w := newOutputWatch(baseline)
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time, 1)
	ticks <- time.Time{}
	entered := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.run(ctx, baseline, ticks, time.Second, func(ctx context.Context, _ string) (probe.Output, error) {
			close(entered)
			<-ctx.Done()
			return probe.Output{}, ctx.Err()
		})
	}()
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled query stuck")
	}
	if w.blocked.Load() {
		t.Fatal("normal shutdown became metadata failure")
	}
	w = newOutputWatch(baseline)
	ticks = make(chan time.Time, outputWatchFailures)
	for range outputWatchFailures {
		ticks <- time.Time{}
	}
	close(ticks)
	w.run(context.Background(), baseline, ticks, time.Millisecond, func(ctx context.Context, _ string) (probe.Output, error) {
		<-ctx.Done()
		return probe.Output{}, ctx.Err()
	})
	if !w.blocked.Load() {
		t.Fatal("repeated deadline failures did not latch")
	}
}

func TestOutputWatchPollNoAlloc(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		w := newOutputWatch(watchBaseline())
		if blocked {
			w.publish(probe.Output{}, "metadata lost")
		}
		if got := testing.AllocsPerRun(1000, func() { e := present.Events{}; _ = w.poll(&e) }); got != 0 {
			t.Fatalf("blocked=%t allocs=%g", blocked, got)
		}
	}
}

// --output-watch 0 turns the watch off entirely: an unprobed output (run with
// explicit reference/peak/refresh overrides) must not latch timing off at
// startup (review finding 8).
func TestOutputWatchDisabledDoesNotCheckBaseline(t *testing.T) {
	w, cancel := startOutputWatch(probe.Output{}, 0)
	defer cancel()
	e := present.Events{TimingReady: true}
	if err := w.poll(&e); err != nil || e.PropertiesChanged || !e.TimingReady {
		t.Fatalf("disabled watch blocked timing: changed=%t ready=%t %v", e.PropertiesChanged, e.TimingReady, err)
	}
}

func runWatchQueries(w *outputWatch, baseline probe.Output, n int, query outputQuery) {
	ticks := make(chan time.Time, n)
	for range n {
		ticks <- time.Time{}
	}
	close(ticks)
	w.run(context.Background(), baseline, ticks, time.Second, query)
}

// One slow or failed kscreen-doctor run is not an output change; only
// outputWatchFailures in a row are (review finding 9).
func TestOutputWatchToleratesTransientQueryFailure(t *testing.T) {
	baseline := watchBaseline()
	w := newOutputWatch(baseline)
	calls := 0
	runWatchQueries(w, baseline, 2*outputWatchFailures, func(context.Context, string) (probe.Output, error) {
		calls++
		if calls%outputWatchFailures == 0 {
			return baseline, nil
		}
		return probe.Output{}, context.DeadlineExceeded
	})
	e := present.Events{TimingReady: true}
	if err := w.poll(&e); err != nil || e.PropertiesChanged || !e.TimingReady {
		t.Fatalf("transient failures blocked timing: %+v %v", e, err)
	}
	if calls != 2*outputWatchFailures {
		t.Fatalf("watch stopped polling after %d queries", calls)
	}
	runWatchQueries(w, baseline, outputWatchFailures, func(context.Context, string) (probe.Output, error) {
		return probe.Output{}, errors.New("permission lost")
	})
	if err := w.poll(&e); err == nil || !e.PropertiesChanged || e.TimingReady {
		t.Fatalf("persistent query loss not fatal: %+v %v", e, err)
	}
}

// A fullscreen <-> window switch (control socket) changes only the window:
// kscreen-doctor still reports the output's own mode, scale and HDR, so the
// watch stays open through it, and events from the switch (timing
// requalifying while windowed) pass through poll untouched. The window's
// pixel changes themselves are exempted in native.c
// (present.TestModeSwitchIsNotAnOutputChange).
func TestOutputWatchIgnoresWindowSwitch(t *testing.T) {
	baseline := watchBaseline()
	w := newOutputWatch(baseline)
	for range 3 { // fullscreen, windowed, fullscreen again
		runWatchQuery(w, baseline, func(context.Context, string) (probe.Output, error) { return baseline, nil })
	}
	for _, ready := range []bool{false, true} {
		e := present.Events{TimingReady: ready}
		if err := w.poll(&e); err != nil || e.PropertiesChanged || e.TimingReady != ready {
			t.Fatalf("window switch read as an output change: %+v %v", e, err)
		}
	}
	if w.blocked.Load() {
		t.Fatal("watch latched on a window switch")
	}
}
