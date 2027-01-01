package audio

import (
	"fmt"
	"io"
	"math"
	"testing"
	"time"
)

// Work advances simulated wall time while the video runs independently.
type seekWorkDecoder struct {
	modelDecoder
	preroll, seekWork, nextWork, startAt, endAt float64
	wall                                        *float64
	onSeek                                      func()
}

func (d *seekWorkDecoder) Seek(seconds float64) error {
	*d.wall += d.seekWork
	if d.onSeek != nil {
		d.onSeek()
	}
	return d.modelDecoder.Seek(math.Max(d.startAt, seconds-d.preroll))
}
func (d *seekWorkDecoder) Next() (*Block, error) {
	*d.wall += d.nextWork
	if d.endAt > 0 && float64(d.sample)/48000 >= d.endAt {
		return nil, io.EOF
	}
	return d.modelDecoder.Next()
}

type restartFixture struct {
	wall, base, speed float64
	generation        uint64
	paused            bool
	decoder           *seekWorkDecoder
	device            *modelDevice
	pump              playbackPump
	logs              []restartLog
}

type restartLog struct {
	work, offset float64
	aligned      bool
}

func newRestartFixture(t *testing.T) *restartFixture {
	t.Helper()
	f := &restartFixture{base: 100, speed: 1, generation: 1}
	f.decoder = &seekWorkDecoder{wall: &f.wall}
	f.device = &modelDevice{backend: .02, paused: true}
	f.pump = playbackPump{decoder: f.decoder, freeRun: true, queueTarget: .08,
		status:   PlaybackStatus{HasAudio: true, Paused: true},
		factory:  func(DeviceFormat) (PlaybackDevice, error) { return f.device, nil },
		clockNow: func() (Clock, bool) { return f.clock(), true },
		timeNow:  func() time.Time { return time.Unix(0, 0).Add(time.Duration(f.wall * float64(time.Second))) },
		logRestart: func(_ uint64, work time.Duration, offset float64, aligned bool) {
			f.logs = append(f.logs, restartLog{work.Seconds(), offset, aligned})
		},
	}
	t.Cleanup(f.pump.close)
	return f
}
func (f *restartFixture) clock() Clock {
	return Clock{MediaPTS: f.base + f.wall*f.speed, PlannedSpeed: f.speed, Generation: f.generation, Paused: f.paused}
}
func (f *restartFixture) step(t *testing.T) {
	t.Helper()
	if err := f.pump.step(f.clock(), .01, false); err != nil {
		t.Fatal(err)
	}
}
func (f *restartFixture) advance() {
	f.device.advance(.01)
	f.wall += .01
}
func (f *restartFixture) aligned(t *testing.T) {
	t.Helper()
	// Heard time from the sink's source samples, independent of pump status.
	heard := f.device.end - f.device.queue - f.device.backend*f.speed
	if !f.pump.status.Ready || f.pump.status.Paused || math.Abs(f.clock().MediaPTS-heard) > .005 || math.Abs(f.pump.status.AVOffsetSeconds) > .005 {
		t.Fatalf("clock %g heard %g status %+v", f.clock().MediaPTS, heard, f.pump.status)
	}
}

// This used to report zero initially, then retain all 200 ms of seek work.
// A seek back, forward, or to the same place (a shader switch) now starts aligned.
func TestSeekOffsetWorkAfterClockSample(t *testing.T) {
	for _, speed := range []float64{1, 1.001} {
		for _, target := range []float64{90, 100, 110, 160} {
			t.Run(fmt.Sprintf("speed%g_target%g", speed, target), func(t *testing.T) {
				f := newRestartFixture(t)
				f.speed = speed
				f.step(t)
				f.decoder.seekWork = .2
				f.base, f.generation = target, 2
				for ticks := 0; ticks < 100 && f.pump.status.Restarts < 2; ticks++ {
					f.step(t)
					if f.pump.status.Restarts < 2 {
						f.advance()
					}
				}
				f.aligned(t)
				for tick := 0; tick < 1000; tick++ {
					f.advance()
					f.step(t)
					f.aligned(t)
				}
				if f.decoder.seeks != 2 || f.device.resumes != 2 || len(f.logs) != 2 || f.logs[1].work < .2 || math.Abs(f.logs[1].offset) > .005 || !f.logs[1].aligned {
					t.Fatalf("seeks %d resumes %d logs %+v", f.decoder.seeks, f.device.resumes, f.logs)
				}
				t.Logf("work %.3f s, resume offset %.6f s, after 10 s %.6f s", f.logs[1].work, f.logs[1].offset, f.pump.status.AVOffsetSeconds)
			})
		}
	}
}

// This used to resume an empty queue and report ready/zero offset. Bounded
// preroll preparation now stays paused, then aligns at the eventual resume.
func TestSeekOffsetPrerollResumesEmptyQueue(t *testing.T) {
	f := newRestartFixture(t)
	f.decoder.preroll = 1
	f.decoder.nextWork = .001
	f.step(t)
	if f.device.resumes != 0 || f.device.queue != 0 || f.pump.status.Ready || !f.pump.status.Paused || f.pump.status.Restarts != 0 {
		t.Fatalf("empty preroll started: device %+v status %+v", f.device, f.pump.status)
	}
	for tick := 0; tick < 100 && f.pump.status.Restarts == 0; tick++ {
		f.advance()
		f.step(t)
	}
	f.decoder.nextWork = 0
	f.aligned(t)
	for tick := 0; tick < 1000; tick++ {
		f.advance()
		f.step(t)
		f.aligned(t)
	}
	if f.decoder.seeks != 1 || f.device.resumes != 1 {
		t.Fatalf("repeated seek/resume: %d/%d", f.decoder.seeks, f.device.resumes)
	}
}

func TestSeekOffsetPauseOrNewSeekDuringPreparation(t *testing.T) {
	for _, change := range []string{"pause", "seek"} {
		t.Run(change, func(t *testing.T) {
			f := newRestartFixture(t)
			f.decoder.onSeek = func() {
				if change == "pause" {
					f.paused = true
				} else {
					f.base, f.generation = 40, 2
				}
			}
			f.step(t)
			if f.device.resumes != 0 || f.device.queue != 0 || f.pump.status.Ready {
				t.Fatalf("superseded seek resumed: %+v", f.pump.status)
			}
			f.decoder.onSeek = nil
			if change == "pause" {
				f.base, f.generation = 70, 2 // seek while paused
				f.step(t)
				if f.decoder.seeks != 1 || f.device.resumes != 0 {
					t.Fatal("paused seek started audio")
				}
				f.paused = false
			}
			f.step(t)
			f.aligned(t)
			if f.pump.status.Generation != 2 || f.device.resumes != 1 || len(f.logs) != 1 {
				t.Fatalf("new generation not adopted: %+v", f.pump.status)
			}
		})
	}
}

func TestSeekOffsetBackToBackDuringPrerollAndNoAudio(t *testing.T) {
	f := newRestartFixture(t)
	f.decoder.preroll = 1
	f.decoder.nextWork = .001 // keep preparation pending across owner ticks
	f.step(t)
	f.base, f.generation = 20, 2
	for tick := 0; tick < 100 && f.pump.status.Restarts == 0; tick++ {
		f.advance()
		f.step(t)
	}
	f.aligned(t)
	if f.decoder.seeks != 2 || len(f.logs) != 1 || f.pump.status.Generation != 2 {
		t.Fatalf("old preroll survived: seeks %d status %+v", f.decoder.seeks, f.pump.status)
	}
	f.base, f.generation = 30, 3
	f.step(t)
	if f.pump.restart == nil {
		t.Fatal("expected pending preparation before switching to a silent file")
	}
	f.pump.switchDecoder(nil, -1)
	if f.pump.restart != nil || f.pump.status.HasAudio || !f.device.closed {
		t.Fatalf("silent file kept preparation/device: %+v", f.pump.status)
	}
}

func TestSeekOffsetLateAudioAndEOF(t *testing.T) {
	f := newRestartFixture(t)
	f.decoder.startAt, f.decoder.endAt = 100.2, 100.3
	f.step(t)
	if f.device.resumes != 0 || f.pump.status.Ready {
		t.Fatal("future audio played early")
	}
	for tick := 0; tick < 100 && f.pump.status.Restarts == 0; tick++ {
		f.advance()
		f.step(t)
	}
	f.aligned(t)
	// Beyond EOF must stay silent, then recover on a later seek back.
	f.base, f.generation = 200, 2
	f.step(t)
	if f.pump.status.Ready || !f.pump.status.EOF || !f.device.paused || f.device.queue != 0 || f.device.resumes != 1 {
		t.Fatalf("empty EOF resumed: device %+v status %+v", f.device, f.pump.status)
	}
	f.base, f.wall, f.generation = 100.2, 0, 3
	f.step(t)
	f.aligned(t)
	if f.device.resumes != 2 {
		t.Fatal("seek back from EOF did not resume")
	}
}

// A slow submit or a control change can happen after PCM preparation too.
type restartSubmitDevice struct {
	*modelDevice
	onQueue func()
}

func (d *restartSubmitDevice) QueueBlock(b *Block) error {
	if err := d.modelDevice.QueueBlock(b); err != nil {
		return err
	}
	if d.onQueue != nil {
		d.onQueue()
	}
	return nil
}

func TestSeekOffsetSubmitStallAndCancellation(t *testing.T) {
	for _, change := range []string{"stall", "pause", "seek"} {
		t.Run(change, func(t *testing.T) {
			f := newRestartFixture(t)
			d := &restartSubmitDevice{modelDevice: f.device}
			f.pump.factory = func(DeviceFormat) (PlaybackDevice, error) { return d, nil }
			d.onQueue = func() {
				d.onQueue = nil
				switch change {
				case "stall":
					f.wall += .2
				case "pause":
					f.paused = true
				case "seek":
					f.base, f.generation = 50, 2
				}
			}
			f.step(t)
			if f.device.resumes != 0 || f.device.queue != 0 || f.pump.status.Ready || f.pump.status.QueuedFrames != 0 || len(f.logs) != 0 {
				t.Fatalf("stalled/superseded submit resumed: %+v", f.pump.status)
			}
			f.paused = false
			for tick := 0; tick < 100 && f.pump.status.Restarts == 0; tick++ {
				f.step(t)
				if f.pump.status.Restarts == 0 {
					f.advance()
				}
			}
			f.aligned(t)
			if want := uint64(math.Round(f.device.queue * 48000)); f.pump.status.QueuedFrames != want {
				t.Fatalf("committed frames %d, want %d", f.pump.status.QueuedFrames, want)
			}
			if f.device.resumes != 1 || len(f.logs) != 1 {
				t.Fatal("restart did not commit exactly once")
			}
		})
	}
}

func TestPlaybackRestartReadsClockPublishedDuringSeek(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	decoder := &blockingSeekDecoder{entered: entered, release: release}
	p, err := NewPlayback("fake", PlaybackOptions{FreeRun: true,
		DecoderFactory: func(string) (PCMDecoder, error) { return decoder, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			return &modelDevice{backend: .02, paused: true}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	p.UpdateClock(Clock{MediaPTS: 100, PlannedSpeed: 1, Generation: 1})
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("owner did not enter seek")
	}
	// A newer render-owner clock arrives during the blocked decoder seek.
	p.UpdateClock(Clock{MediaPTS: 100.2, PlannedSpeed: 1, Generation: 1})
	close(release)
	s := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Restarts == 1 })
	if s.VideoPTS < 100.2 || math.Abs(s.AVOffsetSeconds) > .005 {
		t.Fatalf("owner used pre-work clock: %+v", s)
	}
}

type blockingSeekDecoder struct {
	modelDecoder
	entered chan struct{}
	release chan struct{}
}

func (d *blockingSeekDecoder) Seek(seconds float64) error {
	if d.seeks == 0 {
		close(d.entered)
		<-d.release
	}
	return d.modelDecoder.Seek(seconds)
}

func TestRestartBudgetFinishesCheapPrerollAndYieldsForSlowBlocks(t *testing.T) {
	t.Run("cheap", func(t *testing.T) {
		f := newRestartFixture(t)
		f.decoder.preroll = 1
		f.decoder.nextWork = .00001
		f.step(t)
		f.aligned(t)
		if f.device.resumes != 1 || f.wall > .002 {
			t.Fatalf("cheap preroll waited for another tick: resumes=%d work=%g", f.device.resumes, f.wall)
		}
	})
	t.Run("slow", func(t *testing.T) {
		f := newRestartFixture(t)
		f.decoder.preroll = 1
		f.decoder.nextWork = .001
		f.step(t)
		// Initial device-format discovery can decode one block before restart.
		if f.wall > .004 || f.device.resumes != 0 || f.pump.restart == nil {
			t.Fatalf("slow preparation did not yield: work=%g resumes=%d pending=%t", f.wall, f.device.resumes, f.pump.restart != nil)
		}
		f.paused = true
		f.step(t)
		if f.pump.restart != nil || f.device.resumes != 0 {
			t.Fatal("pause did not cancel pending preparation")
		}
	})
}

func TestRestartCommitsPreparedAudioAfterTickBudgetExpires(t *testing.T) {
	f := newRestartFixture(t)
	f.pump.queueTarget = .018 // one decoder block is enough after trimming the seek time
	f.decoder.seekWork = .003
	f.step(t)
	if r := f.pump.restart; r == nil || len(r.blocks) != 1 || f.device.resumes != 0 {
		t.Fatal("slow seek should still prepare one block in the same tick")
	}

	// Earlier work used the next tick's budget before preparation was called.
	_, ready, err := f.pump.prepareRestart(f.clock(), f.pump.now().Add(-3*time.Millisecond))
	if err != nil || !ready || f.device.resumes != 1 || f.pump.restart != nil {
		t.Fatalf("prepared audio did not commit in this tick: ready=%t resumes=%d err=%v", ready, f.device.resumes, err)
	}
}
