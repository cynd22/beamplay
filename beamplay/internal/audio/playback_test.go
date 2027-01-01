package audio

import (
	"beamplay/internal/testenv"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type modelDecoder struct {
	sample, seeks int64
	closed        bool
}

func (d *modelDecoder) Next() (*Block, error) {
	b := &Block{Frames: 1024, Rate: 48000, Channels: 1, PTS: float64(d.sample) / 48000}
	d.sample += int64(b.Frames)
	return b, nil
}
func (d *modelDecoder) Seek(seconds float64) error {
	d.sample = int64(math.Floor(seconds * 48000))
	d.seeks++
	return nil
}
func (d *modelDecoder) Close() { d.closed = true }

type modelDevice struct {
	queue, end, ratio, drift, backend float64
	paused, closed                    bool
	queuedFrames                      uint64
	name                              string
	resumes                           int
	// Nonzero only for SDL rate-quantization simulations. ratio remains
	// the pump's request; consumption uses SDL's float32, whole-Hz rate.
	rate    int
	nearest bool
}

func (d *modelDevice) DeviceName() string { return d.name }

func (d *modelDevice) SetSpeed(ratio float64) error { d.ratio = ratio; return nil }
func (d *modelDevice) Resume() error                { d.paused = false; d.resumes++; return nil }
func (d *modelDevice) Pause() error                 { d.paused = true; return nil }
func (d *modelDevice) Clear() error                 { d.queue = 0; return nil }
func (d *modelDevice) Close()                       { d.closed = true }
func (d *modelDevice) QueueBlock(b *Block) error {
	d.queue += b.Duration()
	d.end = b.PTS + b.Duration()
	d.queuedFrames += uint64(b.Frames)
	return nil
}
func (d *modelDevice) appliedRatio() float64 {
	if d.rate == 0 {
		return d.ratio
	}
	r := float32(d.ratio)
	if d.nearest {
		r = nearestStreamRatio(d.rate, d.ratio)
	}
	return float64(int(float32(d.rate)*r)) / float64(d.rate)
}
func (d *modelDevice) Latency() (Latency, error) {
	ratio := d.ratio
	if d.nearest {
		ratio = d.appliedRatio()
	} else if d.rate != 0 {
		// Before the fix, latency used the float getter, not the integer rate.
		ratio = float64(float32(ratio))
	}
	return Latency{QueueSeconds: d.queue / ratio, BackendBufferSeconds: d.backend, Estimated: true}, nil
}
func (d *modelDevice) advance(seconds float64) {
	if !d.paused {
		d.queue = math.Max(0, d.queue-seconds*d.appliedRatio()*(1+d.drift))
	}
}

// Run the production queue/PTS/PI pump, rather than the controller alone. The
// fake device consumes PCM with its own oscillator and reports queued samples.
func TestPlaybackPumpThirtyMinutesAllOffsetsAndBoundedCorrection(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "long simulated audio timelines are prohibitively slow with address instrumentation; ordinary plain pass covers them")
	for _, speed := range []float64{.9999, 1, 1.001} {
		for _, drift := range []float64{-.0008, 0, .0008} {
			for _, backend := range []float64{.02, .2, .25} {
				t.Run(fmt.Sprintf("speed%g_drift%g_latency%g", speed, drift, backend), func(t *testing.T) {
					decoder := &modelDecoder{}
					device := &modelDevice{backend: backend, drift: drift, paused: true}
					pump := playbackPump{decoder: decoder, factory: func(DeviceFormat) (PlaybackDevice, error) { return device, nil }, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true}}
					defer pump.close()
					var maximum, physicalMaximum float64
					for tick := 0; tick <= 180000; tick++ {
						if tick > 0 {
							device.advance(.01)
						}
						video := float64(tick) * .01 * speed
						if err := pump.step(Clock{MediaPTS: video, PlannedSpeed: speed, Generation: 1}, .01, false); err != nil {
							t.Fatal(err)
						}
						maximum = math.Max(maximum, math.Abs(pump.status.AVOffsetSeconds))
						// Independent source samples remaining and oscillator speed
						// give actual heard time; it is not the controller formula.
						physical := device.end - device.queue - device.backend*device.ratio*(1+drift)
						physicalMaximum = math.Max(physicalMaximum, math.Abs(video-physical))
						if math.Abs(device.ratio/speed-1) > .00100000001 {
							t.Fatalf("correction exceeds0.1%%: %g", device.ratio/speed-1)
						}
						if device.queue < .05 || device.queue > .2 {
							t.Fatalf("unbounded/empty queue: %g", device.queue)
						}
					}
					if maximum >= .005 || physicalMaximum >= .005 {
						t.Fatalf("30min maximum reported=%g independentlyheard=%g", maximum, physicalMaximum)
					}
					if device.queuedFrames == 0 || decoder.seeks != 1 {
						t.Fatalf("missing productionqueue/anchor: frames%d seeks%d", device.queuedFrames, decoder.seeks)
					}
					t.Logf("seconds=1800 maximum_offset_seconds=%g independent_heard_offset_seconds=%g queued_frames=%d", maximum, physicalMaximum, device.queuedFrames)
				})
			}
		}
	}
}

func TestPlaybackPumpSeekPauseNudgeAndDeviceChange(t *testing.T) {
	decoder := &modelDecoder{}
	var devices []*modelDevice
	pump := playbackPump{decoder: decoder, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) {
		d := &modelDevice{backend: .02, paused: true}
		devices = append(devices, d)
		return d, nil
	}}
	defer pump.close()
	clock := Clock{PlannedSpeed: 1.001, Generation: 1}
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	clock.MediaPTS, clock.Generation = 5, 2
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if math.Abs(pump.status.AVOffsetSeconds) > .0001 || decoder.seeks != 2 || pump.status.Generation != 2 {
		t.Fatalf("seek not reanchored: %+v", pump.status)
	}
	clock.Paused = true
	frames := pump.status.QueuedFrames
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if !devices[0].paused || devices[0].queue != 0 || pump.status.QueuedFrames != frames {
		t.Fatal("pause left stale audio playing")
	}
	clock.Paused = false
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	pump.controller.DeviceOffset = -.2
	if err := pump.step(clock, .01, false); err != nil {
		t.Fatal(err)
	}
	if math.Abs(pump.status.AVOffsetSeconds) > .0001 || pump.status.DeviceOffset != -.2 {
		t.Fatalf("unreportedacoustic latency not included: %+v", pump.status)
	}
	if err := pump.step(clock, .01, true); err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || !devices[0].closed || devices[1].paused || pump.status.DeviceChanges != 1 || math.Abs(pump.status.AVOffsetSeconds) > .0001 {
		t.Fatalf("hotplug failed: %+v", pump.status)
	}
}

func playbackStatus(t *testing.T, p *Playback, predicate func(PlaybackStatus) bool) PlaybackStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state := p.Status()
		if predicate(state) {
			return state
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("audio status did not converge: %+v", p.Status())
	return PlaybackStatus{}
}
func closePlayback(t *testing.T, p *Playback) {
	t.Helper()
	select {
	case <-p.CloseAsync():
	case <-time.After(2 * time.Second):
		t.Fatal("audio owner did not retire")
	}
}

func TestPlaybackNoAudioDoesNotOpenDeviceAndRefreshAPIAllocatesZero(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	var opens atomic.Int32
	p, err := NewPlayback("video", PlaybackOptions{DecoderFactory: func(string) (PCMDecoder, error) { return nil, ErrNoAudio }, DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) { opens.Add(1); return nil, errors.New("mustneveropen") }})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready })
	clock := Clock{MediaPTS: 1, PlannedSpeed: 1.001, Generation: 5}
	if allocations := testing.AllocsPerRun(1000, func() { p.UpdateClock(clock); _ = p.Status() }); allocations != 0 {
		t.Fatalf("refresh audio API allocated %g", allocations)
	}
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Generation == 5 })
	if state.HasAudio || state.Error != "" || opens.Load() != 0 {
		t.Fatalf("noaudio failed: %+v", state)
	}
}

func TestPlaybackEscDoesNotJoinBlockedDeviceClose(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	entered, release := make(chan struct{}), make(chan struct{})
	device := &blockingPlaybackDevice{modelDevice: modelDevice{backend: .02, paused: true}, entered: entered, release: release}
	p, _ := NewPlayback("fake", PlaybackOptions{DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil }, DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) { return device, nil }})
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready })
	done := p.CloseAsync()
	<-entered
	select {
	case <-done:
		t.Fatal("worker closed while nativeclose blocked")
	default:
	}
	if allocations := testing.AllocsPerRun(1000, func() { p.CloseAsync(); p.Status() }); allocations != 0 {
		t.Fatalf("Esc/status allocated %g", allocations)
	}
	close(release)
	closePlayback(t, p)
}

type blockingPlaybackDevice struct {
	modelDevice
	entered, release chan struct{}
}

func (d *blockingPlaybackDevice) Close() { close(d.entered); <-d.release; d.modelDevice.Close() }

func TestClockMailboxConcurrentPublicationIsCoherent(t *testing.T) {
	var mailbox clockMailbox
	mailbox.publish(Clock{PlannedSpeed: 1, Paused: true}, 0)
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for n := uint64(1); n <= 100000; n++ {
			mailbox.publish(Clock{MediaPTS: float64(n), PlannedSpeed: 1, Generation: n, Paused: n%2 == 0}, int64(n))
		}
	}()
	for n := 0; n < 100000; n++ {
		clock, stamp, valid := mailbox.sample()
		if valid && clock.Generation > 0 && (clock.MediaPTS != float64(clock.Generation) || stamp != int64(clock.Generation) || clock.Paused != (clock.Generation%2 == 0)) {
			t.Fatalf("torn audio clock: %+v %d", clock, stamp)
		}
	}
	writer.Wait()
}

func TestProductionPlaybackDecodedPCMIntoDummySDLWithSeek(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.wav")
	command := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=2", "-c:a", "pcm_s16le", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("softwareaudiofixture: %v %s", err, output)
	}
	p, err := NewPlayback(path, PlaybackOptions{TickInterval: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready })
	started := time.Now()
	for time.Since(started) < 150*time.Millisecond {
		p.UpdateClock(Clock{MediaPTS: time.Since(started).Seconds() * 1.001, PlannedSpeed: 1.001, Generation: 1})
		time.Sleep(2 * time.Millisecond)
	}
	state := p.Status()
	if state.Error != "" || state.Driver != "dummy" || !state.HasAudio || state.Paused || state.QueuedFrames < 4800 || math.Abs(state.Ratio/1.001-1) > .0010001 {
		t.Fatalf("productiondummyqueue/PI failed: %+v", state)
	}
	p.UpdateClock(Clock{MediaPTS: .8, PlannedSpeed: 1.001, Generation: 2, Paused: true})
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Generation == 2 && s.Paused })
	p.UpdateClock(Clock{MediaPTS: .8, PlannedSpeed: 1.001, Generation: 2})
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Generation == 2 && !s.Paused && s.AudioPTS > .7 })
	if state.Error != "" || !state.Latency.Estimated {
		t.Fatalf("dummyseek/latency failed: %+v", state)
	}
}

func TestPlaybackSavedDeviceOffsetsHotplugAndErrorRecovery(t *testing.T) {
	var opens atomic.Int32
	lines := make(chan string, 4)
	p, err := NewPlayback("fake", PlaybackOptions{
		DeviceOffsets:  map[string]float64{"headphones": -.2, "speakers": 0},
		OnConfigLine:   func(line string) { lines <- line },
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			switch opens.Add(1) {
			case 1:
				return nil, errors.New("temporarily unavailable")
			case 2:
				return &modelDevice{backend: .02, paused: true, name: "headphones"}, nil
			default:
				return &modelDevice{backend: .02, paused: true, name: "speakers"}, nil
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error != "" })
	p.RequestDeviceChange()
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "headphones" })
	if state.Error != "" || state.DeviceOffset != -.2 || state.ConfigLine != "audio_offset_seconds = -0.200000" {
		t.Fatalf("savedoffset/error recovery failed: %+v", state)
	}
	p.RequestDeviceChange()
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "speakers" })
	if state.DeviceOffset != 0 || state.DeviceChanges != 2 {
		t.Fatalf("wrong nextdevice calibration: %+v", state)
	}
	p.Nudge(.025)
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.DeviceOffset == .025 })
	if state.ConfigLine != "audio_offset_seconds = 0.025000" {
		t.Fatal("nudge not pasteable", state.ConfigLine)
	}
	if len(lines) != 3 {
		t.Fatalf("expected saved offsets and nudge log lines: %d", len(lines))
	}
}

// The per-file extra and nudges sit on top of the device's base offset and
// survive a device change; a saved device offset replaces only the base.
func TestPlaybackOffsetExtraKeepsCorrectionAcrossDevices(t *testing.T) {
	var opens atomic.Int32
	p, err := NewPlayback("fake", PlaybackOptions{
		DeviceOffset:   .1,
		DeviceOffsets:  map[string]float64{"headphones": -.2},
		OffsetExtra:    .05,
		OnConfigLine:   func(string) {},
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			if opens.Add(1) == 1 {
				return &modelDevice{backend: .02, paused: true, name: "headphones"}, nil
			}
			return &modelDevice{backend: .02, paused: true, name: "speakers"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if s := p.Status(); !near(s.DeviceOffset, .15) || s.BaseOffset != .1 {
		t.Fatalf("before a device: %+v", s)
	}
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "headphones" })
	if !near(state.DeviceOffset, -.15) || state.BaseOffset != -.2 {
		t.Fatalf("saved device offset should replace only the base: %+v", state)
	}
	p.Nudge(.01)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return near(s.DeviceOffset, -.14) })
	p.RequestDeviceChange()
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "speakers" })
	if !near(state.DeviceOffset, .16) || state.BaseOffset != .1 {
		t.Fatalf("an unsaved device should get the default plus the correction: %+v", state)
	}
	if _, err := NewPlayback("fake", PlaybackOptions{OffsetExtra: 11}); err == nil {
		t.Fatal("an extra beyond ±10 s was accepted")
	}
}

// A correction clamped away at one device's base is kept whole for the next
// device, and a nudge further past the limit doesn't eat into it.
func TestPlaybackClampedCorrectionSurvivesDeviceChange(t *testing.T) {
	var opens atomic.Int32
	p, err := NewPlayback("fake", PlaybackOptions{
		DeviceOffset:   9.9,
		DeviceOffsets:  map[string]float64{"speakers": 0},
		OffsetExtra:    .5,
		OnConfigLine:   func(string) {},
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			if opens.Add(1) == 1 {
				return &modelDevice{backend: .02, paused: true, name: "headphones"}, nil
			}
			return &modelDevice{backend: .02, paused: true, name: "speakers"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "headphones" })
	if !near(state.DeviceOffset, 10) {
		t.Fatalf("default 9.9 + 0.5 should clamp to 10: %+v", state)
	}
	p.Nudge(.1) // already at the limit: nothing changes
	p.RequestDeviceChange()
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "speakers" })
	if !near(state.DeviceOffset, .5) || state.BaseOffset != 0 {
		t.Fatalf("the whole 0.5 correction should carry to a device saved at 0: %+v", state)
	}
	p.Nudge(-.1)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return near(s.DeviceOffset, .4) })
}

func TestPlaybackNudgeAtLimitMovesTheOffsetInEffect(t *testing.T) {
	p, err := NewPlayback("fake", PlaybackOptions{DeviceOffset: 9.9, OffsetExtra: .5, OnConfigLine: func(string) {},
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			return &modelDevice{backend: .02, paused: true, name: "headphones"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && near(s.DeviceOffset, 10) })
	p.Nudge(-.1) // from the clamped 10, not from the hidden 10.4
	playbackStatus(t, p, func(s PlaybackStatus) bool { return near(s.DeviceOffset, 9.9) })
}

func TestNativeAudioDecoderNoTrackStartNormalizationAndPrerollTrim(t *testing.T) {
	decoder, err := OpenDecoder("../../../phase0/clips/t2_checker_1px.png", "")
	if !errors.Is(err, ErrNoAudio) || decoder != nil {
		t.Fatalf("noaudio not distinguished: %v %v", decoder, err)
	}
	path := filepath.Join(t.TempDir(), "offset.mka")
	command := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.2", "-output_ts_offset", "7", "-c:a", "pcm_s16le", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("headlessfixture: %v %s", err, output)
	}
	decoder, err = OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	block, err := decoder.Next()
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(block.PTS) > .001 {
		t.Fatalf("container start retained in media PTS: %g", block.PTS)
	}
	block.TrimBefore(.01)
	if block.PTS < .01 || block.PTS > .01003 || block.Frames <= 0 {
		t.Fatalf("bad samplepreroll trim: pts%g frames%d", block.PTS, block.Frames)
	}
	block.Close()
	if err := decoder.Seek(.1); err != nil {
		t.Fatal(err)
	}
	block, err = decoder.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer block.Close()
	if block.PTS < 0 || block.PTS > .101 {
		t.Fatalf("relative seek used wrong global timestamp: %g", block.PTS)
	}
	block.TrimBefore(.1)
	if block.Frames > 0 && (block.PTS < .1 || block.PTS > .10003) {
		t.Fatalf("seekpreroll wrong: %g", block.PTS)
	}
}

func TestPlaybackDeviceBurstDoesNotResumeSupersededOpenedDevice(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	old := &modelDevice{backend: .02, paused: true, name: "old"}
	latest := &modelDevice{backend: .02, paused: true, name: "latest"}
	var opened atomic.Int32
	p, err := NewPlayback("fake", PlaybackOptions{
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			if opened.Add(1) == 1 {
				close(entered)
				<-release
				return old, nil
			}
			return latest, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	p.UpdateClock(Clock{PlannedSpeed: 1, Generation: 1})
	<-entered
	for range 32 {
		p.RequestDeviceChange()
	}
	close(release)
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "latest" })
	if !old.closed || old.resumes != 0 || opened.Load() != 2 || state.Error != "" {
		t.Fatalf("supersededdevice played or burstnotcoalesced: old%+v state%+v opens%d", old, state, opened.Load())
	}
}

func TestPlaybackNilDecoderIsPublishedAsFileError(t *testing.T) {
	p, err := NewPlayback("invalid", PlaybackOptions{DecoderFactory: func(string) (PCMDecoder, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Error != "" })
	if state.Error != "audio: decoder factory returned nil" || state.Ready || state.HasAudio {
		t.Fatalf("bad fileerror status: %+v", state)
	}
}

// Free-run audio never bends its rate toward a drifting video clock.
func TestPlaybackPumpFreeRunKeepsPlannedSpeed(t *testing.T) {
	decoder := &modelDecoder{}
	pump := playbackPump{decoder: decoder, queueTarget: .08, freeRun: true, status: PlaybackStatus{HasAudio: true, Paused: true}, factory: func(DeviceFormat) (PlaybackDevice, error) {
		return &modelDevice{backend: .02, paused: true}, nil
	}}
	defer pump.close()
	clock := Clock{PlannedSpeed: 1.001, Generation: 1}
	for i := 0; i < 20; i++ {
		clock.MediaPTS += .5 // video runs far ahead of the audio
		if err := pump.step(clock, .01, false); err != nil {
			t.Fatal(err)
		}
		if pump.ratio != clock.PlannedSpeed {
			t.Fatalf("step %d: ratio %g, want planned %g", i, pump.ratio, clock.PlannedSpeed)
		}
	}
}

func TestPlaybackRebaseOffsetPreservesTotalAndDeviceMemory(t *testing.T) {
	var opens atomic.Int32
	p, err := NewPlayback("fake", PlaybackOptions{
		DeviceOffset: .1, DeviceOffsets: map[string]float64{"headphones": -.2}, OffsetExtra: .05,
		OnConfigLine:   func(string) {},
		DecoderFactory: func(string) (PCMDecoder, error) { return &modelDecoder{}, nil },
		DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) {
			name := "headphones"
			if opens.Add(1) == 2 {
				name = "speakers"
			}
			return &modelDevice{backend: .02, paused: true, name: name}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closePlayback(t, p)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "headphones" })
	if err := p.RebaseOffset("", -.15); err == nil {
		t.Fatal("empty device accepted")
	}
	if err := p.RebaseOffset("headphones", -.15); err != nil {
		t.Fatal(err)
	}
	state := playbackStatus(t, p, func(s PlaybackStatus) bool { return s.BaseOffset == -.15 })
	if !near(state.DeviceOffset, -.15) {
		t.Fatalf("total changed: %+v", state)
	}
	p.RequestDeviceChange()
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "speakers" })
	if !near(state.DeviceOffset, .1) {
		t.Fatalf("folder correction not cleared: %+v", state)
	}
	p.RequestDeviceChange()
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.Ready && s.DeviceName == "headphones" })
	if state.BaseOffset != -.15 || !near(state.DeviceOffset, -.15) {
		t.Fatalf("saved base lost on return: %+v", state)
	}
	// The config write can finish after a headphone switch. Save for the
	// device named at the click, and still remove the folder's correction.
	p.Nudge(.04)
	playbackStatus(t, p, func(s PlaybackStatus) bool { return near(s.DeviceOffset, -.11) })
	if err := p.RebaseOffset("headphones", -.15); err != nil {
		t.Fatal(err)
	}
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return s.BaseOffset == -.15 && near(s.DeviceOffset, -.11) })
	if !near(state.DeviceOffset, -.11) {
		t.Fatal("a nudge during the write was lost")
	}
	if err := p.RebaseOffset("other saved device", .2); err != nil {
		t.Fatal(err)
	}
	state = playbackStatus(t, p, func(s PlaybackStatus) bool { return near(s.DeviceOffset, -.15) })
	if state.BaseOffset != -.15 {
		t.Fatal("saving another device changed the playing base")
	}
}

// Compare the audio worker's running cue with a picture that will reach
// the screen one or two refreshes sooner. A paused seek stays at its PTS.
func TestShortQueueAudioClock(t *testing.T) {
	for _, advance := range []time.Duration{0, time.Second / 240, 2 * time.Second / 240} {
		p := Playback{origin: time.Now(), options: PlaybackOptions{VideoAdvance: advance, FreeRun: true}}
		for _, paused := range []bool{false, true} {
			base := Clock{MediaPTS: 17, PlannedSpeed: 1.001, Generation: 4, Paused: paused}
			p.clock.publish(base, 0)
			before := time.Since(p.origin)
			got, _, valid := p.sampleClock()
			after := time.Since(p.origin)
			if !valid || got.Generation != base.Generation || got.Paused != paused {
				t.Fatalf("unexpected audio clock %+v", got)
			}
			minPTS, maxPTS := base.MediaPTS, base.MediaPTS
			if !paused {
				minPTS += (before + advance).Seconds() * base.PlannedSpeed
				maxPTS += (after + advance).Seconds() * base.PlannedSpeed
			}
			if got.MediaPTS < minPTS || got.MediaPTS > maxPTS {
				t.Fatalf("advance %s paused %t audio clock %.9f outside %.9f..%.9f", advance, paused, got.MediaPTS, minPTS, maxPTS)
			}
		}
	}
}
