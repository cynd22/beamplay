package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/osd"
	"beamplay/internal/present"
	"math"
	"strings"
	"testing"
	"time"
)

const fakeSlackPeriod = int64(4166667)

// The fake shares the display's feedback slots. It models when a hand-over
// can start, when the next refresh is due, and which refresh the display
// actually uses if the request misses its deadline. All three use virtual
// time so software Vulkan and the host scheduler cannot change the deadline.
type fakeSlackTiming struct {
	deadline, release, latestCall, latestScanout int64
	pressB, armedKey, sawBeam, sawNotice         bool
	sawNoticeHide                                bool
	delayed                                      int
	notice                                       [192]uint32
	// burstAfter > 0 makes the miss counter report 29 unprovoked misses at
	// normal timing, well after a delayed block, once that many hand-overs
	// were delayed. Only the count changes, so the virtual clock stays whole.
	burstAfter  int
	lastHeld    uint64
	burstID     uint64
	extraMissed uint64
	// steadyLead > 0: sawSteady records that a row submitted while the beam
	// was on had exactly this lead (scanout minus present call). Recorded
	// as each row is made, under the display lock: with a one-deep queue a
	// row is consumed almost at once, so sampling the queue from the test
	// goroutine could miss every one (TestNativeRunShortQueue, 2026-11-25).
	steadyLead int64
	sawSteady  bool
}

func (d *fakeSlackTiming) attach(f *fakeDisplay, s *SlackSweep) {
	f.slack = d
	s.waitUntil = func(ns int64) int64 {
		f.mu.Lock()
		defer f.mu.Unlock()
		d.release = ns
		return 0
	}
}

func (d *fakeSlackTiming) submit(f *fakeDisplay) present.Feedback {
	const epoch = int64(1e9)
	call := max(epoch, d.latestCall, d.latestScanout) + 10_000
	if d.release != 0 {
		call = max(call, d.release)
		d.release = 0
		d.delayed++
		d.lastHeld = f.submitted
	}
	d.latestCall = call
	earliest := (call + d.deadline - epoch + fakeSlackPeriod - 1) / fakeSlackPeriod
	f.raster = max(f.raster+1, uint64(earliest))

	fb := present.Feedback{
		PresentID: f.submitted, TimestampNS: epoch + int64(f.raster)*fakeSlackPeriod,
		PresentCallNS: call, RefreshNS: uint32(fakeSlackPeriod),
		HardwareClock: true, VSync: true,
	}
	if d.steadyLead > 0 && f.snapshot.Beam && fb.TimestampNS-fb.PresentCallNS == d.steadyLead {
		d.sawSteady = true
	}
	// Shaped like the real feedback: a compositor window gives hardware
	// presentation timestamps only (no refresh sequence, MSC 0, output not
	// verified); direct display adds the kernel-sampled sequence.
	if f.kms {
		fb.MSC, fb.RecoveredMSC, fb.SequenceSource, fb.OutputVerified = f.raster, f.raster, "kms-sampled", true
	}
	return fb
}

func (d *fakeSlackTiming) observe(f present.Feedback, e *present.Events, timingReady bool) {
	d.latestScanout = f.TimestampNS
	if d.burstAfter > 0 && d.burstID == 0 && d.delayed >= d.burstAfter && f.PresentID == d.lastHeld+16 {
		d.burstID, d.extraMissed = f.PresentID, 29
	}
	// Send B after the ordinary startup beam gate would be qualified.
	if d.pressB && f.PresentID == 320 {
		e.Keys = append(e.Keys, keyEvents('b')...)
		d.armedKey = timingReady
	}
}

func (d *fakeSlackTiming) snapshot(s Snapshot) {
	d.sawBeam = d.sawBeam || s.Beam
	d.sawNotice = d.sawNotice || s.OSDVisible && s.OSD == d.notice
	d.sawNoticeHide = d.sawNoticeHide || d.sawNotice && !s.OSDVisible
}

func TestSlackSweepDefaultRun(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		kms, beam  bool
		deadline   time.Duration
	}{
		{"window", "window", false, true, 4450 * time.Microsecond},
		{"direct", "direct", true, true, 1100 * time.Microsecond},
		{"window beam off", "window", false, false, 4450 * time.Microsecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := present.NewVblankClock(float64(fakeSlackPeriod))
			if err != nil {
				t.Fatal(err)
			}
			f := &fakeDisplay{clock: c, kms: tc.kms}
			s := NewSlackSweep(tc.kms, 3, 0)
			d := &fakeSlackTiming{deadline: int64(tc.deadline)}
			d.attach(f, s)
			origin := time.Now()
			for s.result == nil {
				for len(f.pending) < 3 {
					s.waitBeforeSubmit(f.submitted + 1)
					if err := f.Submit(); err != nil {
						t.Fatal(err)
					}
				}
				e, err := f.PollEvents()
				if err != nil {
					t.Fatal(err)
				}
				elapsed := time.Duration(e.Feedback.TimestampNS - 1e9)
				s.update(&e, true, tc.beam, origin.Add(elapsed))
				// With the beam off the notice waits up to 3 s for B first.
				low, high := 29*time.Second, 31*time.Second
				if !tc.beam {
					low, high = low+3*time.Second, high+3*time.Second
				}
				if s.result != nil && (elapsed < low || elapsed > high) {
					t.Errorf("duration %s, want %s to %s", elapsed, low, high)
				}
			}
			r := s.Result()
			checkSlackDeadline(t, r, tc.mode, tc.beam, tc.deadline, 3500)
			if r.FirstMissMS == nil || r.LargestCleanMS == nil || *r.FirstMissMS <= *r.LargestCleanMS {
				t.Errorf("want the largest clean delay below the first missed one: %s", r.Message)
			}
			if !tc.beam && !strings.Contains(r.Message, "measured with the beam off") {
				t.Errorf("beam-off run not reported plainly: %s", r.Message)
			}
		})
	}
}

func TestNativeRunSlackSweep(t *testing.T) {
	path := mediatest.Clip(t, "slack", 160, 120, "24", 2, "white", 0)
	for _, tc := range []struct {
		mode     string
		kms      bool
		deadline time.Duration
	}{{"window", false, 4450 * time.Microsecond}, {"direct", true, 1100 * time.Microsecond}} {
		t.Run(tc.mode, func(t *testing.T) {
			// Window turns the beam on with the automatic option, direct with B.
			d := &fakeSlackTiming{deadline: int64(tc.deadline), pressB: tc.kms}
			osd.Encode(&d.notice, slackNotice)
			s := NewSlackSweep(tc.kms, 3, 0)
			s.timing = slackSweepTiming{
				notice: 300 * time.Millisecond, duration: 4 * time.Second,
				baseline: 400 * time.Millisecond, block: 32 * time.Millisecond, recovery: 50 * time.Millisecond,
				beamWait: 3 * time.Second, cycles: 1,
			}
			h := startConfiguredFakeRun(t, path, tc.kms, nil, !tc.kms, func(f *fakeDisplay, r *NativeRenderer) {
				d.attach(f, s)
				r.SlackSweep = s
			}, 1e9/float64(fakeSlackPeriod))
			select {
			case err := <-h.result:
				h.result <- err // cleanup owns GPU closure
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(40 * time.Second):
				t.Fatal("sweep did not quit by itself")
			}
			checkSlackDeadline(t, s.Result(), tc.mode, true, tc.deadline, 200)
			if !h.state(func(f *fakeDisplay) bool {
				return f.hidden && f.ended && d.delayed > 0 && d.armedKey == tc.kms && d.sawBeam && d.sawNotice && d.sawNoticeHide
			}) {
				t.Error("expected delayed hand-overs, the beam on through B or auto-beam, a startup notice, and clean shutdown")
			}
		})
	}
}

func checkSlackDeadline(t *testing.T, r *SlackSweepResult, mode string, beam bool, deadline time.Duration, sampleFloor int) {
	t.Helper()
	if r.Mode != mode || r.Beam != beam || r.MinimumLeadMS == nil || r.SlackMS == nil || r.Blocks < slackRepeats {
		t.Fatalf("incomplete sweep: %+v", r)
	}
	wantLead := float64(deadline) / 1e6
	if math.Abs(*r.MinimumLeadMS-wantLead) > r.FineStepMS {
		t.Errorf("lead %.3f ms, deadline %.3f ms, fine step %.3f ms", *r.MinimumLeadMS, wantLead, r.FineStepMS)
	}
	if r.NormalLeadMS < 12 || *r.SlackMS < 7 || r.TotalRefreshes < sampleFloor {
		t.Errorf("unexpected queue depth or inadequate sample: %s (%d total refreshes)", r.Message, r.TotalRefreshes)
	}
	t.Logf("%s; %d blocks and %d refreshes tested overall", r.Message, r.TotalBlocks, r.TotalRefreshes)
}

func TestSlackSweepRejectsWrongRefresh(t *testing.T) {
	s := NewSlackSweep(false, 3, 0)
	s.period, s.c.normalLead, s.blockFrames = fakeSlackPeriod, 3*fakeSlackPeriod, 3
	s.lastNormal = present.Feedback{PresentID: 10, VblankIndex: 20, TimestampNS: 1e9}
	delay := int64(time.Millisecond)
	s.startBlock(delay)
	b := s.active.slackSchedule
	row := func(id uint64, late bool) present.Feedback {
		ns := b.flip(id)
		index := b.anchor.VblankIndex + id - b.anchor.PresentID
		if late {
			ns += fakeSlackPeriod
			index++
		}
		return present.Feedback{
			PresentID: id, VblankIndex: index, TimestampNS: ns,
			PresentCallNS: s.releaseNS(id), HardwareClock: true, VSync: true, OutputVerified: true,
		}
	}
	s.observe(row(b.first+2, true))
	s.observe(row(b.first, false))
	s.observe(row(b.first+1, true))
	x := s.c.results[delay]
	if x.frames != 3 || x.misses != 2 || s.best(1) >= 0 || s.releaseNS(b.end) != 0 || s.steady != 0 {
		t.Fatalf("shifted scanouts were not rejected or failed to recover: %+v", x)
	}
}

// The burst cut-off stays exactly as it is for every miss the sweep did not
// cause: before any block, between blocks at normal timing, and in a run
// without the sweep. Only a delayed block's own misses leave the beam on.
func TestSlackSweepHoldsBurstCutoffOnlyForDelayedBlocks(t *testing.T) {
	full := func(sweep *SlackSweep) *Model {
		m := NewModel(config.Default())
		m.MediaReady, m.BeamAllowed = true, true
		m.slackSweep = sweep
		m.Events(present.Events{Keys: keyEvents('b'), TimingReady: true})
		if !m.Safety.Beam {
			t.Fatal("beam did not turn on")
		}
		return &m
	}
	burst := func(m *Model, id uint64) {
		index := 100 + 2*m.missed
		m.Events(present.Events{TimingReady: true, Presented: true, Missed: m.missed,
			Feedback: present.Feedback{PresentID: id - 1, VblankIndex: index, TimestampNS: 2e9 + int64(id-1)*fakeSlackPeriod}})
		m.Events(present.Events{TimingReady: true, Presented: true, Missed: m.missed + 25,
			Feedback: present.Feedback{PresentID: id, VblankIndex: index + 26, TimestampNS: 2e9 + int64(id)*fakeSlackPeriod}})
	}
	m := full(nil)
	if burst(m, 100); m.Safety.Beam {
		t.Fatal("normal playback kept the beam on through a miss burst")
	}
	s := NewSlackSweep(false, 3, 0)
	s.period, s.c.normalLead, s.blockFrames = fakeSlackPeriod, 3*fakeSlackPeriod, 8
	m = full(s)
	if burst(m, 100); m.Safety.Beam {
		t.Fatal("a sweep at normal timing kept the beam on through a miss burst")
	}
	s.lastNormal = present.Feedback{PresentID: 100, VblankIndex: 100, TimestampNS: 1e9}
	s.beam = true
	s.startBlock(0) // a zero delay is normal timing
	s.endBlock()
	m = full(s)
	if burst(m, 112); m.Safety.Beam {
		t.Fatal("a zero-delay block kept the beam on through a miss burst")
	}
	s.lastNormal = present.Feedback{PresentID: 200, VblankIndex: 200, TimestampNS: 1e9}
	s.startBlock(int64(time.Millisecond))
	b := s.active
	m = full(s)
	burst(m, b.first+1)
	if !m.Safety.Beam || m.Safety.Bursts != 0 || s.burstsSuspended != 1 {
		t.Fatalf("delayed block's own burst: beam=%t bursts=%d held=%d", m.Safety.Beam, m.Safety.Bursts, s.burstsSuspended)
	}
	burst(m, b.end+2*s.queue)
	if m.Safety.Beam {
		t.Fatal("misses after the delayed block's span kept the beam on")
	}
}

func TestSlackSweepMixedFeedbackKeepsOrdinaryMissesInSafety(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		firstID, first, second uint64
		ordinary               uint64
		cut, suspended         int
	}{
		{"ordinary then delayed", 99, 25, 26, 25, 1, 1},
		{"delayed then ordinary", 109, 26, 25, 25, 1, 1},
		{"steady delayed feedback", 99, 25, 0, 25, 1, 0},
		{"delayed burst only", 109, 25, 1, 1, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSlackSweep(false, 3, 0)
			s.measuring, s.ownFirst, s.ownEnd = true, 100, 110
			m := NewModel(config.Default())
			m.slackSweep, m.MediaReady, m.BeamAllowed = s, true, true
			feedback := func(id, index uint64) present.Feedback {
				return present.Feedback{PresentID: id, VblankIndex: index, TimestampNS: 2e9 + int64(index)*fakeSlackPeriod,
					HardwareClock: true, VSync: true}
			}
			e := present.Events{TimingReady: true, Presented: true, Keys: keyEvents('b'), FeedbackCount: 1}
			e.Feedback = feedback(tc.firstID-1, 100)
			e.Feedbacks[0] = e.Feedback
			m.Events(e)
			if !m.Safety.Beam {
				t.Fatal("beam did not turn on")
			}
			e.Keys, e.Missed, e.FeedbackCount = nil, tc.first+tc.second, 2
			e.Feedbacks[0] = feedback(tc.firstID, 101+tc.first)
			e.Feedbacks[1] = feedback(tc.firstID+1, 102+e.Missed)
			e.Feedback = e.Feedbacks[1]
			m.Events(e)
			if s.normalMisses != tc.ordinary || s.normalBursts != tc.cut || s.burstsSuspended != tc.suspended || m.Safety.Beam != (tc.cut == 0) {
				t.Fatalf("mixed batch: ordinary misses=%d, cut-offs=%d, held=%d, beam=%t",
					s.normalMisses, s.normalBursts, s.burstsSuspended, m.Safety.Beam)
			}
		})
	}
}

func TestSlackSweepDepthThreeBurstDuringBaselineWaitsForNextCycle(t *testing.T) {
	s := NewSlackSweep(false, 3, 4*time.Minute)
	s.measuring, s.beamSeen = true, true
	s.c.beamOn = 1
	s.endCycle("")
	s.c.originNS = 1e9
	s.normalMissed(25, true)
	if s.rearm() {
		t.Fatal("normal-timing burst rearmed in the same depth-three baseline")
	}
	s.endCycle("")
	if !s.rearm() {
		t.Fatal("the next cycle did not offer to rearm through the ordinary beam gate")
	}
}

// A longer run repeats the whole search. One unprovoked burst at normal
// timing cuts the beam exactly as in normal playback, is counted apart
// from the provoked misses, and the next cycle turns the beam back on.
func TestNativeRunSlackSweepCycles(t *testing.T) {
	path := mediatest.Clip(t, "slack", 160, 120, "24", 2, "white", 0)
	deadline := 4450 * time.Microsecond
	d := &fakeSlackTiming{deadline: int64(deadline), burstAfter: 40}
	s := NewSlackSweep(false, 3, 0)
	s.timing = slackSweepTiming{
		notice: 300 * time.Millisecond, duration: 6 * time.Second, cycles: 3,
		baseline: 400 * time.Millisecond, block: 32 * time.Millisecond, recovery: 50 * time.Millisecond,
		beamWait: 3 * time.Second,
	}
	h := startConfiguredFakeRun(t, path, false, nil, true, func(f *fakeDisplay, r *NativeRenderer) {
		d.attach(f, s)
		r.SlackSweep = s
	}, 1e9/float64(fakeSlackPeriod))
	select {
	case err := <-h.result:
		h.result <- err
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("sweep did not quit by itself")
	}
	r := s.Result()
	t.Log(r.Message)
	if r.Cycles != 3 || r.CleanCycles != 3 || len(r.PerCycle) != 3 || r.MinimumLeadStats == nil || r.SlackStats == nil {
		t.Fatalf("want three clean cycles: %+v", r)
	}
	if st := r.MinimumLeadStats; !(st.Min <= st.Median && st.Median <= st.Max) || *r.MinimumLeadMS != st.Median {
		t.Errorf("lead stats out of order or not the median: %+v", st)
	}
	blocks := 0
	for _, c := range r.PerCycle {
		if !c.Clean || c.MinimumLeadMS == nil || c.FirstMissMS == nil || *c.FirstMissMS <= *c.LargestCleanMS {
			t.Fatalf("cycle %d incomplete: %+v", c.Cycle, c)
		}
		if math.Abs(*c.MinimumLeadMS-float64(deadline)/1e6) > c.FineStepMS {
			t.Errorf("cycle %d lead %.3f ms, deadline %.3f ms", c.Cycle, *c.MinimumLeadMS, float64(deadline)/1e6)
		}
		blocks += c.Blocks
		if c.Cycle > 1 && c.BeamOffBlocks != 0 {
			t.Errorf("cycle %d measured %d blocks with the beam off after the re-arm", c.Cycle, c.BeamOffBlocks)
		}
	}
	if blocks != r.Blocks {
		t.Errorf("overall blocks %d, per-cycle sum %d", r.Blocks, blocks)
	}
	burst := h.state(func(*fakeDisplay) bool { return d.burstID != 0 })
	if !burst || r.NormalMisses < 29 || r.NormalBursts != 1 || r.BeamRearms != 1 || r.NormalRefreshes == 0 {
		t.Errorf("unprovoked burst: injected=%t normal missed=%d in %d, cut-offs=%d, re-armed=%d",
			burst, r.NormalMisses, r.NormalRefreshes, r.NormalBursts, r.BeamRearms)
	}
	if r.BurstsSuspended != 0 && r.NormalBursts == 0 {
		t.Error("held-back cut-offs replaced the normal one")
	}
}
