package audio

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Clock is the source-media position of the video cycle clock (§4.6). It is
// published by one refresh owner; decode/device calls stay on the audio owner.
type Clock struct {
	MediaPTS, PlannedSpeed float64
	Generation             uint64
	Paused                 bool
}

type PlaybackStatus struct {
	Ready, HasAudio, Paused, EOF, Closed, StaleClock bool
	Generation                                       uint64
	// Restarts counts successful aligned resumes, including within a generation.
	Restarts                                   uint64
	AudioPTS, VideoPTS, AVOffsetSeconds, Ratio float64
	DeviceOffset                               float64
	// BaseOffset is the part of DeviceOffset that comes from the config for
	// the opened device: its audio_device_offset."NAME", else
	// audio_offset_seconds. DeviceOffset - BaseOffset is the correction
	// (PlaybackOptions.OffsetExtra plus nudges), which a device change keeps.
	BaseOffset float64
	// Track is the playing audio track (index among the file's audio
	// streams), -1 when unknown or none.
	Track                       int
	Latency                     Latency
	QueuedFrames, DeviceChanges uint64
	// RateCorrection is the free-run drift correction in effect (Ratio is
	// the planned speed × (1 + RateCorrection)); DriftError is the offset
	// change since the last anchor that it is working off, seconds;
	// DriftJumps counts offset steps it ignored as not drift (drift.go).
	RateCorrection, DriftError float64
	DriftJumps                 uint64
	Error, ConfigLine          string
	DeviceName, Driver         string
}

type PCMDecoder interface {
	Next() (*Block, error)
	Seek(float64) error
	Close()
}

type PlaybackDevice interface {
	Device
	QueueBlock(*Block) error
}

type PlaybackOptions struct {
	// InitialTrack selects the launch file only. Later automatic loads use Languages.
	InitialTrack *int
	// DeviceOffset is the default offset (audio_offset_seconds), used for a
	// device DeviceOffsets doesn't name.
	DeviceOffset  float64
	DeviceOffsets map[string]float64
	// OffsetExtra is added to the device's offset: a per-file correction
	// (play --audio-offset-extra, the UI's per-folder offset).
	OffsetExtra float64
	// VideoAdvance is how much sooner a short present queue shows the rendered
	// picture than the default queue used for device offset calibration.
	VideoAdvance time.Duration
	// Languages is the audio language preference ("jpn,ja"); empty = default.
	Languages string
	// FreeRun plays audio straight through: no rate correction toward the
	// video clock, no pause/clear/re-seek when the video clock goes stale,
	// and no sub-10 ms trimming of blocks against the previous block's end
	// (container timestamp rounding). Real pause and seek still apply.
	FreeRun bool
	// DriftCorrection (with FreeRun; config audio_drift_correction) bends
	// the free-run ratio by at most ±200 ppm, 0.2 ppm/s, to cancel the slow
	// drift between the sound device's clock and the panel's (drift.go).
	DriftCorrection bool
	QueueSeconds    float64
	TickInterval    time.Duration
	OnConfigLine    func(string)
	// Injectable owners let the complete production pump run against an
	// independently advancing device clock during the 30-minute simulation.
	DecoderFactory func(string) (PCMDecoder, error)
	DeviceFactory  func(DeviceFormat) (PlaybackDevice, error)
	// TrackDecoderFactory opens audio track N for SwitchTrack (default
	// OpenTrack). It runs on a goroutine of its own, never the audio owner.
	TrackDecoderFactory func(path string, track int) (PCMDecoder, error)
}

// trackSwap is an opened decoder for a SwitchTrack or SwitchFile request,
// handed to the audio owner. It lands once the video clock reaches
// minGeneration (a SwitchFile waits for the new file's seek generation, so
// the new decoder anchors at the new file's clock, never the old one's).
// decoder is nil for a file without audio; path is set for SwitchFile.
type trackSwap struct {
	generation    uint64
	track         int
	decoder       PCMDecoder
	minGeneration uint64
	path          string
}

func (s *trackSwap) close() {
	if s != nil && s.decoder != nil {
		s.decoder.Close()
	}
}

type clockMailbox struct {
	sequence, pts, speed, generation atomic.Uint64
	stamp                            atomic.Int64
	paused                           atomic.Bool
}

func (m *clockMailbox) publish(c Clock, elapsed int64) {
	m.sequence.Add(1)
	m.pts.Store(math.Float64bits(c.MediaPTS))
	m.speed.Store(math.Float64bits(c.PlannedSpeed))
	m.generation.Store(c.Generation)
	m.paused.Store(c.Paused)
	m.stamp.Store(elapsed)
	m.sequence.Add(1)
}
func (m *clockMailbox) sample() (Clock, int64, bool) {
	for range 3 {
		before := m.sequence.Load()
		if before&1 != 0 {
			continue
		}
		c := Clock{MediaPTS: math.Float64frombits(m.pts.Load()), PlannedSpeed: math.Float64frombits(m.speed.Load()), Generation: m.generation.Load(), Paused: m.paused.Load()}
		stamp := m.stamp.Load()
		if before == m.sequence.Load() {
			return c, stamp, true
		}
	}
	return Clock{}, 0, false
}

type offsetRebase struct {
	name  string
	value float64
	extra float64
}

// Playback owns the complete decode→PCM queue→SDL resample/PI path. Only its
// worker touches native audio objects. The refresh API performs bounded atomic
// publication/status reads; Esc signals teardown without joining this worker.
type Playback struct {
	options  PlaybackOptions
	origin   time.Time
	clock    clockMailbox
	status   atomic.Pointer[PlaybackStatus]
	device   atomic.Uint64
	rebase   atomic.Pointer[offsetRebase]
	offsetMu sync.Mutex // rare rebase versus input-thread nudges; never the refresh thread
	// base is the current device's offset (its saved one, else the
	// default) and extra the correction on top (the per-file extra plus
	// nudges). They are kept apart so a device change swaps only the base
	// and the correction survives exactly, even when the sum is clamped.
	base   atomic.Uint64
	extra  atomic.Uint64
	gain   atomic.Uint64
	closed atomic.Bool
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once
	// path is the file playing (SwitchFile replaces it); SwitchTrack opens
	// its tracks.
	path atomic.Pointer[string]
	// trackGeneration counts SwitchTrack/SwitchFile requests; only the
	// newest one's decoder is swapped in. trackReady holds it until the
	// owner's tick. fileGeneration is the video clock generation the last
	// SwitchFile waits for (a later SwitchTrack waits for it too).
	trackGeneration atomic.Uint64
	trackReady      atomic.Pointer[trackSwap]
	fileGeneration  atomic.Uint64
}

func validOffset(s float64) bool { return !math.IsNaN(s) && !math.IsInf(s, 0) && math.Abs(s) <= 10 }

// clampOffset keeps an offset inside the ±10 s every offset is validated to.
func clampOffset(s float64) float64 { return math.Max(-10, math.Min(10, s)) }

// effectiveOffset is base + correction, clamped to ±10 s.
func (p *Playback) effectiveOffset() float64 {
	return clampOffset(math.Float64frombits(p.base.Load()) + math.Float64frombits(p.extra.Load()))
}

// errorRetry is how long a failed audio step waits before it is retried.
const errorRetry = 500 * time.Millisecond

var errDeviceSuperseded = errors.New("audio: opened device superseded before playback")

func NewPlayback(path string, options PlaybackOptions) (*Playback, error) {
	if path == "" || !validOffset(options.DeviceOffset) || !validOffset(options.OffsetExtra) {
		return nil, errors.New("audio: invalid file or device offset")
	}
	if options.QueueSeconds == 0 {
		options.QueueSeconds = .08
		if options.FreeRun {
			options.QueueSeconds = .25
		}
	}
	options.DeviceOffsets = maps.Clone(options.DeviceOffsets)
	for _, offset := range options.DeviceOffsets {
		if !validOffset(offset) {
			return nil, errors.New("audio: invalid saved device offset")
		}
	}
	if options.TickInterval == 0 {
		options.TickInterval = 10 * time.Millisecond
	}
	if options.QueueSeconds < .02 || options.QueueSeconds > 1 || options.TickInterval < time.Millisecond || options.TickInterval > 100*time.Millisecond {
		return nil, errors.New("audio: invalid queue target or update interval")
	}
	if options.DecoderFactory == nil {
		options.DecoderFactory = func(path string) (PCMDecoder, error) {
			if number, explicit := strings.CutPrefix(options.Languages, "#"); explicit {
				track, err := strconv.Atoi(number)
				if err != nil {
					return nil, fmt.Errorf("audio: invalid track %q", number)
				}
				d, err := OpenTrack(path, track)
				if err != nil {
					return nil, err
				}
				return d, nil
			}
			d, err := OpenDecoder(path, options.Languages)
			if err != nil {
				return nil, err
			}
			return d, nil
		}
	}
	if options.OnConfigLine == nil {
		options.OnConfigLine = func(line string) { fmt.Fprintln(os.Stderr, line) }
	}
	if options.DeviceFactory == nil {
		options.DeviceFactory = func(f DeviceFormat) (PlaybackDevice, error) {
			s, err := Open(f.Rate, f.Channels)
			if err != nil {
				return nil, err
			}
			return s, nil
		}
	}
	if options.TrackDecoderFactory == nil {
		options.TrackDecoderFactory = func(path string, track int) (PCMDecoder, error) {
			d, err := OpenTrack(path, track)
			if err != nil {
				return nil, err
			}
			return d, nil
		}
	}
	p := &Playback{options: options, origin: time.Now(), stop: make(chan struct{}), done: make(chan struct{})}
	p.path.Store(&path)
	p.clock.publish(Clock{PlannedSpeed: 1, Paused: true}, 0)
	p.base.Store(math.Float64bits(options.DeviceOffset))
	p.extra.Store(math.Float64bits(options.OffsetExtra))
	start := p.effectiveOffset()
	p.gain.Store(math.Float64bits(1))
	p.status.Store(&PlaybackStatus{Paused: true, DeviceOffset: start, BaseOffset: options.DeviceOffset, Track: -1})
	go p.run(path)
	return p, nil
}

func (p *Playback) UpdateClock(c Clock) {
	if !p.closed.Load() {
		p.clock.publish(c, time.Since(p.origin).Nanoseconds())
	}
}
func (p *Playback) Status() PlaybackStatus { return *p.status.Load() }
func (p *Playback) RequestDeviceChange() {
	if !p.closed.Load() {
		p.device.Add(1)
	}
}

// RebaseOffset adopts a just-saved device offset, keeping the total heard
// now when that device is still playing. The audio owner installs it on its
// next tick.
func (p *Playback) RebaseOffset(name string, value float64) error {
	if p.closed.Load() || !validOffset(value) || name == "" || strings.ContainsRune(name, 0) {
		return errors.New("audio offset base: closed audio, invalid device or offset")
	}
	p.rebase.Store(&offsetRebase{name: name, value: value, extra: math.Float64frombits(p.extra.Load())})
	return nil
}

// SetOffset replaces the requested total offset, including unpublished nudges.
func (p *Playback) SetOffset(seconds float64) {
	p.offsetMu.Lock()
	defer p.offsetMu.Unlock()
	if p.closed.Load() || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return
	}
	base := math.Float64frombits(p.base.Load())
	p.extra.Store(math.Float64bits(clampOffset(seconds) - base))
}

func (p *Playback) Nudge(seconds float64) {
	p.offsetMu.Lock()
	defer p.offsetMu.Unlock()
	if p.closed.Load() || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return
	}
	// The nudge moves the offset in effect (base + correction, clamped to
	// ±10 s) and the correction follows it. A nudge further past the limit
	// does nothing and never shrinks a correction that is clamped away.
	for {
		before := p.extra.Load()
		base, extra := math.Float64frombits(p.base.Load()), math.Float64frombits(before)
		after := clampOffset(clampOffset(base+extra)+seconds) - base
		if (seconds > 0 && after < extra) || (seconds < 0 && after > extra) {
			after = extra
		}
		if p.extra.CompareAndSwap(before, math.Float64bits(after)) {
			return
		}
	}
}

// SetGain sets the output gain (0-1, 1 = unity and the cap); the audio owner applies
// it to the SDL stream on its next tick. Out-of-range values are clamped.
func (p *Playback) SetGain(gain float64) {
	if math.IsNaN(gain) {
		return
	}
	p.gain.Store(math.Float64bits(math.Max(0, math.Min(MaxGain, gain))))
}

// SwitchTrack switches to audio track `track` (index among the file's audio
// streams) without blocking: the new decoder opens on a goroutine of its
// own and the audio owner swaps it in at its next tick, re-anchoring at the
// video clock (pause, clear, seek, refill: a gap of a few tens of ms). Clock,
// device offset and gain are kept. A newer request supersedes an older one
// still opening. Status().Track changes when the swap lands; an open failure
// is logged and the current track keeps playing.
func (p *Playback) SwitchTrack(track int) error {
	if p.closed.Load() {
		return errors.New("audio: closed")
	}
	if track < 0 {
		return fmt.Errorf("audio: track %d out of range", track)
	}
	generation := p.trackGeneration.Add(1)
	path, minGeneration := *p.path.Load(), p.fileGeneration.Load()
	go func() {
		decoder, err := p.options.TrackDecoderFactory(path, track)
		if err == nil && decoder == nil {
			err = errors.New("audio: track decoder factory returned nil")
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "event=audio_track_failed track=%d err=%q\n", track, err)
			return
		}
		if p.closed.Load() || p.trackGeneration.Load() != generation {
			decoder.Close()
			return
		}
		p.offerSwap(&trackSwap{generation: generation, track: track, decoder: decoder, minGeneration: minGeneration})
	}()
	return nil
}

// offerSwap hands s to the audio owner unless a newer request is already
// waiting (then s is closed); an older waiting one is closed.
func (p *Playback) offerSwap(s *trackSwap) {
	for {
		cur := p.trackReady.Load()
		if cur != nil && cur.generation > s.generation {
			s.close()
			return
		}
		if p.trackReady.CompareAndSwap(cur, s) {
			cur.close()
			break
		}
	}
	// The owner drains trackReady when it exits; if it already has, take
	// the decoder back.
	if p.closed.Load() {
		p.trackReady.Swap(nil).close()
	}
}

// OpenFile opens another file's audio for SwitchFile on the caller's
// goroutine (a loader, never the audio owner): track N when track >= 0,
// else the default choice (the Languages preference) as at startup. A file
// without audio returns a nil decoder and no error. The returned track is
// the stream chosen (-1 unknown or none).
func (p *Playback) OpenFile(path string, track int) (PCMDecoder, int, error) {
	var d PCMDecoder
	var err error
	if track >= 0 {
		d, err = p.options.TrackDecoderFactory(path, track)
	} else {
		d, err = p.options.DecoderFactory(path)
	}
	if errors.Is(err, ErrNoAudio) {
		return nil, -1, nil
	}
	if err == nil && d == nil {
		err = errors.New("audio: decoder factory returned nil")
	}
	if err != nil {
		return nil, -1, err
	}
	chosen := track
	if t, ok := d.(interface{ Track() int }); ok {
		chosen = t.Track()
	}
	return d, chosen, nil
}

// SwitchFile replaces the playing file's audio with decoder (from OpenFile;
// nil for a file without audio) without blocking. The audio owner swaps it
// in at the first tick whose video clock generation is at least generation
// (the new file's seek) and re-anchors at that clock the way SwitchTrack
// does: device kept for the same PCM format, offset and gain kept. A
// SwitchTrack still opening for the old file is superseded.
func (p *Playback) SwitchFile(path string, decoder PCMDecoder, track int, generation uint64) error {
	if p.closed.Load() {
		if decoder != nil {
			decoder.Close()
		}
		return errors.New("audio: closed")
	}
	p.path.Store(&path)
	p.fileGeneration.Store(generation)
	g := p.trackGeneration.Add(1)
	p.offerSwap(&trackSwap{generation: g, track: track, decoder: decoder, minGeneration: generation, path: path})
	return nil
}

// Gain is the gain last requested with SetGain.
func (p *Playback) Gain() float64 { return math.Float64frombits(p.gain.Load()) }

// MaxGain is the loudest SetGain accepts (matches config.MaxVolume: unity).
const MaxGain = 1.0

func (p *Playback) CloseAsync() <-chan struct{} {
	p.once.Do(func() { p.closed.Store(true); close(p.stop) })
	return p.done
}

// sampleClock is read only by the audio owner, including after restart work.
func (p *Playback) sampleClock() (Clock, bool, bool) {
	if p.closed.Load() {
		return Clock{}, false, false
	}
	clock, stamp, valid := p.clock.sample()
	if !valid {
		return clock, false, false
	}
	age := time.Since(p.origin).Nanoseconds() - stamp
	stale := !clock.Paused && age > int64(100*time.Millisecond)
	if stale && !p.options.FreeRun {
		clock.Paused = true
	} else if !clock.Paused {
		clock.MediaPTS += float64(time.Duration(age)+p.options.VideoAdvance) / float64(time.Second) * clock.PlannedSpeed
	}
	return clock, stale, true
}

func (p *Playback) run(path string) {
	defer close(p.done)
	var decoder PCMDecoder
	var err error
	if track := p.options.InitialTrack; track != nil {
		decoder, err = p.options.TrackDecoderFactory(path, *track)
	}
	if decoder == nil || err != nil {
		decoder, err = p.options.DecoderFactory(path)
	}
	if decoder == nil && err == nil {
		err = errors.New("audio: decoder factory returned nil")
	}
	pump := playbackPump{decoder: decoder, factory: p.options.DeviceFactory, queueTarget: p.options.QueueSeconds, freeRun: p.options.FreeRun, driftOn: p.options.DriftCorrection, controller: Controller{DeviceOffset: clampOffset(p.options.DeviceOffset + p.options.OffsetExtra)}}
	pump.clockNow = func() (Clock, bool) {
		clock, stale, valid := p.sampleClock()
		pump.status.StaleClock = stale
		return clock, valid
	}
	pump.logRestart = func(generation uint64, work time.Duration, offset float64, aligned bool) {
		fmt.Fprintf(os.Stderr, "event=audio_restart generation=%d restart=%d work_ms=%.3f aligned=%t offset_s=%.6f\n", generation, pump.status.Restarts, float64(work)/float64(time.Millisecond), aligned, offset)
	}
	pump.logOffsetStep = func(row offsetStep) { _ = json.NewEncoder(os.Stderr).Encode(row) }
	pump.logWarmup = func(work time.Duration) {
		fmt.Fprintf(os.Stderr, "event=audio_device_warmup work_ms=%.3f\n", float64(work)/float64(time.Millisecond))
	}
	pump.factory = func(format DeviceFormat) (PlaybackDevice, error) {
		generation := p.device.Load()
		opened, openErr := p.options.DeviceFactory(format)
		if openErr == nil && opened != nil && (p.closed.Load() || generation != p.device.Load()) {
			opened.Pause()
			opened.Clear()
			opened.Close()
			return nil, errDeviceSuperseded
		}
		return opened, openErr
	}
	// A newly opened device swaps the base (its saved offset, else the
	// default) and keeps the correction on top: the per-file extra and any
	// nudges, so a folder's sync fix survives a headphone switch and a saved
	// device offset never hides it.
	var lastDeviceName string
	pump.offsetForDevice = func(name string) (float64, float64) {
		if name != lastDeviceName {
			lastDeviceName = name
			base, found := p.options.DeviceOffsets[name]
			if !found {
				base = p.options.DeviceOffset
			}
			p.base.Store(math.Float64bits(base))
		}
		return p.effectiveOffset(), math.Float64frombits(p.base.Load())
	}
	pump.gain, pump.appliedGain = 1, 1
	pump.status.Paused = true
	pump.status.ConfigLine = "audio_offset_seconds = " + formatSeconds(p.options.DeviceOffset)
	pump.status.BaseOffset = p.options.DeviceOffset
	pump.status.HasAudio = err == nil
	pump.status.Track = -1
	if t, ok := decoder.(interface{ Track() int }); ok && err == nil {
		pump.status.Track = t.Track()
	}
	if errors.Is(err, ErrNoAudio) {
		pump.status.Ready = true
		err = nil
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "event=audio_error err=%q\n", err)
		pump.status.Error = err.Error()
	}
	defer func() {
		p.trackReady.Swap(nil).close()
		pump.close()
		pump.status.Ready, pump.status.Paused, pump.status.Closed = false, true, true
		state := pump.status
		p.status.Store(&state)
	}()
	ticker := time.NewTicker(p.options.TickInterval)
	defer ticker.Stop()
	lastTick := time.Now()
	var deviceGeneration, errorGeneration uint64
	var retryAt time.Time
	loggedOffset := p.options.DeviceOffset
	var gainErr string
	for {
		if saved := p.rebase.Swap(nil); saved != nil {
			p.offsetMu.Lock()
			if p.options.DeviceOffsets == nil {
				p.options.DeviceOffsets = make(map[string]float64)
			}
			p.options.DeviceOffsets[saved.name] = saved.value
			// A device switch during the config write still clears the
			// folder part. Retain nudges made after this request.
			extra := math.Float64frombits(p.extra.Load()) - saved.extra
			if pump.status.DeviceName == saved.name {
				// On the saved device, also retain nudges made while the
				// config write was pending, keeping the total unchanged.
				extra = p.effectiveOffset() - saved.value
				p.base.Store(math.Float64bits(saved.value))
				pump.status.BaseOffset = saved.value
			}
			p.extra.Store(math.Float64bits(extra))
			p.offsetMu.Unlock()
		}
		clock, valid := pump.clockNow()
		if valid {
			if s := p.trackReady.Load(); s != nil && clock.Generation >= s.minGeneration && p.trackReady.CompareAndSwap(s, nil) {
				// A newer track request may fail. Keep a prepared file's
				// decoder as its fallback, until another file supersedes it.
				if s.generation != p.trackGeneration.Load() && (s.path == "" || s.minGeneration != p.fileGeneration.Load()) {
					s.close()
				} else {
					pump.switchDecoder(s.decoder, s.track)
					if s.path != "" {
						fmt.Fprintf(os.Stderr, "event=audio_file path=%q track=%d has_audio=%t\n", s.path, s.track, s.decoder != nil)
					} else {
						fmt.Fprintf(os.Stderr, "event=audio_track track=%d\n", s.track)
					}
					pump.status.Error, retryAt = "", time.Time{}
				}
			}
			pump.controller.DeviceOffset = p.effectiveOffset()
			pump.gain = math.Float64frombits(p.gain.Load())
			requestedDevice := p.device.Load()
			changed := requestedDevice != deviceGeneration
			// After a failed step, retry on a device change, a seek, or after
			// errorRetry, so one transient decode or device error does not
			// silence audio for the rest of the session.
			now := time.Now()
			retry := pump.status.Error == "" || changed || clock.Generation != errorGeneration || !now.Before(retryAt)
			if pump.status.HasAudio && retry {
				deviceGeneration = requestedDevice
				if stepErr := pump.step(clock, now.Sub(lastTick).Seconds(), changed); stepErr != nil {
					if !errors.Is(stepErr, errDeviceSuperseded) {
						if pump.status.Error != stepErr.Error() {
							fmt.Fprintf(os.Stderr, "event=audio_error err=%q\n", stepErr)
						}
						pump.status.Error = stepErr.Error()
						errorGeneration, retryAt = clock.Generation, now.Add(errorRetry)
					}
					pump.status.Ready = false
					// Re-anchor on the retry: pause, clear, seek to the clock.
					pump.anchored = false
					if pump.device != nil {
						pump.device.Pause()
					}
				} else if pump.status.Error != "" {
					fmt.Fprintf(os.Stderr, "event=audio_recovered err=%q\n", pump.status.Error)
					pump.status.Error = ""
				}
				lastTick = now
			} else if !pump.status.HasAudio {
				pump.status.Generation, pump.status.VideoPTS, pump.status.Paused = clock.Generation, clock.MediaPTS, clock.Paused
			}
			if err := pump.applyGain(); err != nil && err.Error() != gainErr {
				gainErr = err.Error() // logged once; retried each tick
				fmt.Fprintf(os.Stderr, "event=audio_gain_failed err=%q\n", err)
			}
			pump.status.DeviceOffset = pump.controller.DeviceOffset
			if loggedOffset != pump.controller.DeviceOffset {
				loggedOffset = pump.controller.DeviceOffset
				pump.status.ConfigLine = "audio_offset_seconds = " + formatSeconds(loggedOffset)
				p.options.OnConfigLine(pump.status.ConfigLine)
			}
			state := pump.status
			p.status.Store(&state)
		}
		select {
		case <-p.stop:
			return
		case <-ticker.C:
		}
	}
}
