package audio

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

// segDevice records queued blocks as (pts, frames) segments and consumes them
// in order, so the PTS of the sample actually leaving the queue is known even
// when blocks are not contiguous in time.
type segDevice struct {
	modelDevice
	segs     []struct{ pts, dur float64 }
	clears   int
	onResume func()
}

func (d *segDevice) Resume() error {
	if d.onResume != nil {
		d.onResume()
	}
	return d.modelDevice.Resume()
}

func (d *segDevice) QueueBlock(b *Block) error {
	d.segs = append(d.segs, struct{ pts, dur float64 }{b.PTS, b.Duration()})
	return d.modelDevice.QueueBlock(b)
}
func (d *segDevice) Clear() error { d.segs = nil; d.clears++; return d.modelDevice.Clear() }
func (d *segDevice) consume(seconds float64) {
	if d.paused {
		return
	}
	d.modelDevice.advance(seconds)
	seconds *= d.appliedRatio() * (1 + d.drift)
	for seconds > 1e-12 && len(d.segs) > 0 {
		s := &d.segs[0]
		take := math.Min(seconds, s.dur)
		s.pts += take
		s.dur -= take
		seconds -= take
		if s.dur <= 1e-12 {
			d.segs = d.segs[1:]
		}
	}
}

// front is the PTS of the next sample SDL hands the backend.
func (d *segDevice) front() (float64, bool) {
	if len(d.segs) == 0 {
		return 0, false
	}
	return d.segs[0].pts, true
}

type gapDecoder struct {
	modelDecoder
	gapAt, gap float64
}

func (d *gapDecoder) Seek(s float64) error {
	return d.modelDecoder.Seek(s)
}
func (d *gapDecoder) Next() (*Block, error) {
	b, err := d.modelDecoder.Next()
	if err != nil {
		return b, err
	}
	if b.PTS >= d.gapAt && d.gap > 0 {
		b.PTS += d.gap // every block after gapAt carries a later timestamp
	}
	return b, nil
}

// Holding Left: a new seek generation every 30 ms for 2 s, each with
// 1 s of decoder preroll and 20 ms of seek work, then release.
func TestSeekOffsetHoldLeft(t *testing.T) {
	wall := 0.0
	gen := uint64(1)
	base := 2000.0
	dec := &seekWorkDecoder{wall: &wall, preroll: 1, seekWork: .02}
	dev := &segDevice{modelDevice: modelDevice{backend: .02, paused: true}}
	clock := func() Clock { return Clock{MediaPTS: base + wall, PlannedSpeed: 1, Generation: gen} }
	pump := playbackPump{decoder: dec, freeRun: true, queueTarget: .25,
		status:   PlaybackStatus{HasAudio: true, Paused: true},
		factory:  func(DeviceFormat) (PlaybackDevice, error) { return dev, nil },
		clockNow: func() (Clock, bool) { return clock(), true },
		timeNow:  func() time.Time { return time.Unix(0, int64(wall*1e9)) },
	}
	defer pump.close()
	maxHeld := 0.0
	resumesDuringHold := 0
	for wall < 2 {
		if wall >= float64(gen-1)*.03 {
			gen++
			base -= 10
		}
		r0 := dev.resumes
		if err := pump.step(clock(), .01, false); err != nil {
			t.Fatal(err)
		}
		resumesDuringHold += dev.resumes - r0
		if pump.restart != nil {
			held := 0.0
			for _, b := range pump.restart.blocks {
				held += b.Duration()
			}
			maxHeld = math.Max(maxHeld, held)
		}
		dev.consume(.01)
		wall += .01
	}
	ticks := 0
	for ; ticks < 200 && pump.status.Paused; ticks++ {
		if err := pump.step(clock(), .01, false); err != nil {
			t.Fatal(err)
		}
		if pump.status.Paused {
			dev.consume(.01)
			wall += .01
		}
	}
	f, present := dev.front()
	t.Logf("held max %.0f ms, resumes during hold %d, resume after release in %d ticks, front-vs-clock %.2f ms, seeks %d",
		maxHeld*1000, resumesDuringHold, ticks, (f-(clock().MediaPTS+.02))*1000, dec.seeks)
	if !present || ticks > 15 || resumesDuringHold != 0 || pump.status.Paused || math.Abs(f-(clock().MediaPTS+.02)) > .005 {
		t.Fatalf("not aligned after release: %+v", pump.status)
	}
	if maxHeld > .25+2*1024.0/48000 {
		t.Fatalf("held PCM %g s exceeds queue target + 2 blocks", maxHeld)
	}
}

// Clock reads jitter by +-j between calls (render thread wake jitter against
// its MSC target). Does the 5 ms commit gate still converge?
func TestSeekOffsetClockJitterAtCommit(t *testing.T) {
	for _, j := range []float64{0, .002, .003, .005} {
		rng := rand.New(rand.NewSource(1))
		wall := 0.0
		gen := uint64(1)
		dec := &seekWorkDecoder{wall: &wall}
		dev := &segDevice{modelDevice: modelDevice{backend: .02, paused: true}}
		var lastRead, commitPTS float64
		clock := func() Clock {
			lastRead = 100 + wall + (rng.Float64()*2-1)*j
			return Clock{MediaPTS: lastRead, PlannedSpeed: 1, Generation: gen}
		}
		dev.onResume = func() { commitPTS = lastRead }
		pump := playbackPump{decoder: dec, freeRun: true, queueTarget: .25,
			status:   PlaybackStatus{HasAudio: true, Paused: true},
			factory:  func(DeviceFormat) (PlaybackDevice, error) { return dev, nil },
			clockNow: func() (Clock, bool) { return clock(), true },
			timeNow:  func() time.Time { return time.Unix(0, int64(wall*1e9)) },
		}
		defer pump.close()
		total, maxTicks := 0, 0
		for trial := 0; trial < 50; trial++ {
			gen++
			ticks := 0
			for ; ticks < 500; ticks++ {
				r := pump.status.Restarts
				if err := pump.step(clock(), .01, false); err != nil {
					t.Fatal(err)
				}
				if pump.status.Restarts != r {
					front, ok := dev.front()
					// The final cancellation check reads the noisy clock again;
					// status can differ by up to 2*j from the commit check.
					if !ok || math.Abs(front-(commitPTS+.02)) > .005 || math.Abs(front-(100+wall+.02)) > .005+j || math.Abs(pump.status.AVOffsetSeconds) > .005+2*j {
						t.Fatalf("jitter %g: front %g wall %g status %+v", j, front, wall, pump.status)
					}
					break
				}
				dev.consume(.01)
				wall += .01
			}
			if ticks == 500 {
				t.Fatalf("jitter %g: restart never committed", j)
			}
			total += ticks
			maxTicks = max(maxTicks, ticks)
		}
		t.Logf("jitter +-%.0f ms: mean extra ticks %.2f, max %d, clears %d", j*1000, float64(total)/50, maxTicks, dev.clears)
		if float64(total)/50 > 8 || maxTicks > 20 {
			t.Fatalf("jitter %g: too many extra ticks: total %d, max %d", j, total, maxTicks)
		}
	}
}

// The timestamp spacing grows faster than the sample count throughout every
// preparation window, so no amount of trimming can satisfy the commit check.
type brokenTimestampDecoder struct {
	modelDecoder
	blocks      int
	gapPerBlock float64
}

func (d *brokenTimestampDecoder) Seek(s float64) error {
	d.blocks = 0
	return d.modelDecoder.Seek(s)
}
func (d *brokenTimestampDecoder) Next() (*Block, error) {
	b, err := d.modelDecoder.Next()
	if err == nil {
		b.PTS += float64(d.blocks) * d.gapPerBlock
		d.blocks++
	}
	return b, err
}

func TestSeekOffsetBrokenTimestampsBoundRetries(t *testing.T) {
	f := newRestartFixture(t)
	dev := &segDevice{modelDevice: *f.device}
	f.device = &dev.modelDevice
	dec := &brokenTimestampDecoder{gapPerBlock: .002}
	f.pump.decoder, f.pump.queueTarget = dec, .25
	f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
	// Cancel after three failed checks: the next restart gets its own budget.
	for i := 1; i <= 3; i++ {
		f.step(t)
		if f.pump.restart == nil || f.pump.restart.failedChecks != i || f.pump.status.QueuedFrames != 0 || len(f.logs) != 0 {
			t.Fatalf("failed attempt %d: restart %+v status %+v logs %+v", i, f.pump.restart, f.pump.status, f.logs)
		}
		f.advance()
	}
	f.generation++
	started := f.wall
	for i := 1; i <= 10; i++ {
		f.step(t)
		if i < 10 {
			if f.pump.restart == nil || f.pump.restart.failedChecks != i || f.pump.status.QueuedFrames != 0 || dev.resumes != 0 {
				t.Fatalf("new restart attempt %d: restart %+v status %+v", i, f.pump.restart, f.pump.status)
			}
			f.advance()
		}
	}
	if !f.pump.status.Ready || f.pump.status.Paused || dev.resumes != 1 || len(f.logs) != 1 || f.logs[0].aligned || math.Abs(f.logs[0].offset) <= .005 {
		t.Fatalf("expected logged unaligned fallback: status %+v logs %+v", f.pump.status, f.logs)
	}
	// Only the final queue contributes to QueuedFrames, not the cleared copies.
	wantFrames := uint64(math.Round(dev.queue * 48000))
	if f.pump.status.QueuedFrames != wantFrames || f.wall-started > .1 {
		t.Fatalf("frames %d want %d; retry work %g s", f.pump.status.QueuedFrames, wantFrames, f.wall-started)
	}
	t.Logf("fallback after ten failed checks, %.0f ms, offset %.3f ms; counted %d committed frames", (f.wall-started)*1000, f.logs[0].offset*1000, wantFrames)
	// A new, well-timestamped restart logs aligned=true again.
	dec.gapPerBlock = 0
	f.generation++
	for i := 0; i < 10 && f.pump.status.Restarts < 2; i++ {
		f.step(t)
		if f.pump.status.Restarts < 2 {
			f.advance()
		}
	}
	if len(f.logs) != 2 || !f.logs[1].aligned {
		t.Fatalf("healthy restart logs %+v", f.logs)
	}
}

func TestSeekOffsetProductionQueue(t *testing.T) {
	for _, speed := range []float64{1, 1.001} {
		for _, target := range []float64{90, 100, 110} {
			t.Run(fmt.Sprintf("speed%g_target%g", speed, target), func(t *testing.T) {
				f := newRestartFixture(t)
				dev := &segDevice{modelDevice: *f.device}
				f.device = &dev.modelDevice
				f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
				f.pump.queueTarget, f.speed = .25, speed
				f.decoder.preroll, f.decoder.seekWork, f.decoder.nextWork = 1, .02, .001
				for _, base := range []float64{100, target} {
					f.base = base
					f.decoder.nextWork = .001
					f.generation++
					before := f.pump.status.Restarts
					for ticks := 0; ticks < 100 && f.pump.status.Restarts == before; ticks++ {
						f.step(t)
						if f.pump.status.Restarts == before {
							f.advance()
						}
					}
					front, ok := dev.front()
					want := f.clock().MediaPTS + dev.backend*speed
					if !ok || !f.pump.status.Ready || math.Abs(front-want) > .005 || len(f.logs) == 0 || !f.logs[len(f.logs)-1].aligned {
						t.Fatalf("front %g want %g status %+v logs %+v", front, want, f.pump.status, f.logs)
					}
					f.decoder.nextWork = 0
					for range 100 {
						dev.consume(.01)
						f.wall += .01
						f.step(t)
						front, ok := dev.front()
						if !ok || math.Abs(front-(f.clock().MediaPTS+dev.backend*speed)) > .005 {
							t.Fatalf("consumed front %g at clock %+v", front, f.clock())
						}
					}
				}
			})
		}
	}
}

// A finite timestamp gap can pass through the prepared queue. The segment
// device must retain the real first sample rather than infer it from the end.
func TestSeekOffsetGapInsideRestartWindow(t *testing.T) {
	for _, gap := range []float64{.003, .03, .2} {
		t.Run(fmt.Sprintf("gap%g", gap), func(t *testing.T) {
			f := newRestartFixture(t)
			dev := &segDevice{modelDevice: *f.device}
			f.device = &dev.modelDevice
			f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return dev, nil }
			f.pump.decoder = &gapDecoder{gapAt: 100.1, gap: gap}
			f.pump.queueTarget = .25
			for ticks := 0; ticks < 100 && f.pump.status.Restarts == 0; ticks++ {
				f.step(t)
				if f.pump.status.Restarts == 0 {
					f.advance()
				}
			}
			front, ok := dev.front()
			if !ok || len(f.logs) != 1 || f.pump.status.Paused {
				t.Fatalf("no resume: %+v", f.pump.status)
			}
			if f.logs[0].aligned && math.Abs(front-(f.clock().MediaPTS+.02)) > .005 {
				t.Fatalf("false aligned result: front %g clock %+v log %+v", front, f.clock(), f.logs[0])
			}
			// Advance beyond the prepared window. Silence must preserve the
			// first post-gap sample's actual timing, not just the estimate.
			for range 50 {
				dev.consume(.01)
				f.wall += .01
				f.step(t)
			}
			next, ok := dev.front()
			if !ok || math.Abs(next-f.clock().MediaPTS-.02) > .005 {
				t.Fatalf("post-gap sample %g clock %+v", next, f.clock())
			}
			t.Logf("gap %.0f ms: aligned=%t estimated offset %.1f ms, first-sample error %.1f ms", gap*1000, f.logs[0].aligned, f.logs[0].offset*1000, (front-f.clock().MediaPTS-.02)*1000)
		})
	}
}

func TestSegmentDeviceKeepsTimestampGaps(t *testing.T) {
	dev := &segDevice{modelDevice: modelDevice{ratio: 1}}
	for _, pts := range []float64{100, 100.04} {
		if err := dev.QueueBlock(&Block{PTS: pts, Frames: 480, Rate: 48000, Channels: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if front, ok := dev.front(); !ok || front != 100 || math.Abs((dev.end-dev.queue)-front-.03) > 1e-9 {
		t.Fatalf("front %g; contiguous model would report %g", front, dev.end-dev.queue)
	}
	dev.consume(.015)
	if front, ok := dev.front(); !ok || math.Abs(front-100.045) > 1e-9 {
		t.Fatalf("consumed front %g", front)
	}
}
