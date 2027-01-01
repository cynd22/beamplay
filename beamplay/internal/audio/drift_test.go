package audio

import (
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"testing"
)

// These numerical simulations call playbackPump.step synchronously with fake
// time and devices; Playback's goroutine, pump and restart tests stay under race.

// jitterDevice is the fake device with the noise real logs show on the
// queue estimate: a 21 ms peak-to-peak sawtooth at the 1024-frame quantum
// (21.33 ms; the 30 s av_sync samples alias it into a 4-sample sawtooth)
// plus ±3 ms of deterministic random noise. The corrector sees the noisy
// estimate; the heard offset is computed from the device's own state.
type jitterDevice struct {
	*modelDevice
	seed  uint64
	clock *float64
}

func (d *jitterDevice) Latency() (Latency, error) {
	l, err := d.modelDevice.Latency()
	d.seed = d.seed*6364136223846793005 + 1442695040888963407
	const quantum = 1024 / 48000.0
	saw := (math.Mod(*d.clock, quantum)/quantum - .5) * .021
	l.QueueSeconds = math.Max(0, l.QueueSeconds+saw+(float64(d.seed>>11)/(1<<53)-.5)*.006)
	return l, err
}

// driftSim drives the production pump in free-run against a fake device
// whose oscillator differs from the video clock by ppm (positive = video
// gains on audio, the sign of av_drift.py). Every step checks the
// rate limit: the requested ratio moves at most a literal 6 ppm per window.
type driftSim struct {
	t                  *testing.T
	pump               playbackPump
	dev                *modelDevice
	devices            int
	ppm, speed, tick   float64
	now, video, offset float64
	gen                uint64
	paused, stale      bool
	lastRel, lastMove  float64
	moves              int
	maxHeard           float64
	nearest            bool
}

func newDriftSim(t *testing.T, ppm float64, on bool) *driftSim {
	s := &driftSim{t: t, ppm: ppm, speed: 1.000992, tick: .01, gen: 1, lastMove: -1e9, nearest: true}
	s.pump = playbackPump{decoder: &modelDecoder{}, queueTarget: .25, freeRun: true, driftOn: on,
		status: PlaybackStatus{HasAudio: true, Paused: true},
		factory: func(DeviceFormat) (PlaybackDevice, error) {
			s.devices++
			s.dev = &modelDevice{backend: .02, drift: -s.ppm * 1e-6, paused: true, rate: 48000, nearest: s.nearest}
			s.lastRel, s.lastMove = 0, -1e9
			return &jitterDevice{modelDevice: s.dev, seed: uint64(s.devices), clock: &s.now}, nil
		}}
	return s
}

// heard is video minus the audio actually leaving the fake device, from its
// own queue and oscillator (not the pump's estimate), minus the offset.
func (s *driftSim) heard() float64 {
	d := s.dev
	return s.video - (d.end - d.queue - d.backend*d.appliedRatio()*(1+d.drift) + s.pump.controller.DeviceOffset)
}

func (s *driftSim) step(reopen bool) {
	s.t.Helper()
	if s.dev != nil {
		s.dev.advance(s.tick)
	}
	s.now += s.tick
	if !s.paused {
		s.video += s.tick * s.speed
	}
	s.pump.status.StaleClock = s.stale
	before := s.dev
	if err := s.pump.step(Clock{MediaPTS: s.video + s.offset, PlannedSpeed: s.speed, Generation: s.gen, Paused: s.paused}, s.tick, reopen); err != nil {
		s.t.Fatal(err)
	}
	if s.dev != before {
		return // a new device starts at the planned speed
	}
	rel := s.dev.ratio/s.speed - 1
	if math.Abs(rel) > driftMax+1e-12 {
		s.t.Fatalf("t=%.2f correction %.3g ppm past the cap", s.now, rel*1e6)
	}
	if rel != s.lastRel {
		if math.Abs(rel-s.lastRel) > 6e-6+1e-12 || s.now-s.lastMove < driftWindow-1e-6 {
			s.t.Fatalf("t=%.2f ratio moved %.3g ppm %.2f s after the last move", s.now, (rel-s.lastRel)*1e6, s.now-s.lastMove)
		}
		s.lastRel, s.lastMove = rel, s.now
		s.moves++
	}
	if !s.paused && !s.stale {
		s.maxHeard = math.Max(s.maxHeard, math.Abs(s.heard()))
	}
}

func (s *driftSim) run(seconds float64) {
	s.t.Helper()
	for end := s.now + seconds; s.now < end-s.tick/2; {
		s.step(false)
	}
}

func (s *driftSim) ppmNow() float64 { return s.pump.drift.Correction * 1e6 }

// Two simulated hours at ±30 and ±100 ppm (and 0): the heard offset stays
// bounded, ends near where the baseline was taken, is never worse than
// free-run at any minute, and the ratio never moves faster than 6 ppm per
// 30 s.
func TestDriftCorrectionTwoHours(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	for _, ppm := range []float64{0, 30, -30, 100, -100} {
		t.Run(fmt.Sprintf("%+gppm", ppm), func(t *testing.T) {
			on, free := newDriftSim(t, ppm, true), newDriftSim(t, ppm, false)
			defer on.pump.close()
			defer free.pump.close()
			for minute := 1; minute <= 120; minute++ {
				on.run(60)
				free.run(60)
				if math.Abs(on.heard()) > math.Abs(free.heard())+.002 {
					t.Fatalf("minute %d: corrected %.1f ms worse than free-run %.1f ms", minute, on.heard()*1e3, free.heard()*1e3)
				}
			}
			// The baseline is taken after settle + one window, so the drift
			// of those first seconds stays (as it would in free-run).
			early := math.Abs((free.dev.appliedRatio()*(1+free.dev.drift) - free.speed)) * (driftSettle + driftWindow)
			bound := map[float64]float64{0: .002, 30: .010, 100: .035}[math.Abs(ppm)]
			if on.maxHeard > bound || math.Abs(on.heard()) > early+.0015 {
				t.Fatalf("heard offset max %.1f ms (bound %.0f), final %.1f ms (bound %.1f)", on.maxHeard*1e3, bound*1e3, on.heard()*1e3, (early+.0015)*1e3)
			}
			if math.Abs(on.ppmNow()-ppm) > 12 {
				t.Fatalf("learned %.1f ppm, want %g within one half-Hz bin", on.ppmNow(), ppm)
			}
			if free.moves != 0 || on.pump.drift.Jumps != 0 {
				t.Fatalf("free-run moved its ratio %d times; jumps %d", free.moves, on.pump.drift.Jumps)
			}
			t.Logf("2 h at %+g ppm: corrected max %.1f ms final %.2f ms, learned %.1f ppm in %d moves; free-run final %.1f ms",
				ppm, on.maxHeard*1e3, on.heard()*1e3, on.ppmNow(), on.moves, free.heard()*1e3)
		})
	}
}

// Nothing is corrected in the first settle + baseline window after start.
func TestDriftCorrectionQuietAtStartup(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	s := newDriftSim(t, 100, true)
	defer s.pump.close()
	s.run(driftSettle + driftWindow - 1)
	if s.moves != 0 || s.dev.ratio != s.speed {
		t.Fatalf("moved %d times before a baseline: ratio %g", s.moves, s.dev.ratio)
	}
}

// learned runs s for an hour. Whole-Hz dithering lets the requested
// correction vary within a half-Hz bin (~10.4 ppm at 48 kHz), plus noise.
func learned(t *testing.T, ppm float64) *driftSim {
	s := newDriftSim(t, ppm, true)
	s.run(3600)
	if math.Abs(s.ppmNow()-ppm) > 12 {
		t.Fatalf("after 1 h learned %.1f ppm, want %g", s.ppmNow(), ppm)
	}
	return s
}

// noBurst checks the correction after a disturbance stays where the learned
// rate is: the disturbance must not be corrected. moved is how far it may
// go in the given time (the rate limit already holds per step).
func noBurst(t *testing.T, s *driftSim, want, moved float64) {
	t.Helper()
	if got := s.ppmNow(); math.Abs(got-want) > moved {
		t.Fatalf("correction %.1f ppm after the disturbance, want %.0f ± %.0f", got, want, moved)
	}
}

func TestDriftCorrectionIgnoresSeekPauseTrackAndOffset(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	for _, name := range []string{"seek", "pause", "track", "offset"} {
		t.Run(name, func(t *testing.T) {
			s := learned(t, 30)
			defer s.pump.close()
			moves, kept := s.moves, s.ppmNow()
			switch name {
			case "seek": // a seek 40 minutes ahead
				s.video += 2400
				s.gen++
			case "pause":
				s.paused = true
				s.run(60)
				s.paused = false
			case "track":
				s.pump.switchDecoder(&modelDecoder{}, 1)
			case "offset": // a -/= nudge re-anchors
				s.pump.controller.DeviceOffset = .15
			}
			s.run(driftSettle + driftWindow - 1)
			if s.moves != moves {
				t.Fatalf("%d ratio moves inside the settle and baseline windows", s.moves-moves)
			}
			if math.Abs(s.dev.ratio/s.speed-1-s.pump.drift.Correction) > 1e-12 || s.ppmNow() != kept {
				t.Fatalf("learned rate lost: %.1f ppm", s.ppmNow())
			}
			s.run(1800)
			noBurst(t, s, 30, 12)
			if s.pump.drift.Jumps != 0 || math.Abs(s.heard()) > .003 {
				t.Fatalf("jumps %d, heard %.1f ms", s.pump.drift.Jumps, s.heard()*1e3)
			}
		})
	}
}

// A stale video clock that is extrapolated wrongly, then comes back stepped
// by 50 ms (the render loop lost time), and an audio-owner stall that
// underruns the device: neither is drift, so neither moves the correction
// beyond the learned rate.
func TestDriftCorrectionIgnoresStaleClockAndUnderrun(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	t.Run("stale", func(t *testing.T) {
		s := learned(t, 30)
		defer s.pump.close()
		jumps := s.pump.drift.Jumps
		s.stale, s.offset = true, .2
		s.run(5)
		s.stale, s.offset = false, .05
		s.run(1800)
		noBurst(t, s, 30, 12)
		if s.pump.drift.Jumps != jumps+1 || math.Abs(s.pump.drift.Error) > .003 {
			t.Fatalf("jumps %d (want %d), error %.1f ms", s.pump.drift.Jumps, jumps+1, s.pump.drift.Error*1e3)
		}
	})
	t.Run("underrun", func(t *testing.T) {
		s := learned(t, 30)
		defer s.pump.close()
		// 400 ms without an owner tick: the 250 ms queue runs dry.
		s.dev.advance(.4)
		s.video += .4 * s.speed
		s.now += .4
		s.pump.status.StaleClock = false
		if err := s.pump.step(Clock{MediaPTS: s.video, PlannedSpeed: s.speed, Generation: s.gen}, .41, false); err != nil {
			t.Fatal(err)
		}
		s.run(1800)
		noBurst(t, s, 30, 12)
		if s.pump.status.Restarts < 2 || math.Abs(s.pump.drift.Error) > .003 {
			t.Fatalf("underrun step not absorbed: jumps %d error %.1f ms", s.pump.drift.Jumps, s.pump.drift.Error*1e3)
		}
	})
}

// A device change starts over at the planned speed (the stream is new and
// its queue empty, so there is nothing continuous to modulate) and learns
// the new device's rate, here of the opposite sign.
func TestDriftCorrectionDeviceChangeRelearns(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	s := learned(t, 30)
	defer s.pump.close()
	s.ppm = -30
	s.step(true)
	if s.devices != 2 || s.dev.ratio != s.speed || s.pump.drift.Correction != 0 {
		t.Fatalf("device change kept the old rate: ratio %g correction %g", s.dev.ratio, s.pump.drift.Correction)
	}
	s.run(driftSettle + driftWindow - 1)
	if s.moves != 0 && s.lastMove > s.now-driftSettle-driftWindow {
		t.Fatal("moved before the new device's baseline")
	}
	s.run(3600)
	if math.Abs(s.ppmNow()+30) > 12 {
		t.Fatalf("new device learned %.1f ppm, want -30", s.ppmNow())
	}
}

// Off, free-run keeps the bare planned speed (the old behaviour).
func TestDriftCorrectionOffKeepsPlannedSpeed(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	s := newDriftSim(t, 100, false)
	defer s.pump.close()
	s.run(600)
	if s.moves != 0 || s.dev.ratio != s.speed || s.pump.status.RateCorrection != 0 {
		t.Fatalf("ratio %g with correction off", s.dev.ratio)
	}
}

// Four ablations isolate whole-Hz rounding from device-clock drift. Both
// legacy and fixed devices consume at SDL's quantized rate, not the request.
func TestDriftRoundingTwoHours(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	for _, ppm := range []float64{0, 30, -30, 100, -100} {
		for _, nearest := range []bool{false, true} {
			for _, correction := range []bool{false, true} {
				t.Run(fmt.Sprintf("%+gppm/nearest=%t/corrector=%t", ppm, nearest, correction), func(t *testing.T) {
					s := newDriftSim(t, ppm, correction)
					s.nearest = nearest
					defer s.pump.close()
					s.run(7200)
					t.Logf("max %.3f ms final %+.3f ms learned %+.3f ppm moves %d", s.maxHeard*1e3, s.heard()*1e3, s.ppmNow(), s.moves)
					if correction && (s.maxHeard > .045 || math.Abs(s.heard()) > .010 || s.pump.drift.Jumps != 0) {
						t.Fatal("quantized correction failed to bound drift")
					}
					if !correction && s.moves != 0 {
						t.Fatal("disabled corrector changed rate")
					}
				})
			}
		}
	}
}

// Unity speed previously switched from the resampler bypass to a whole Hz
// below unity for any negative correction. Nearest rounding is symmetric.
func TestDriftCorrectionUnitySpeed(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	testenv.SkipNumericRace(t)
	for _, ppm := range []float64{0, 30, -30} {
		t.Run(fmt.Sprintf("%+gppm", ppm), func(t *testing.T) {
			s := newDriftSim(t, ppm, true)
			s.speed = 1
			defer s.pump.close()
			s.run(7200)
			if s.maxHeard > .012 || math.Abs(s.heard()) > .004 {
				t.Fatalf("unity: max %.3f ms final %.3f ms", s.maxHeard*1e3, s.heard()*1e3)
			}
		})
	}
}
