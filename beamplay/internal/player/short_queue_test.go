package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// Use the same slot-driven virtual display as the renderer tests. Qualify
// hardware timing, check the next target against the independently scheduled
// scanout, then make the normal deadline impossible while the beam is on.
func TestShortQueueTargetAndMisses(t *testing.T) {
	for _, depth := range []int{1, 2, 3} {
		for _, kms := range []bool{false, true} {
			t.Run(fmt.Sprintf("depth%d/direct%t", depth, kms), func(t *testing.T) {
				clock, err := present.NewVblankClock(float64(fakeSlackPeriod))
				if err != nil {
					t.Fatal(err)
				}
				d := &fakeSlackTiming{deadline: 800_000}
				f := &fakeDisplay{queue: depth, kms: kms, clock: clock, slack: d}
				c := config.Default()
				c.PresentQueue = depth
				m := NewModel(c)
				m.MediaReady, m.BeamAllowed = true, true
				var lastTarget uint64
				var checked int
				for f.submitted < 500 {
					for len(f.pending) < f.capacity() {
						s := m.state()
						target := FrameTarget(&s, f.submitted, lastTarget)
						if err := f.Submit(); err != nil {
							t.Fatal(err)
						}
						if s.Beam && d.deadline == 800_000 {
							row := f.pending[len(f.pending)-1]
							lead := row.TimestampNS - row.PresentCallNS
							if target != f.raster || lead != int64(depth)*fakeSlackPeriod-10_000 {
								t.Fatalf("present %d targets %d, landed on %d, hand-over lead %.3f ms", row.PresentID, target, f.raster, float64(lead)/1e6)
							}
							checked++
						}
						lastTarget = target
					}
					e, err := f.PollEvents()
					if err != nil {
						t.Fatal(err)
					}
					if e.Feedback.PresentID == 320 {
						e.Keys = keyEvents('b')
					}
					m.Events(e)
					if e.Feedback.PresentID == 360 {
						if checked == 0 || e.Missed != 0 || !m.state().Beam {
							t.Fatalf("steady timing: checked %d targets, missed %d, beam %t", checked, e.Missed, m.state().Beam)
						}
						if depth < 3 && !strings.Contains(m.osdText(m.state()), fmt.Sprintf("QUEUE %d", depth)) {
							t.Fatal("on-screen timing missing short queue depth")
						}
						d.deadline = int64(depth)*fakeSlackPeriod + 100_000
					}
				}
				if m.missed == 0 || m.missed != clock.Missed() || m.state().Beam || m.Safety.Bursts == 0 {
					t.Fatalf("late hand-overs: model missed %d, clock %d, beam %t, bursts %d", m.missed, clock.Missed(), m.state().Beam, m.Safety.Bursts)
				}
			})
		}
	}
}

func TestShortQueueFourMinuteSweep(t *testing.T) {
	testenv.SkipNumericRace(t) // four virtual minutes with a single owner
	for _, depth := range []int{1, 2} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			const deadline = 800_000
			clock, err := present.NewVblankClock(float64(fakeSlackPeriod))
			if err != nil {
				t.Fatal(err)
			}
			f := &fakeDisplay{queue: depth, kms: true, clock: clock}
			s := NewSlackSweep(true, depth, 4*time.Minute)
			d := &fakeSlackTiming{deadline: deadline}
			d.attach(f, s)
			start := time.Now()
			for s.result == nil {
				for len(f.pending) < f.capacity() {
					s.waitBeforeSubmit(f.submitted + 1)
					if err := f.Submit(); err != nil {
						t.Fatal(err)
					}
				}
				e, err := f.PollEvents()
				if err != nil {
					t.Fatal(err)
				}
				s.update(&e, true, true, start.Add(time.Duration(e.Feedback.TimestampNS-1e9)))
			}
			r := s.Result()
			want := float64(int64(depth)*fakeSlackPeriod-10_000) / 1e6
			if r.QueueDepth != uint64(depth) || r.CleanCycles != s.timing.cycles || !r.Beam ||
				math.Abs(r.NormalLeadMS-want) > .001 || r.MinimumLeadMS == nil || math.Abs(*r.MinimumLeadMS-.8) > r.FineStepMS {
				t.Fatalf("queue %d cycles %d/%d: %s", r.QueueDepth, r.CleanCycles, r.Cycles, r.Message)
			}
			t.Log(r.Message)
		})
	}
}

func TestNativeRunShortQueue(t *testing.T) {
	path := mediatest.Clip(t, "short-queue", 160, 120, "24", 2, "white", 0)
	for _, depth := range []int{1, 2} {
		for _, kms := range []bool{false, true} {
			t.Run(fmt.Sprintf("depth%d/direct%t", depth, kms), func(t *testing.T) {
				d := &fakeSlackTiming{deadline: 800_000, steadyLead: int64(depth)*fakeSlackPeriod - 10_000}
				h := startConfiguredFakeRun(t, path, kms, nil, true, func(f *fakeDisplay, r *NativeRenderer) {
					r.Config.PresentQueue = depth
					f.slack = d
				}, 1e9/float64(fakeSlackPeriod))
				h.until("beam on with steady short queue", func() bool {
					return h.state(func(*fakeDisplay) bool { return d.sawSteady })
				})
				h.edit(func(*fakeDisplay) { d.deadline = int64(depth)*fakeSlackPeriod + 100_000 })
				h.until("ordinary deadline misses withdraw beam", func() bool {
					return h.state(func(f *fakeDisplay) bool { return !f.snapshot.Beam && f.clock.Missed() >= 25 })
				})
				h.quit("")
			})
		}
	}
}

func TestShortQueueSweepWithoutSteadyBaseline(t *testing.T) {
	testenv.SkipNumericRace(t) // four virtual minutes with a single owner
	clock, err := present.NewVblankClock(float64(fakeSlackPeriod))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDisplay{queue: 1, clock: clock}
	s := NewSlackSweep(false, 1, 4*time.Minute)
	d := &fakeSlackTiming{deadline: 5_800_000}
	d.attach(f, s)
	m := NewModel(config.Default())
	m.slackSweep = s
	start := time.Now()
	for s.result == nil {
		if err := f.Submit(); err != nil {
			t.Fatal(err)
		}
		e, err := f.PollEvents()
		if err != nil {
			t.Fatal(err)
		}
		m.Events(e)
		s.update(&e, true, false, start.Add(time.Duration(e.Feedback.TimestampNS-1e9)))
	}
	r := s.Result()
	if r.Cycles != s.timing.cycles || r.NormalMisses == 0 || r.MinimumLeadMS != nil ||
		r.TotalBlocks != 0 || !strings.Contains(r.Reason, "steady presentation") {
		t.Fatalf("short queue that misses without a delay: %s", r.Message)
	}
}

func TestShortQueueBurstDuringBaselineWaitsForNextCycle(t *testing.T) {
	s := NewSlackSweep(false, 1, 4*time.Minute)
	s.measuring, s.beamSeen = true, true
	s.c.originNS = 1e9
	s.normalMissed(25, true)
	if s.rearm() {
		t.Fatal("normal-timing burst rearmed in the same baseline")
	}
	s.endCycle("no steady baseline")
	if !s.rearm() {
		t.Fatal("next cycle did not offer rearm through the beam gate")
	}
	s.rearmedBeam()
	s.c.originNS = 2e9
	s.normalMissed(25, true)
	if s.rearm() {
		t.Fatal("a second burst did not hold the beam off")
	}
}

// Let the normal player arm the beam, run the measuring blocks and quit.
// The virtual clock supplies the deadline. The render and input threads
// must agree on the present ID where a delayed block starts.
func TestNativeRunShortQueueSweep(t *testing.T) {
	path := mediatest.Clip(t, "short-sweep", 160, 120, "24", 2, "white", 0)
	for _, tc := range []struct {
		name     string
		kms      bool
		depth    int
		deadline int64
	}{
		{"direct", true, 1, 800_000},
		{"window", false, 2, 5_800_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSlackSweep(tc.kms, tc.depth, 0)
			s.timing = slackSweepTiming{notice: 100 * time.Millisecond, beamWait: 5 * time.Second,
				duration: 4 * time.Second, baseline: 300 * time.Millisecond,
				block: 32 * time.Millisecond, recovery: 50 * time.Millisecond, cycles: 1}
			d := &fakeSlackTiming{deadline: tc.deadline}
			h := startConfiguredFakeRun(t, path, tc.kms, nil, true, func(f *fakeDisplay, r *NativeRenderer) {
				r.Config.PresentQueue, r.SlackSweep = tc.depth, s
				d.attach(f, s)
			}, 1e9/float64(fakeSlackPeriod))
			select {
			case err := <-h.result:
				h.result <- err // cleanup owns GPU closure
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(40 * time.Second):
				t.Fatal("short queue sweep did not quit")
			}
			r := s.Result()
			wantLead := float64(int64(tc.depth)*fakeSlackPeriod-10_000) / 1e6
			if !r.Beam || r.CleanCycles != 1 || math.Abs(r.NormalLeadMS-wantLead) > .001 ||
				r.MinimumLeadMS == nil || math.Abs(*r.MinimumLeadMS-float64(tc.deadline)/1e6) > r.FineStepMS ||
				r.FirstMissMS == nil || r.NormalMisses != 0 {
				t.Fatal(r.Message)
			}
		})
	}
}
