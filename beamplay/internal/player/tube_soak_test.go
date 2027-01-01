package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// TestDVDTubeSoak4K measures interleaved picture/beam work, without a window,
// presenter, audio device or display changes. Normal runs spend 60s per rate;
// -short spends 3s per rate. BEAMPLAY_SOAK_DURATION (Go duration, e.g. 5s)
// overrides either. Timing is evidence, never a pass/fail threshold.
func TestDVDTubeSoak4K(t *testing.T) {
	testenv.RequireGPU(t)
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("set BEAMPLAY_COST_TESTS=1 to measure GPU cost")
	}
	duration := 60 * time.Second
	if testing.Short() {
		duration = 3 * time.Second
	}
	if text := os.Getenv("BEAMPLAY_SOAK_DURATION"); text != "" {
		var err error
		duration, err = time.ParseDuration(text)
		if err != nil || duration < time.Second || duration > time.Hour {
			t.Fatalf("BEAMPLAY_SOAK_DURATION must be between 1s and 1h, got %q", text)
		}
	}
	path := phase0Clip(t, "m_scroll_23976p.mkv")
	for _, hz := range []int{240, 480} {
		t.Run(fmt.Sprintf("%dHz", hz), func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			d, frame := tubeCostInput(t, path)
			cfg := layerPreset(t, "sd480")
			cfg.Width, cfg.Height, cfg.NominalHz = 3840, 2160, float64(hz)
			// The scroll fixture is synthetic 24000/1001. Keep its decoded
			// pixels alive and repeat the full picture preparation, rather
			// than introducing decoder/IO noise into this GPU experiment.
			goldenPictures(t, d, cfg, path, func(l *renderLoop) {
				runTubeSoak(t, l, frame, hz, duration)
			})
		})
	}
}

type tubeSoakInterval struct{ start, end time.Time }

type tubeSoakPicture struct {
	slot int
	tubeSoakInterval
	err error
}

func runTubeSoak(t *testing.T, l *renderLoop, frame *media.Frame, hz int, duration time.Duration) {
	t.Helper()
	d, cfg, sp := l.d, *l.cfg, l.variants[0].setup
	if !l.plan.Beam || l.plan.Flashes <= 0 || !l.fph.Valid() {
		t.Fatalf("no beam cadence at %d Hz: %+v", hz, l.plan)
	}
	// Multiply the planned (including seam slew) refreshes per tube sweep
	// by flashes per source picture. At 480 this is 20.004 refreshes with
	// SD 480's slew, rather than an independently invented 20-repeat.
	repeat := clock.New(l.fph.Num*uint64(l.plan.Flashes), l.fph.Den)
	count := int(int64(duration) * int64(hz) / int64(time.Second))
	expectedPictures, err := clock.Cycle(uint64(count-1), repeat)
	if err != nil {
		t.Fatal(err)
	}
	period := time.Second / time.Duration(hz)
	t.Logf("%d Hz: duration=%s expected_refreshes=%d source=24000/1001 played_speed=%.9f fph=%s flashes=%d refreshes_per_picture=%s",
		hz, duration, count, l.plan.Speed, l.fph, l.plan.Flashes, repeat)
	t.Log("completion uses device Finish after each refresh (whole-device drain; conservative, changes queueing); GPU busy fraction is a wall-time upper estimate, not hardware utilization")

	tex, err := picture.NewTextures(d, []pictureSetup{sp}, cfg.Width, cfg.Height)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	// goldenPictures seeds three immutable history fields. Allocate the
	// other half of playback's six-slot pool for the picture worker.
	var extra []*gpu.Texture
	defer func() {
		d.Finish()
		for _, x := range extra {
			x.Close()
		}
	}()
	alloc := func(w, h int) *gpu.Texture {
		x, err := d.NewTexture(w, h, 16)
		if err != nil {
			t.Fatal(err)
		}
		extra = append(extra, x)
		return x
	}
	// Match the isolated cost test's RGBA16F output instead of the
	// RGBA32F target goldenPictures uses for exact pixel comparisons.
	goldenTarget := l.target
	l.target = alloc(cfg.Width, cfg.Height)
	defer func() { l.target = goldenTarget }()
	free := make(chan int, len(l.p.slots))
	for i := 3; i < len(l.p.slots); i++ {
		l.p.slots[i].texture = alloc(cfg.Width, cfg.Height)
		if l.halation {
			l.p.slots[i].halo = alloc((cfg.Width+look.Downsample-1)/look.Downsample, (cfg.Height+look.Downsample-1)/look.Downsample)
		}
		free <- i
	}
	snapshot := Snapshot{Beam: true, TimingReady: true, WhiteNits: cfg.WhiteNits}
	beam := func(msc uint64) error {
		if _, _, _, ok := l.beam(&snapshot, msc, &cfg, &cfg, l.scanTransmission); !ok || !l.params.Beam {
			return fmt.Errorf("beam setup failed at refresh %d", msc)
		}
		return d.Refresh(l.target, l.p.slots[l.ring[0]].texture, l.p.slots[l.ring[1]].texture, l.p.slots[l.ring[2]].texture, l.params)
	}
	// Compile both paths and retire all warm-up jobs before starting the
	// clock. Use the actual worker's scratch and an unused field for warmup.
	warmSlot := &l.p.slots[3]
	if err := drawPicture(context.Background(), d, warmSlot.texture, warmSlot.halo, tex.Looks, sp, 0, tex.Natives[0], tex.BlurFor(sp, tex.Natives[0]), frame.AVFrame(), nil, nil); err != nil {
		t.Fatal(err)
	}
	initialRing := l.ring
	for _, ring := range [][3]int{{0, 1, 2}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 0, 0}} {
		l.ring = ring
		if err := beam(0); err != nil {
			t.Fatal(err)
		}
		d.Finish()
	}
	l.ring = initialRing

	ctx, cancel := context.WithCancel(context.Background())
	jobs := make(chan uint64, count) // enqueueing never stalls a refresh
	ready := make(chan tubeSoakPicture, 3)
	workerDone := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(workerDone)
		for {
			var source uint64
			select {
			case <-ctx.Done():
				return
			case n, ok := <-jobs:
				if !ok {
					return
				}
				source = n
			}
			var index int
			select {
			case <-ctx.Done():
				return
			case index = <-free:
			}
			slot := &l.p.slots[index]
			// As in pictureWorker.deliver, old refreshes must release a
			// texture on the GPU before it can be written again.
			err := picture.Wait(ctx, d, slot.texture.PollIdle)
			started := time.Now()
			if err == nil {
				tex.Looks.FrameAt(time.Duration(float64(source) * float64(time.Second) / (24000.0 / 1001)))
				err = drawPicture(ctx, d, slot.texture, slot.halo, tex.Looks, sp, 0, tex.Natives[0], tex.BlurFor(sp, tex.Natives[0]), frame.AVFrame(), nil, nil)
			}
			if err == nil {
				err = picture.Wait(ctx, d, func() (bool, error) {
					idle, err := slot.texture.PollIdle()
					if idle && err == nil && slot.halo != nil {
						return slot.halo.PollIdle()
					}
					return idle, err
				})
			}
			result := tubeSoakPicture{index, tubeSoakInterval{started, time.Now()}, err}
			select {
			case <-ctx.Done():
				return
			case ready <- result:
			}
			if err != nil {
				return
			}
		}
	}()
	// Join before any frame, scratch, field or device owner can be freed,
	// including when the refresh goroutine fails a test assertion.
	defer func() { cancel(); <-workerDone; d.Finish() }()

	lateness := make([]time.Duration, 0, count)
	submit := make([]time.Duration, 0, count)
	finished := make([]time.Duration, 0, count)
	work := make([]time.Duration, 0, count)
	active := make([]tubeSoakInterval, 0, 2*count)
	submittedPictures, completedPictures := 0, 0
	rotate := func(result *tubeSoakPicture) {
		old := l.ring
		l.ring[2], l.ring[1] = l.ring[1], l.ring[0]
		if result != nil {
			if result.err != nil {
				t.Fatal(result.err)
			}
			l.ring[0] = result.slot
			active = append(active, result.tubeSoakInterval)
			completedPictures++
		}
		// Like renderLoop.rotate, repeated tube sweeps alias the same
		// source field. This also exercises the beam shader's actual
		// alias specializations, rather than always reading 3 fields.
		for i, index := range old {
			if !slices.Contains(old[:i], index) && !slices.Contains(l.ring[:], index) {
				free <- index
			}
		}
	}

	logTubeSoakLoad(t)
	// Request exactly playback's configured priority on this already pinned
	// refresh thread, after compilation/allocation. The shared helper returns
	// both success and the actual policy; refusal still permits measurement.
	desc, priorityOK := setThreadPriority(cfg.Diag.RenderPriority)
	t.Logf("render thread priority: requested_level=%d granted=%t %s; pacing=clock_nanosleep(TIMER_ABSTIME) final_spin=%s", cfg.Diag.RenderPriority, priorityOK, desc, tubeSoakSpin)
	priorityActive := true
	resetPriority := func() {
		if priorityActive {
			desc, ok := setThreadPriority(0)
			t.Logf("render thread priority reset: ok=%t %s", ok, desc)
			priorityActive = false
		}
	}
	defer resetPriority() // before the pinned goroutine unlocks, including failure
	start := time.Now()
	startNS := present.MonotonicNS()
	var previousSource, previousSweep uint64
	for msc := 0; msc < count; msc++ {
		// Absolute deadlines retain overruns instead of resetting the
		// clock or skipping hard refreshes. Integer division per tick
		// distributes the fractional nanosecond in 1/480s without drift.
		tickNS := startNS + int64(msc)*int64(time.Second)/int64(hz)
		wakeNS, err := waitTubeSoakTick(tickNS)
		if err != nil {
			t.Fatalf("absolute monotonic sleep: %v", err)
		}
		woke := time.Now()
		lateness = append(lateness, time.Duration(max(wakeNS-tickNS, 0)))
		sweep, err := clock.Cycle(uint64(msc), l.fph)
		if err != nil {
			t.Fatal(err)
		}
		if sweep != previousSweep {
			select {
			case result := <-ready:
				rotate(&result)
			default:
				rotate(nil)
			}
			previousSweep = sweep
		}
		source, err := clock.Cycle(uint64(msc), repeat)
		if err != nil {
			t.Fatal(err)
		}
		if source != previousSource {
			jobs <- source
			submittedPictures++
			previousSource = source
		}
		if err := beam(uint64(msc)); err != nil {
			t.Fatal(err)
		}
		submittedNS := present.MonotonicNS()
		submit = append(submit, time.Duration(submittedNS-wakeNS))
		// Same completion proof as TestDVDTubeCost4K: this is not a
		// timestamp query or merely the return from command submission.
		d.Finish()
		endNS := present.MonotonicNS()
		end := time.Now()
		if d.Failed() {
			t.Fatal("GPU failed while draining refresh")
		}
		finished = append(finished, time.Duration(endNS-tickNS))
		work = append(work, time.Duration(endNS-wakeNS))
		active = append(active, tubeSoakInterval{woke, end})
	}
	resetPriority() // tail drain, readback, sorting and logging run at normal priority
	close(jobs)
	// Drain every scheduled picture, even if it fell beyond the final
	// refresh; retain its interval but clip it to the measurement window.
	for completedPictures < submittedPictures {
		result := <-ready
		rotate(&result)
	}
	<-workerDone
	d.Finish()
	end := time.Now()
	windowEnd := start.Add(time.Duration(int64(count) * int64(time.Second) / int64(hz)))
	if len(finished) != count || completedPictures != submittedPictures || uint64(submittedPictures) != expectedPictures {
		t.Fatalf("incomplete soak: refreshes=%d/%d pictures_completed=%d pictures_submitted=%d pictures_expected=%d", len(finished), count, completedPictures, submittedPictures, expectedPictures)
	}
	pixels, err := l.target.Readback()
	if err != nil {
		t.Fatal(err)
	}
	if len(pixels) != cfg.Width*cfg.Height*4 || !slices.ContainsFunc(pixels, func(x float32) bool { return x > 0 && !math.IsInf(float64(x), 0) && !math.IsNaN(float64(x)) }) {
		t.Fatal("last frame readback is empty or has no finite nonzero samples")
	}
	tickOneLate, tickThreeLate := tubeSoakDeadlineCounts(finished, period)
	workOneLate, workThreeLate := tubeSoakDeadlineCounts(work, period)
	t.Logf("%d Hz: refreshes_done=%d/%d pictures_done=%d/%d elapsed_to_drain=%s", hz, len(finished), count, completedPictures, submittedPictures, end.Sub(start))
	t.Logf("%d Hz: tick_based_would_have_missed_1_period=%d tick_based_later_than_3_periods=%d work_only_would_have_missed_1_period=%d work_only_later_than_3_periods=%d (deadline proxies, not observed display misses)", hz, tickOneLate, tickThreeLate, workOneLate, workThreeLate)
	logTubeSoakQuantiles(t, "tick lateness", lateness)
	logTubeSoakQuantiles(t, "CPU submit wall time (includes driver/lock waits, excludes Finish)", submit)
	logTubeSoakQuantiles(t, "tick to GPU drained", finished)
	logTubeSoakQuantiles(t, "wake to GPU drained (work only)", work)
	t.Logf("GPU busy fraction (wall-time upper estimate; union of submit-to-drain and picture draw-to-ready intervals, includes CPU/waits): %.4f", float64(tubeSoakBusy(active, start, windowEnd))/float64(windowEnd.Sub(start)))
}

const tubeSoakSpin = 200 * time.Microsecond

// Sleep against CLOCK_MONOTONIC's absolute deadline, then spin only the
// final short interval. Unlike a Go timer, the native sleep resumes this
// pinned thread directly. Check EINTR against the same absolute deadline.
// A late tick returns immediately and never shifts the following deadline.
func waitTubeSoakTick(deadlineNS int64) (int64, error) {
	const clockMonotonic, timerAbstime = 1, 1
	sleepNS := deadlineNS - int64(tubeSoakSpin)
	if present.MonotonicNS() < sleepNS {
		ts := syscall.Timespec{Sec: sleepNS / int64(time.Second), Nsec: sleepNS % int64(time.Second)}
		for {
			_, _, errno := syscall.Syscall6(syscall.SYS_CLOCK_NANOSLEEP, clockMonotonic, timerAbstime, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
			if errno == 0 {
				break
			}
			if errno != syscall.EINTR {
				return 0, errno
			}
		}
	}
	for {
		now := present.MonotonicNS()
		if now >= deadlineNS {
			return now, nil
		}
	}
}

func logTubeSoakLoad(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		t.Logf("start loadavg_1m=unavailable logical_cpus=%d err=%v", runtime.NumCPU(), err)
		return
	}
	var load float64
	if _, err := fmt.Sscanf(string(data), "%f", &load); err != nil {
		t.Logf("start loadavg_1m=unavailable logical_cpus=%d err=%v", runtime.NumCPU(), err)
		return
	}
	t.Logf("start loadavg_1m=%.2f logical_cpus=%d", load, runtime.NumCPU())
}

func tubeSoakDeadlineCounts(values []time.Duration, period time.Duration) (one, three int) {
	for _, dt := range values {
		if dt > period {
			one++
		}
		if dt > 3*period {
			three++
		}
	}
	return
}

func logTubeSoakQuantiles(t *testing.T, name string, values []time.Duration) {
	t.Helper()
	slices.Sort(values)
	q := func(p float64) float64 {
		return float64(values[max(0, int(math.Ceil(p*float64(len(values))))-1)]) / float64(time.Millisecond)
	}
	t.Logf("%s ms: median=%.4f p99=%.4f p99.9=%.4f max=%.4f", name, q(.5), q(.99), q(.999), q(1))
}

// Merge overlapping refresh/picture intervals so contention isn't counted
// twice. Clip startup, tail drain and overruns to the intended run window.
func tubeSoakBusy(intervals []tubeSoakInterval, start, end time.Time) time.Duration {
	slices.SortFunc(intervals, func(a, b tubeSoakInterval) int { return a.start.Compare(b.start) })
	cursor, busy := start, time.Duration(0)
	for _, span := range intervals {
		a, b := span.start, span.end
		if a.Before(cursor) {
			a = cursor
		}
		if b.After(end) {
			b = end
		}
		if b.After(a) {
			busy += b.Sub(a)
			cursor = b
		}
	}
	return busy
}

func TestTubeSoakBusyIntervals(t *testing.T) {
	start := time.Now()
	span := func(a, b int) tubeSoakInterval {
		return tubeSoakInterval{start.Add(time.Duration(a) * time.Millisecond), start.Add(time.Duration(b) * time.Millisecond)}
	}
	// Unsorted, overlapping, nested and out-of-window spans must not
	// double-count GPU contention or the startup/final drain.
	intervals := []tubeSoakInterval{span(7, 12), span(2, 5), span(-2, 3), span(3, 4), span(20, 30)}
	if got := tubeSoakBusy(intervals, start, start.Add(10*time.Millisecond)); got != 8*time.Millisecond {
		t.Fatalf("occupied window = %s, want 8ms", got)
	}
	if got := tubeSoakBusy(nil, start, start.Add(time.Second)); got != 0 {
		t.Fatalf("empty intervals occupied %s", got)
	}
}

func TestTubeSoakPacingDeadline(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Exercise both a future absolute sleep and catch-up after an expired
	// deadline. This checks the clock contract, not a bound on wake lateness.
	for _, offset := range []time.Duration{time.Millisecond, -time.Millisecond} {
		deadline := present.MonotonicNS() + int64(offset)
		wake, err := waitTubeSoakTick(deadline)
		if err != nil {
			t.Fatal(err)
		}
		if wake < deadline {
			t.Fatalf("wake %d precedes absolute deadline %d", wake, deadline)
		}
	}
}

func TestTubeSoakDeadlineCounts(t *testing.T) {
	const period = 2 * time.Millisecond
	// Finishing exactly at the deadline is not late. Both the tick-based
	// and work-only series use this same strict threshold calculation.
	values := []time.Duration{0, period, period + 1, 3 * period, 3*period + 1}
	if one, three := tubeSoakDeadlineCounts(values, period); one != 3 || three != 1 {
		t.Fatalf("over 1/3 periods = %d/%d, want 3/1", one, three)
	}
}
