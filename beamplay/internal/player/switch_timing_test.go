package player

// Track-switch timing harness. Opt-in: it plays a real file through the
// real picture owner (r.picture: decoder, libplacebo picture pass, subtitle
// switcher, the audio pump and decoders with a null device) on an offscreen
// device, with a stand-in render thread at SCHED_RR (as play's) that
// refreshes at 240 Hz into an offscreen target as the native loop records
// its beam pass (d.Refresh), paced by clock_nanosleep instead of compositor
// feedback. No window, no sound, no compositor: what it measures is the
// player's own side. It switches subtitle and audio tracks and reports, per
// phase, the stand-in's lateness and refresh time, GPU-object lock waits,
// whether the GPU fell a refresh behind, pictures arriving late, the Go
// runtime's scheduling latency and GC pauses, the heap, and bytes read.
//
//	BEAMPLAY_SWITCH_FILE=/path/to/file.mkv \
//	BEAMPLAY_SWITCH_PLAN="base:8 S9 S10 A1 A0 base:5" \
//	BEAMPLAY_SWITCH_COLD=1 \
//	go test ./internal/player -run TestTrackSwitchTiming -v -count=1 -timeout 15m
//
// Plan steps: base:N (N s of plain playback), SN (sub_track N, wait for it
// to show, then 3 s), AN (audio_track N, 4 s), off (sub_track off, 3 s).
// COLD=1 evicts the file from the page cache (POSIX_FADV_DONTNEED: drops
// cached pages, never writes the file) at the start and before every
// switch, as a first play from the HDD is. Other knobs: _START (seconds,
// 134.8), _SUB (launch sub track, -1 none; 8), _LOOK (a shader file layered
// over the default config, e.g. ~/.config/beamplay/shaders/*.toml),
// _SDL_DUMMY=1 (SDL's dummy audio driver instead of the null device),
// _DEBUG=1 (per-second state and every refresh over 3 ms on stderr).

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const switchPeriodNS = int64(1_000_000_000) / 240

type tickRecord struct {
	deadline, wake, end int64 // CLOCK_MONOTONIC ns
	objWait             uint64
	staleNS             int64 // wanted - shown pts
	gpuBehind           bool
}

type switchPhase struct {
	name       string
	start, end int64
	io0, io1   [2]int64 // rchar, read_bytes
	loadMS     int64
}

type histPair struct{ pauses, latencies *metrics.Float64Histogram }

func readHists() histPair {
	s := []metrics.Sample{{Name: "/sched/pauses/total/gc:seconds"}, {Name: "/sched/latencies:seconds"}}
	metrics.Read(s)
	cp := func(h *metrics.Float64Histogram) *metrics.Float64Histogram {
		return &metrics.Float64Histogram{Counts: append([]uint64(nil), h.Counts...), Buckets: append([]float64(nil), h.Buckets...)}
	}
	return histPair{cp(s[0].Value.Float64Histogram()), cp(s[1].Value.Float64Histogram())}
}

func readCounters() (gcCycles, allocBytes uint64) {
	s := []metrics.Sample{{Name: "/gc/cycles/total:gc-cycles"}, {Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64(), s[1].Value.Uint64()
}

// histDiff: count, ~p99 and max (bucket upper bounds) of b - a.
func histDiff(a, b *metrics.Float64Histogram) (n uint64, p99, max float64) {
	counts := make([]uint64, len(b.Counts))
	for i := range counts {
		counts[i] = b.Counts[i] - a.Counts[i]
		n += counts[i]
	}
	if n == 0 {
		return 0, 0, 0
	}
	var acc uint64
	for i, c := range counts {
		acc += c
		if p99 == 0 && float64(acc) >= .99*float64(n) {
			p99 = b.Buckets[i+1]
		}
		if c > 0 {
			max = b.Buckets[i+1]
			if math.IsInf(max, 1) {
				max = b.Buckets[i]
			}
		}
	}
	return
}

func procIO() [2]int64 {
	b, err := os.ReadFile("/proc/self/io")
	var out [2]int64
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		v, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "rchar:":
			out[0] = v
		case "read_bytes:":
			out[1] = v
		}
	}
	return out
}

func evictFile(t *testing.T, path string) {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const fadvDontNeed = 4
	if _, _, e := syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, fadvDontNeed, 0, 0); e != 0 {
		t.Logf("fadvise: %v", e)
	}
}

func sleepUntilMonotonic(ns int64) {
	ts := syscall.Timespec{Sec: ns / 1e9, Nsec: ns % 1e9}
	const clockMonotonic, timerAbstime = 1, 1
	for {
		_, _, e := syscall.Syscall6(syscall.SYS_CLOCK_NANOSLEEP, clockMonotonic, timerAbstime, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
		if e != syscall.EINTR {
			return
		}
	}
}

type nullAudioDevice struct {
	mu           sync.Mutex
	queued       float64 // seconds queued at last update
	at           time.Time
	ratio        float64
	paused       bool
	closed       bool
	channel      int
	startupDelay time.Duration // first Resume only; fake asynchronous backend
	warmed       bool
}

func (d *nullAudioDevice) NeedsStartupWarmup() bool { return d.startupDelay > 0 }

func (d *nullAudioDevice) drain() {
	now := time.Now()
	if !d.paused {
		d.queued = math.Max(0, d.queued-math.Max(0, now.Sub(d.at).Seconds())*d.ratio)
	}
	if !now.Before(d.at) {
		d.at = now
	}
}
func (d *nullAudioDevice) SetSpeed(r float64) error {
	d.mu.Lock()
	d.drain()
	d.ratio = r
	d.mu.Unlock()
	return nil
}
func (d *nullAudioDevice) Resume() error {
	d.mu.Lock()
	d.drain()
	d.paused = false
	if !d.warmed && d.startupDelay > 0 {
		d.at, d.warmed = time.Now().Add(d.startupDelay), true
	}
	d.mu.Unlock()
	return nil
}
func (d *nullAudioDevice) Pause() error {
	d.mu.Lock()
	d.drain()
	d.paused = true
	d.mu.Unlock()
	return nil
}
func (d *nullAudioDevice) Clear() error {
	d.mu.Lock()
	d.drain()
	d.queued = 0
	d.mu.Unlock()
	return nil
}
func (d *nullAudioDevice) Close() { d.closed = true }
func (d *nullAudioDevice) Latency() (audio.Latency, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drain()
	return audio.Latency{QueueSeconds: d.queued, BackendBufferSeconds: .02, Estimated: true}, nil
}
func (d *nullAudioDevice) QueueBlock(b *audio.Block) error {
	d.mu.Lock()
	d.drain()
	d.queued += b.Duration()
	d.mu.Unlock()
	return nil
}

func TestTrackSwitchTiming(t *testing.T) {
	testenv.RequireGPU(t)
	file := os.Getenv("BEAMPLAY_SWITCH_FILE")
	if file == "" {
		t.Skip("BEAMPLAY_SWITCH_FILE not set (opt-in timing harness)")
	}
	if info, err := os.Stat(file); err != nil {
		t.Fatalf("BEAMPLAY_SWITCH_FILE %s: %v; set it to an existing media file", file, err)
	} else if !info.Mode().IsRegular() {
		t.Fatalf("BEAMPLAY_SWITCH_FILE %s is not a regular media file", file)
	}
	plan := strings.Fields(os.Getenv("BEAMPLAY_SWITCH_PLAN"))
	if len(plan) == 0 {
		plan = strings.Fields("base:8 S9 S10 A1 A0 base:5")
	}
	cold := os.Getenv("BEAMPLAY_SWITCH_COLD") == "1"
	startS := 134.8
	if v := os.Getenv("BEAMPLAY_SWITCH_START"); v != "" {
		startS, _ = strconv.ParseFloat(v, 64)
	}
	subTrack := 8
	if v := os.Getenv("BEAMPLAY_SWITCH_SUB"); v != "" {
		subTrack, _ = strconv.Atoi(v)
	}
	realDevice := os.Getenv("BEAMPLAY_SWITCH_SDL_DUMMY") == "1"
	if realDevice {
		os.Setenv("SDL_AUDIO_DRIVER", "dummy")
	}
	if cold {
		evictFile(t, file)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 3840, 2160
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
		p.slots[i].texture.Clear(0, 0, 0, 1)
	}
	target, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		d.Finish()
		target.Close()
		for i := range p.slots {
			p.slots[i].texture.Close()
			if p.slots[i].halo != nil {
				p.slots[i].halo.Close()
			}
		}
	}()
	p.paused.Store(true)
	c := config.Default()
	if lookPath := os.Getenv("BEAMPLAY_SWITCH_LOOK"); lookPath != "" {
		text, err := os.ReadFile(lookPath)
		if err != nil {
			t.Fatal(err)
		}
		if c, err = config.Layer(c, string(text)); err != nil {
			t.Fatal(err)
		}
		for i := range p.slots {
			if p.slots[i].halo, err = d.NewTexture((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample, 16); err != nil {
				t.Fatal(err)
			}
			p.slots[i].halo.Clear(0, 0, 0, 1)
		}
		if err := warmLook(d); err != nil {
			t.Fatal(err)
		}
	}
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	opts := audio.PlaybackOptions{FreeRun: true, Languages: "#0"}
	if !realDevice {
		opts.DeviceFactory = func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
			return &nullAudioDevice{ratio: 1, at: time.Now(), paused: true, channel: f.Channels}, nil
		}
	}
	r := &NativeRenderer{Config: c, Path: file, StartSeconds: startS, Subtitles: subs.Options{HasTrack: subTrack >= 0, Track: subTrack, Disabled: subTrack < 0},
		AudioFactory: func(path string) (Audio, error) { return NewAudioWithOptions(path, opts) }}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 256)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	meta := (<-metadata).meta
	v, err := planVariant(c, meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}
	go func() {
		for s := range status {
			if s.Fatal || strings.HasPrefix(s.Message, "MEDIA") {
				fmt.Fprintf(os.Stderr, "harness: status %q fatal=%t\n", s.Message, s.Fatal)
			}
		}
	}()

	params := gpu.RefreshParameters{FPH: 2.5, Gain: 1, PeakNits: 400, ReferenceNits: 270, AbsolutePQ: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7, Dither: true, Encode: true, Beam: true, SlotNits: 100}
	// Warm the beam pipelines before timing (the native loop does too).
	a, b, cc := p.slots[0].texture, p.slots[1].texture, p.slots[2].texture
	for _, set := range [][3]*gpu.Texture{{a, a, a}, {a, a, b}, {a, b, a}, {a, b, b}, {a, b, cc}} {
		if err := d.Refresh(target, set[0], set[1], set[2], params); err != nil {
			t.Fatal(err)
		}
	}
	d.Finish()
	desc, rtOK := setThreadPriority(2)
	t.Logf("stand-in render thread priority: ok=%t %s", rtOK, desc)
	defer setThreadPriority(0)

	// Heap sampler: peak live heap per phase.
	var phaseIdx atomic.Int32
	var heapPeaks [64]atomic.Uint64
	stopSampler := make(chan struct{})
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		tk := time.NewTicker(2 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stopSampler:
				return
			case <-tk.C:
			}
			metrics.Read(s)
			storeMax(&heapPeaks[phaseIdx.Load()], s[0].Value.Uint64())
		}
	}()
	defer close(stopSampler)

	// Phases, driven from a goroutine while this thread renders.
	var mu sync.Mutex
	var phases []*switchPhase
	type hists struct{ a, b histPair }
	var phaseHists []hists
	var counters [][4]uint64
	begin := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		phases = append(phases, &switchPhase{name: name, start: present.MonotonicNS(), io0: procIO()})
		phaseHists = append(phaseHists, hists{a: readHists()})
		g, a := readCounters()
		counters = append(counters, [4]uint64{g, a})
		phaseIdx.Store(int32(len(phases) - 1))
	}
	finish := func() {
		mu.Lock()
		defer mu.Unlock()
		i := len(phases) - 1
		phases[i].end = present.MonotonicNS()
		phases[i].io1 = procIO()
		phaseHists[i].b = readHists()
		g, a := readCounters()
		counters[i][2], counters[i][3] = g, a
	}
	trackSwitch := func() trackSwitcher {
		h := r.controlAudio.Load()
		if h == nil {
			return nil
		}
		sw, _ := h.player.(trackSwitcher)
		return sw
	}
	var stop atomic.Bool
	go func() {
		defer stop.Store(true)
		// The first 4 s: open, first pictures, audio start.
		begin("startup")
		time.Sleep(4 * time.Second)
		finish()
		for _, step := range plan {
			switch {
			case strings.HasPrefix(step, "base"):
				n := 5
				if _, s, ok := strings.Cut(step, ":"); ok {
					n, _ = strconv.Atoi(s)
				}
				begin(step)
				time.Sleep(time.Duration(n) * time.Second)
				finish()
			case step == "off" || strings.HasPrefix(step, "S"):
				track := -1
				if step != "off" {
					track, _ = strconv.Atoi(step[1:])
				}
				if cold {
					evictFile(t, file)
				}
				begin(step)
				t0 := time.Now()
				if err := r.SwitchSubtitle(track); err != nil {
					t.Errorf("%s: %v", step, err)
				}
				for time.Since(t0) < 60*time.Second && r.SubtitleTrack() != track {
					time.Sleep(time.Millisecond)
				}
				mu.Lock()
				phases[len(phases)-1].loadMS = time.Since(t0).Milliseconds()
				mu.Unlock()
				time.Sleep(3 * time.Second)
				finish()
			case strings.HasPrefix(step, "A"):
				track, _ := strconv.Atoi(step[1:])
				if cold {
					evictFile(t, file)
				}
				sw := trackSwitch()
				begin(step)
				t0 := time.Now()
				if sw == nil {
					t.Errorf("%s: no audio", step)
				} else if err := sw.SwitchTrack(track); err != nil {
					t.Errorf("%s: %v", step, err)
				}
				h := r.controlAudio.Load()
				for time.Since(t0) < 30*time.Second && h != nil && h.player.Status().Track != track {
					time.Sleep(time.Millisecond)
				}
				mu.Lock()
				phases[len(phases)-1].loadMS = time.Since(t0).Milliseconds()
				mu.Unlock()
				time.Sleep(4 * time.Second)
				finish()
			}
		}
	}()

	// The stand-in render thread.
	records := make([]tickRecord, 0, 240*600)
	frameNS := int64(float64(time.Second) / meta.FrameRate.Float64())
	ring := [3]int{0, 0, 0}
	started := false
	var generation uint64 = 1
	p.seekNS.Store(int64(startS * float64(time.Second)))
	p.wanted.Store(int64(startS * float64(time.Second)))
	p.seekGeneration.Store(generation)
	p.paused.Store(false)
	var anchor int64
	var shownPTS int64
	deadline := present.MonotonicNS() + switchPeriodNS
	debug := os.Getenv("BEAMPLAY_SWITCH_DEBUG") != ""
	harnessT0 := deadline
	prevDiag := d.Diagnostics()
	for !stop.Load() {
		sleepUntilMonotonic(deadline)
		wake := present.MonotonicNS()
		var wanted int64
		if started {
			wanted = anchor + (wake - records[0].deadline)
		} else {
			wanted = int64(startS * float64(time.Second))
		}
		p.wanted.Store(wanted)
		var prior [6]uint32
		for i := range prior {
			prior[i] = p.slots[i].state.Load()
		}
		idx := int(p.pending.Load())
		if idx >= 0 && takePicture(false, started, p.slots[idx].generation, generation, p.slots[idx].pts <= wanted) {
			if p.pending.CompareAndSwap(int32(idx), -1) {
				p.slots[idx].state.Store(3)
				ring[2], ring[1], ring[0] = ring[1], ring[0], idx
				shownPTS = p.slots[idx].pts
				if !started {
					started = true
					anchor = shownPTS
					records = records[:0]
				}
			}
		}
		if stale := p.pending.Load(); stale >= 0 && p.slots[stale].generation != generation {
			if p.pending.CompareAndSwap(stale, -1) {
				p.slots[stale].state.Store(3)
			}
		}
		pending := int(p.pending.Load())
		for i, state := range prior {
			if state == 3 && i != ring[0] && i != ring[1] && i != ring[2] && i != pending {
				p.slots[i].state.Store(0)
			}
		}
		p.paused.Store(!started)
		p.nudge()
		if a := p.audio.Load(); a != nil {
			a.player.UpdateClock(audio.Clock{MediaPTS: float64(wanted) / 1e9, PlannedSpeed: 1, Generation: generation, Paused: !started})
		}
		params.TemporalSeed = uint32(len(records))
		// The previous refresh's GPU work still running one refresh later:
		// the GPU (or a queue ahead of ours) fell behind.
		idle, _ := target.PollIdle()
		if err := d.Refresh(target, p.slots[ring[0]].texture, p.slots[ring[1]].texture, p.slots[ring[2]].texture, params); err != nil {
			t.Fatal(err)
		}
		end := present.MonotonicNS()
		diag := d.Diagnostics()
		if debug && end-wake > 3e6 {
			fmt.Fprintf(os.Stderr, "harness: slow refresh t=%.3fs work=%.2fms objwait=%.2fms queuewait+=%.2fms queuemax=%.2fms barrier+=%.2fms started=%t\n",
				float64(wake-harnessT0)/1e9, float64(end-wake)/1e6, float64(diag.LastRefreshObjectWaitNS)/1e6, float64(diag.QueueWaitNS-prevDiag.QueueWaitNS)/1e6, float64(diag.MaxQueueWaitNS)/1e6, float64(diag.VideoBarrierNS-prevDiag.VideoBarrierNS)/1e6, started)
		}
		prevDiag = diag
		records = append(records, tickRecord{deadline: deadline, wake: wake, end: end, objWait: diag.LastRefreshObjectWaitNS, staleNS: wanted - shownPTS, gpuBehind: !idle})
		if len(records) == 1 {
			records[0].deadline = deadline
		}
		deadline += switchPeriodNS
		if now := present.MonotonicNS(); now > deadline {
			// Skip deadlines already passed (a real miss) without busy work.
			deadline += ((now-deadline)/switchPeriodNS + 1) * switchPeriodNS
		}
		if os.Getenv("BEAMPLAY_SWITCH_DEBUG") != "" && len(records)%240 == 0 {
			var st [6]uint32
			for i := range st {
				st[i] = p.slots[i].state.Load()
			}
			fmt.Fprintf(os.Stderr, "harness: started=%t wanted=%d shown=%d pending=%d states=%v gen=%d\n", started, wanted, shownPTS, p.pending.Load(), st, p.slots[max(0, int(p.pending.Load()))].generation)
		}
	}
	setThreadPriority(0)

	// Report.
	t.Logf("file=%s cold=%t start=%.1f frame_rate=%s", file, cold, startS, meta.FrameRate.String())
	t.Logf("%-8s %6s %6s %6s %6s %8s %8s %8s %7s %9s %7s %8s %8s %7s %7s %8s %8s %9s", "phase", "ticks", "late1", "late2", "miss", "maxlate", "maxwork", "objwait", "obj>1ms", "gpubehind", "stale>2", "gcpause", "gcmax", "gcs", "schedP99", "schedmax", "heappeak", "disk_MB")
	for i, ph := range phases {
		var n, late1, late2, miss, stale, obj1, behind int
		var maxLate, maxWork int64
		var maxObj uint64
		var workTimes, wakeTimes []int64 // reporting only, after the timed loop
		for j, rec := range records {
			if rec.deadline < ph.start || rec.deadline >= ph.end {
				continue
			}
			n++
			lat := rec.wake - rec.deadline
			work := rec.end - rec.wake
			workTimes = append(workTimes, work)
			wakeTimes = append(wakeTimes, lat)
			if lat > 1e6 {
				late1++
			}
			if lat > 2e6 {
				late2++
			}
			// A miss: this refresh ended after the next refresh's deadline,
			// or deadlines were skipped before the next one.
			if rec.end > rec.deadline+switchPeriodNS {
				miss++
			}
			if j+1 < len(records) && records[j+1].deadline > rec.deadline+switchPeriodNS {
				miss += int((records[j+1].deadline - rec.deadline - switchPeriodNS) / switchPeriodNS)
			}
			maxLate, maxWork = max(maxLate, lat), max(maxWork, work)
			maxObj = max(maxObj, rec.objWait)
			if rec.gpuBehind {
				behind++
			}
			if rec.objWait > 1e6 {
				obj1++
			}
			if rec.staleNS > 2*frameNS {
				stale++
			}
		}
		gn, _, gmax := histDiff(phaseHists[i].a.pauses, phaseHists[i].b.pauses)
		_, sp99, smax := histDiff(phaseHists[i].a.latencies, phaseHists[i].b.latencies)
		name := ph.name
		if ph.loadMS > 0 {
			name = fmt.Sprintf("%s(%dms)", ph.name, ph.loadMS)
		}
		t.Logf("%-8s %6d %6d %6d %6d %7.2fms %7.2fms %7.2fms %7d %9d %7d %8d %7.2fms %7d %7.2fms %7.2fms %7.1fMB %9.1f",
			name, n, late1, late2, miss, float64(maxLate)/1e6, float64(maxWork)/1e6, float64(maxObj)/1e6, obj1, behind, stale,
			gn, gmax*1e3, counters[i][2]-counters[i][0], sp99*1e3, smax*1e3, float64(heapPeaks[i].Load())/1e6, float64(ph.io1[1]-ph.io0[1])/1e6)
		t.Logf("%-8s alloc=%.1fMB rchar=%.1fMB", "", float64(counters[i][3]-counters[i][1])/1e6, float64(ph.io1[0]-ph.io0[0])/1e6)
		if len(workTimes) > 0 {
			t.Logf("%s cpu_work %s", name, realDistribution(workTimes))
			t.Logf("%s wake_lateness %s", name, realDistribution(wakeTimes))
		}
	}
	// Worst ticks overall, for attribution.
	sort.Slice(records, func(a, b int) bool {
		return records[a].wake-records[a].deadline+records[a].end-records[a].wake > records[b].wake-records[b].deadline+records[b].end-records[b].wake
	})
	for _, rec := range records[:min(8, len(records))] {
		ph := "-"
		for _, x := range phases {
			if rec.deadline >= x.start && rec.deadline < x.end {
				ph = x.name
			}
		}
		t.Logf("worst: phase=%s late=%.2fms work=%.2fms objwait=%.2fms", ph, float64(rec.wake-rec.deadline)/1e6, float64(rec.end-rec.wake)/1e6, float64(rec.objWait)/1e6)
	}
}
