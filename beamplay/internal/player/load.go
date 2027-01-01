package player

// Live load (control socket `load`, ui/PROTOCOL.md): the media in the
// running player is replaced without closing the window or stopping the
// beam, so a playlist advance is last picture -> black -> next file instead
// of a window close and reopen (a large luminance step).
//
// Who does what:
//   - Input thread (controlLoop): validates the command and stores a
//     LoadRequest (NativeRenderer.Load). When the picture owner reports the
//     file open, it starts a new seek generation at `start` and commits the
//     load to it (CommitLoad), replies ok, and emits `loaded` once the swap
//     has landed.
//   - Loader goroutine (loadSwitch): opens the decoder (metadata, rate and
//     cadence probes), plans every variant (planVariant, pure), chooses and
//     builds subtitles with the new file's fonts, opens the audio decoder.
//     Nothing on the GPU.
//   - Picture owner: picks requests and finished loads up between source
//     frames. At the committed generation it puts a black picture up,
//     hands the loader's plans to the render thread when they change,
//     swaps decoder, subtitles, tracks and audio, then seeks the new decoder
//     like any seek.
//   - Render thread: sees a seek generation and black picture, then adopts
//     the loader's plans if they differ. No planning, allocation or plan-log
//     formatting on load; the picture owner waits for acknowledgment.

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/subs"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
)

// LoadRequest is a validated load command (input thread -> picture owner).
type LoadRequest struct {
	Path  string // absolute
	Start float64
	// AudioTrack is the audio track index, -1 for the default choice.
	AudioTrack int
	// SubSet: the command named sub_track; SubTrack is then the index, -1 off, subs.SidecarTrack external.
	SubAuto  bool // explicitly restore automatic selection, ignoring launch track/off
	SubSet   bool
	SubTrack int
	seq      uint64
}

// LoadPhase is how far a load got.
type LoadPhase int

const (
	// LoadOpened: the file is open and plannable; waiting for the commit.
	LoadOpened LoadPhase = iota + 1
	// LoadFailed: the file could not be opened; the old file keeps playing.
	LoadFailed
	// LoadSwapped: the new file is the one playing.
	LoadSwapped
)

// LoadEvent is the picture owner's report on load Seq.
type LoadEvent struct {
	Seq      uint64
	Phase    LoadPhase
	Err      error
	File     string
	Duration float64
	Chapters []media.Chapter
}

// ControlLoader is implemented by renderers that can replace their media
// live. Load validates and stores a request (input thread) and returns its
// sequence number; events come back on LoadEvents; CommitLoad (input
// thread) names the seek generation the opened file starts at.
type ControlLoader interface {
	Load(LoadRequest) (uint64, error)
	LoadEvents() <-chan LoadEvent
	CommitLoad(seq, generation uint64)
}

// loadCommit: load seq starts at seek generation (input -> picture owner).
type loadCommit struct{ seq, generation uint64 }

// fileAudio is the audio owner's file switch (audio.Playback).
type fileAudio interface {
	OpenFile(path string, track int) (audio.PCMDecoder, int, error)
	SwitchFile(path string, decoder audio.PCMDecoder, track int, generation uint64) error
}

var _ fileAudio = (*audio.Playback)(nil)

// Load implements ControlLoader (input thread): it leaves the request for
// the picture owner, superseding an older one, and wakes it.
func (r *NativeRenderer) Load(req LoadRequest) (uint64, error) {
	p := r.pictureLive.Load()
	if p == nil {
		return 0, errors.New("load: media not open")
	}
	if r.AB != nil {
		return 0, errors.New("the A/B test owns the file")
	}
	req.seq = r.loadSeq.Add(1)
	r.loadRequest.Store(&req)
	p.poke()
	return req.seq, nil
}

// LoadEvents implements ControlLoader.
func (r *NativeRenderer) LoadEvents() <-chan LoadEvent { return r.loadEvents() }

// CommitLoad implements ControlLoader. It is stored before the snapshot
// carrying generation is published, so the picture owner sees it no later
// than the generation itself.
func (r *NativeRenderer) CommitLoad(seq, generation uint64) {
	r.loadCommit.Store(&loadCommit{seq: seq, generation: generation})
}

func (r *NativeRenderer) loadEvents() chan LoadEvent {
	r.loadOnce.Do(func() { r.loadChannel = make(chan LoadEvent, 16) })
	return r.loadChannel
}

// emitLoad never blocks the picture owner; the input thread drains the
// channel every tick, so it does not fill in practice.
func (r *NativeRenderer) emitLoad(ev LoadEvent) {
	select {
	case r.loadEvents() <- ev:
	default:
		fmt.Fprintf(os.Stderr, "event=load_event_dropped seq=%d phase=%d\n", ev.Seq, ev.Phase)
	}
}

// loadedMedia is everything a load opened, owned by whoever holds it.
type loadedMedia struct {
	seq      uint64
	req      LoadRequest
	path     string
	decoder  *media.Decoder
	meta     media.Metadata
	tracks   *MediaTracks
	variants []variantPlan
	// subs was built for subW x subH (the variant on screen at request time).
	subs       *chosenSubs
	subW, subH int
	// audio is the new file's decoder (nil: none, or no audio owner);
	// useAudio says the audio owner can take it (SwitchFile).
	audio      audio.PCMDecoder
	audioTrack int
	useAudio   bool
}

func (l *loadedMedia) close() {
	if l == nil {
		return
	}
	l.subs.close()
	l.subs = nil
	if l.audio != nil {
		l.audio.Close()
		l.audio = nil
	}
	if l.decoder != nil {
		l.decoder.Close()
		l.decoder = nil
	}
}

func (l *loadedMedia) event(phase LoadPhase) LoadEvent {
	return LoadEvent{Seq: l.seq, Phase: phase, File: l.path, Duration: l.meta.Duration.Seconds(), Chapters: l.tracks.Chapters}
}

// loadEnv is what a loader needs from the picture owner, copied at request
// time (the loader runs on its own goroutine).
type loadEnv struct {
	cfgs         []config.Config
	decay        bool
	w, h         int
	colorProfile string
	subs         subs.Options
	variant      int // variant on screen: its subtitle frame size
	audio        fileAudio
	log          io.Writer
}

// openLoad is the loader: it opens req's file and prepares everything the
// picture owner swaps in. A plan error (e.g. more scanlines than the panel
// has rows) refuses the load. Subtitle and audio problems do not:
// they are logged and the file plays without them.
func openLoad(ctx context.Context, req LoadRequest, env loadEnv) (l *loadedMedia, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fi, err := os.Stat(req.Path)
	if err != nil {
		return nil, fmt.Errorf("load: %w", err)
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("load: %s is a directory", req.Path)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("load: %s is not a regular file", req.Path)
	}
	l = &loadedMedia{seq: req.seq, req: req, path: req.Path, audioTrack: -1}
	defer func() {
		if err != nil {
			l.close()
			l = nil
		}
	}()
	if l.decoder, err = media.OpenWithOptions(req.Path, media.OpenOptions{ColorProfile: env.colorProfile}); err != nil {
		return l, fmt.Errorf("load: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return l, err
	}
	l.meta = l.decoder.Metadata()
	if l.variants, err = planVariantsWithDecay(env.cfgs, l.meta, env.w, env.h, env.decay); err != nil {
		return l, fmt.Errorf("load: %w", err)
	}
	l.tracks = publishTracks(l.decoder)
	l.tracks.SidecarSubtitle = subs.FindSidecar(req.Path)
	v := env.variant
	if v < 0 || v >= len(l.variants) {
		v = 0
	}
	l.subW, l.subH = subtitleSize(l.variants[v].setup)
	l.subs = chooseSubtitles(ctx, env.log, l.decoder, req.Path, loadSubOptions(env.subs, req, l.tracks, env.log), l.meta, l.subW, l.subH)
	if err = ctx.Err(); err != nil {
		return l, err
	}
	if env.audio != nil {
		l.useAudio = true
		d, track, e := env.audio.OpenFile(req.Path, req.AudioTrack)
		if e != nil && req.AudioTrack >= 0 {
			fmt.Fprintf(env.log, "event=audio_track_failed track=%d err=%q fallback=default\n", req.AudioTrack, e)
			d, track, e = env.audio.OpenFile(req.Path, -1)
		}
		if e != nil {
			fmt.Fprintf(env.log, "event=audio_failed path=%q err=%q\n", req.Path, e)
		}
		l.audio, l.audioTrack = d, track
	}
	return l, ctx.Err()
}

// loadSubOptions is startup's subtitle choice for a loaded file: the launch
// flags (--no-subs, --sub-track) except --sub, which names a script for the
// launch file only, overridden by the command's sub_track. A sub_track the
// new file cannot show (out of range, bitmap) falls back to the default
// choice, logged, rather than refusing the load.
func loadSubOptions(base subs.Options, req LoadRequest, tracks *MediaTracks, log io.Writer) subs.Options {
	o := base
	o.File = ""
	if req.SubAuto {
		o.Disabled, o.HasTrack = false, false
		return o
	}
	if !req.SubSet {
		return o
	}
	if req.SubTrack == subs.SidecarTrack {
		o.Disabled, o.HasTrack, o.Track = false, true, subs.SidecarTrack
		if tracks.SidecarSubtitle == "" {
			fmt.Fprintln(log, "event=subtitles load_sidecar_unavailable=true fallback=default")
			o.HasTrack = false
		}
		return o
	}
	if req.SubTrack < 0 {
		o.Disabled, o.HasTrack = true, false
		return o
	}
	o.Disabled = false
	if req.SubTrack >= len(tracks.Subtitles) || subs.Switchable(tracks.Subtitles[req.SubTrack]) != nil {
		fmt.Fprintf(log, "event=subtitles load_track_unavailable=%d tracks=%d fallback=default\n", req.SubTrack, len(tracks.Subtitles))
		o.HasTrack = false
		return o
	}
	o.HasTrack, o.Track = true, req.SubTrack
	return o
}

// loadResult is a loader's outcome for request seq.
type loadResult struct {
	seq   uint64
	media *loadedMedia
	err   error
}

type loadOpener func(context.Context, LoadRequest, loadEnv) (*loadedMedia, error)

// loadSwitch is the picture owner's side of loading. Only the picture
// owner calls its methods; loaders reach it through done. At most one
// opened load is staged; it waits there for the input thread's commit.
type loadSwitch struct {
	ctx    context.Context
	open   loadOpener
	wake   func()
	seq    uint64 // newest request
	cancel context.CancelFunc
	done   chan loadResult
	wg     sync.WaitGroup
	staged *loadedMedia
}

func newLoadSwitch(ctx context.Context, open loadOpener, wake func()) *loadSwitch {
	return &loadSwitch{ctx: ctx, open: open, wake: wake, done: make(chan loadResult, 1)}
}

// pending reports a finished loader waiting to be picked up.
func (s *loadSwitch) pending() bool { return len(s.done) > 0 }

// step applies a new request (req may be nil) and picks up a finished
// load. A newer request cancels the loader in flight and drops a staged
// load that is not committed yet (the input thread has already answered
// it); a committed one stays and swaps first. It never blocks.
func (s *loadSwitch) step(req *LoadRequest, commit *loadCommit, env loadEnv, emit func(LoadEvent)) {
	if req != nil {
		if s.staged != nil && (commit == nil || commit.seq != s.staged.seq) {
			fmt.Fprintf(env.log, "event=load_superseded seq=%d path=%q\n", s.staged.seq, s.staged.path)
			s.staged.close()
			s.staged = nil
		}
		if s.cancel != nil {
			s.cancel()
		}
		ctx, cancel := context.WithCancel(s.ctx)
		s.cancel, s.seq = cancel, req.seq
		rq := *req
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			m, err := s.open(ctx, rq, env)
			if ctx.Err() == nil {
				select {
				case s.done <- loadResult{seq: rq.seq, media: m, err: err}:
					if s.wake != nil {
						s.wake()
					}
					return
				case <-ctx.Done():
				}
			}
			m.close()
		}()
	}
	if s.staged != nil {
		return
	}
	var res loadResult
	select {
	case res = <-s.done:
	default:
		return
	}
	if res.seq != s.seq {
		res.media.close()
		return
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if res.err != nil {
		fmt.Fprintf(env.log, "event=load_failed seq=%d err=%q\n", res.seq, res.err)
		emit(LoadEvent{Seq: res.seq, Phase: LoadFailed, Err: res.err})
		return
	}
	s.staged = res.media
	emit(s.staged.event(LoadOpened))
}

// take hands over the staged load once it is committed to a generation the
// picture owner has reached (requested); the caller then owns it.
func (s *loadSwitch) take(commit *loadCommit, requested uint64) *loadedMedia {
	if s.staged == nil || commit == nil || commit.seq != s.staged.seq || requested < commit.generation {
		return nil
	}
	m := s.staged
	s.staged = nil
	return m
}

// close cancels a loader in flight and frees what is staged or queued.
func (s *loadSwitch) close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.staged.close()
	s.staged = nil
	go func() {
		s.wg.Wait()
		select {
		case res := <-s.done:
			res.media.close()
		default:
		}
	}()
}

// poke wakes a parked picture worker (a control request or result arrived).
// A wake while it is not parked only makes its next park return early.
func (p *pictureState) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// publishBlack puts a cleared (black) field slot in the mailbox for
// generation at pts ns: the render thread takes it as the generation's
// first picture, so the beam shows black, as with no picture, until the
// new file's first frame. False once ctx ends.
func (p *pictureState) publishBlack(ctx context.Context, d *gpu.Device, generation uint64, pts int64) bool {
	var slot *pictureSlot
	index := -1
	for slot == nil {
		if ctx.Err() != nil {
			return false
		}
		slot, index = p.claim()
		if slot == nil { // slots are freed by the render thread
			p.park(ctx, generation, p.paused.Load(), math.MaxInt64, parkSlot)
		}
	}
	slot.texture.Clear(0, 0, 0, 1)
	if slot.halo != nil {
		slot.halo.Clear(0, 0, 0, 1)
	}
	if err := picture.Wait(ctx, d, func() (bool, error) {
		idle, err := slot.texture.PollIdle()
		if idle && err == nil && slot.halo != nil {
			idle, err = slot.halo.PollIdle()
		}
		return idle, err
	}); err != nil {
		p.abandon(index)
		return ctx.Err() == nil
	}
	p.ready(index, pts, generation)
	slot.transition = true // published with the mailbox below
	for !p.publish(index) {
		if p.seekGeneration.Load() != generation { // a newer seek: not needed
			p.abandon(index)
			return true
		}
		if !p.park(ctx, generation, p.paused.Load(), math.MaxInt64, parkMailbox) {
			return false
		}
	}
	return true
}

// waitTaken parks until the render thread has emptied the mailbox (taken
// the black picture, or dropped it for a newer seek). While paused the
// render thread still takes a generation's first picture, which the
// black one is.
func (p *pictureState) waitTaken(ctx context.Context) bool {
	for !p.mailboxEmpty() {
		if !p.park(ctx, p.seekGeneration.Load(), p.paused.Load(), math.MaxInt64, parkMailbox) {
			return false
		}
	}
	return true
}
