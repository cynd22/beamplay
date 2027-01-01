package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

func (r *NativeRenderer) subtitleOptions() subs.Options {
	o := r.Subtitles
	o.Style, o.Font = r.Config.SubtitleStyle, r.Config.SubtitleFont
	return o
}

// pictureSubs is the picture owner's subtitle state: libass fed by the
// decoder's demux, drawn at each new picture's PTS into a GPU overlay that
// libplacebo blends onto the picture render (before scanlines and beam).
type pictureSubs struct {
	decoder  *media.Decoder
	renderer *subs.Renderer // nil: switched off by a control client
	overlay  *gpu.Overlay
	failed   bool
	// track is the embedded track shown (index among subtitle streams),
	// subs.SidecarTrack for an external script, -1 for none.
	track int
}

// openSubtitles chooses and opens a subtitle source. Subtitles are never
// fatal: any problem is logged and playback continues without them.
// frameW x frameH is the render rectangle the overlay is drawn into.
func openSubtitles(log io.Writer, d *gpu.Device, decoder *media.Decoder, path string, o subs.Options, meta media.Metadata, frameW, frameH int) *pictureSubs {
	return chooseSubtitles(context.Background(), log, decoder, path, o, meta, frameW, frameH).install(log, d.NewOverlay)
}

// chosenSubs is a subtitle renderer chosen and built for a decoder but not
// yet given an overlay or attached to the decoder's demux: the part of
// opening that needs no GPU, so a load can do it off the picture owner.
type chosenSubs struct {
	decoder  *media.Decoder
	renderer *subs.Renderer
	stream   int // demux stream feeding renderer
	track    int // embedded track index, subs.SidecarTrack for a script
}

// chooseSubtitles picks the source as startup does (subs.Choose: --no-subs,
// --sub, --sub-track, a sidecar script next to path, the default ASS track)
// and builds its renderer with the file's attachments as fonts. An
// explicitly chosen text track that is not ASS (SRT, WebVTT, mov_text) is
// read through its own demuxer as a live switch does (subs.LoadTrack). nil
// means no subtitles (logged).
func chooseSubtitles(ctx context.Context, log io.Writer, decoder *media.Decoder, path string, o subs.Options, meta media.Metadata, frameW, frameH int) *chosenSubs {
	streams, err := decoder.SubtitleStreams()
	if err != nil {
		fmt.Fprintf(log, "event=subtitles source=none error=%q\n", err)
		return nil
	}
	storageW, storageH, _ := meta.DisplayGeometry()
	cfg := subs.Config{FrameWidth: frameW, FrameHeight: frameH, StorageWidth: storageW, StorageHeight: storageH, VideoMatrix: meta.Color.Matrix, VideoRange: meta.Color.Range, Style: o.Style, Font: o.Font}
	if !o.Disabled && o.File == "" && o.HasTrack && o.Track >= 0 && o.Track < len(streams) && !streams[o.Track].ASS && subs.Switchable(streams[o.Track]) == nil {
		s := streams[o.Track]
		r, err := subs.LoadTrack(ctx, path, s, nil, cfg)
		if err != nil {
			fmt.Fprintf(log, "event=subtitles source=none error=%q\n", err)
			return nil
		}
		fmt.Fprintf(log, "event=subtitles source=embedded track=%d stream=%d codec=%s lang=%q title=%q reason=%q fonts=%d frame=%dx%d storage=%dx%d color=%q tracks=%s\n", s.Index, s.Stream, s.Codec, s.Language, s.Title, "sub_track", r.Fonts(), frameW, frameH, storageW, storageH, r.ColorNote(), subs.Describe(streams))
		return &chosenSubs{decoder: decoder, renderer: r, stream: s.Stream, track: s.Index}
	}
	sidecar := ""
	if !o.Disabled && o.File == "" && (!o.HasTrack || o.Track == subs.SidecarTrack) {
		sidecar = subs.FindSidecar(path)
	}
	choice, err := subs.Choose(streams, sidecar, o)
	if err != nil {
		fmt.Fprintf(log, "event=subtitles source=none error=%q tracks=%s\n", err, subs.Describe(streams))
		return nil
	}
	if choice.Source == "none" {
		fmt.Fprintf(log, "event=subtitles source=none reason=%q tracks=%s\n", choice.Reason, subs.Describe(streams))
		return nil
	}
	attachments, err := decoder.Attachments()
	if err != nil {
		fmt.Fprintf(log, "event=subtitles attachments_error=%q\n", err)
	}
	r, err := subs.Open(choice, attachments, cfg)
	if err != nil {
		fmt.Fprintf(log, "event=subtitles source=none error=%q\n", err)
		return nil
	}
	switch choice.Source {
	case "embedded":
		s := choice.Stream
		fmt.Fprintf(log, "event=subtitles source=embedded track=%d stream=%d codec=%s lang=%q title=%q reason=%q fonts=%d frame=%dx%d storage=%dx%d color=%q tracks=%s\n", s.Index, s.Stream, s.Codec, s.Language, s.Title, choice.Reason, r.Fonts(), frameW, frameH, storageW, storageH, r.ColorNote(), subs.Describe(streams))
	default:
		fmt.Fprintf(log, "event=subtitles source=file path=%q reason=%q events=%d fonts=%d frame=%dx%d storage=%dx%d color=%q tracks=%s\n", choice.File, choice.Reason, r.Events(), r.Fonts(), frameW, frameH, storageW, storageH, r.ColorNote(), subs.Describe(streams))
	}
	c := &chosenSubs{decoder: decoder, renderer: r, stream: -1, track: subs.SidecarTrack}
	if choice.Source == "embedded" {
		c.stream, c.track = choice.Stream.Stream, choice.Stream.Index
	}
	return c
}

// install gives the renderer its overlay and attaches it to the decoder's
// demux (picture owner). nil stays nil; a failed overlay is logged.
func (c *chosenSubs) install(log io.Writer, newOverlay func() (*gpu.Overlay, error)) *pictureSubs {
	if c == nil {
		return nil
	}
	overlay, err := newOverlay()
	if err != nil {
		c.renderer.Close()
		fmt.Fprintf(log, "event=subtitles source=none error=%q\n", err)
		return nil
	}
	if fn, ctx := c.renderer.Sink(); fn != nil && c.stream >= 0 {
		c.decoder.SetSubtitleSink(c.stream, fn, ctx)
	}
	return &pictureSubs{decoder: c.decoder, renderer: c.renderer, overlay: overlay, track: c.track}
}

// close frees a renderer that was never installed.
func (c *chosenSubs) close() {
	if c != nil && c.renderer != nil {
		c.renderer.Close()
	}
}

// prepare renders subtitles for a picture at media time t and uploads them
// when they changed. It returns the overlay to composite (nil: none).
// A device loss is returned; other upload errors switch subtitles off.
func (p *pictureSubs) prepare(log io.Writer, t time.Duration) (*gpu.Overlay, error) {
	if p == nil || p.failed || p.renderer == nil {
		return nil, nil
	}
	if p.renderer.Render(t) {
		atlas, w, h, rows, parts := p.renderer.Overlay()
		var err error
		if p.renderer.AtlasChanged() {
			err = p.overlay.Update(atlas, w, h, rows, parts)
		} else {
			err = p.overlay.UpdateParts(parts)
		}
		if err != nil {
			if err == gpu.ErrDeviceLost {
				return nil, err
			}
			fmt.Fprintf(log, "event=subtitles disabled=true error=%q\n", err)
			p.failed = true
			return nil, nil
		}
	}
	return p.overlay, nil
}

// subtitleTop projects the first libass rectangle into output pixels. The
// margin rounds outward for the scanline spot and resampling; the whole
// top strip is reserved while a subtitle reaches it, whatever its x position.
func subtitleTop(spec pictureSetup, parts []float32) int {
	if len(parts) == 0 {
		return -1
	}
	y := parts[5]
	for i := 12; i < len(parts); i += 12 {
		y = min(y, parts[i+5])
	}
	pitch := 1.0
	if spec.Scanlines {
		pitch = spec.Rect.Pitch
	}
	top := float64(spec.Rect.Top) + (float64(spec.Window.Top)+float64(y)-3)*pitch
	return max(0, int(top))
}

// close detaches the demux sink before freeing libass, then the overlay.
func (p *pictureSubs) close() {
	if p == nil {
		return
	}
	p.decoder.SetSubtitleSink(-1, nil, nil)
	if p.renderer != nil {
		p.renderer.Close()
	}
	p.overlay.Close()
}

// shownTrack is the selection on screen, -1 for none, SidecarTrack for a script.
func (p *pictureSubs) shownTrack() int {
	if p == nil || p.renderer == nil {
		return -1
	}
	return p.track
}

// resize redraws the current track at another frame size (an A/B or
// compare variant with another subtitle size) without losing its events.
func (p *pictureSubs) resize(w, h int) {
	if p != nil && p.renderer != nil {
		p.renderer.Resize(w, h)
	}
}

// Live subtitle switching (control socket sub_track). The input thread only
// validates and stores a request (NativeRenderer.SwitchSubtitle); the
// picture owner picks it up between source frames (subSwitch.step), starts
// a loader goroutine that reads the new track's events through its own
// demuxer (subs.LoadTrack), and swaps the finished renderer in at a later
// source frame. Nothing here runs on the render thread; the picture owner
// does a sink re-attach and, the first time, an overlay allocation.

// StillRedraw is implemented by renderers that report a subtitle change
// made after the current picture was drawn (NativeRenderer.TakeRedraw).
type StillRedraw interface {
	TakeRedraw() (generation uint64, seconds float64, ok bool)
}

// redrawSlack seeks a redraw this far before the still's pts: the decoder
// returns the first frame at or after the target, so that is the still,
// not the next frame, whatever the float rounding of SeekSeconds.
const redrawSlack = .001

// redrawStill re-seeks to the paused still at seconds (drawn at generation)
// so a subtitle change made while paused shows on it. Playing, the
// next picture draws with the new track anyway; after a newer seek that
// seek's picture does; the A/B test owns seeking.
func (m *Model) redrawStill(generation uint64, seconds float64) {
	if !m.Safety.Paused || m.ab != nil || generation != m.SeekGeneration {
		return
	}
	m.SeekGeneration++
	m.SeekSeconds = max(0, seconds-redrawSlack)
}

// subRequest is a sub_track command: track -1 = off, subs.SidecarTrack = external script.
type subRequest struct{ track int }

// subLoad is a loader's result for request generation.
type subLoad struct {
	generation    uint64
	renderer      *subs.Renderer
	track, stream int
	w, h          int
	err           error
}

// subLoader builds a renderer for a track; subs.LoadTrack in production.
type subLoader func(ctx context.Context, s media.SubtitleStream, cfg subs.Config) (*subs.Renderer, error)

// subSwitch is the picture owner's side of switching. Only the picture
// owner calls its methods; loaders talk to it through done.
type subSwitch struct {
	ctx        context.Context
	load       subLoader
	streams    []media.SubtitleStream
	sidecar    string
	cfg        subs.Config // storage size and colour; frame size per load
	generation uint64
	cancel     context.CancelFunc
	done       chan subLoad
	wg         sync.WaitGroup
	// Set before the first request; a published result wakes a parked owner.
	wake func()
	// switched: a client chose a track (or off), so variant resizes keep
	// that choice instead of reopening the launch choice.
	switched bool
	// stop ends what the loaders share (the track reader), release frees
	// it once every loader is done; both optional.
	stop    context.CancelFunc
	release func()
}

type trackRead struct {
	done   chan struct{}
	tracks *subs.Tracks
	err    error
}

// trackStore shares one reader at idle I/O and lowest CPU priority (a whole
// 2 GB file can take ~17 s on the HDD). Switches share an in-flight read and
// retain a successful result; a later request retries a failed read. Only
// closing the store cancels its reader, so a new switch does not restart I/O.
type trackStore struct {
	ctx     context.Context
	read    func(context.Context) (*subs.Tracks, error)
	mu      sync.Mutex
	attempt *trackRead
	wg      sync.WaitGroup
}

func newTrackStore(ctx context.Context, read func(context.Context) (*subs.Tracks, error)) *trackStore {
	return &trackStore{ctx: ctx, read: read}
}

// get shares an in-flight or successful read. A later explicit request can
// retry a failed read; waiters on the old attempt still receive its error.
// Only the store's context cancels the shared reader.
func (s *trackStore) get(ctx context.Context) (*subs.Tracks, error) {
	s.mu.Lock()
	if s.attempt != nil {
		select {
		case <-s.attempt.done:
			if s.attempt.err != nil {
				s.attempt = nil
			}
		default:
		}
	}
	if s.attempt == nil {
		a := &trackRead{done: make(chan struct{})}
		s.attempt = a
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer close(a.done)
			lowerWorkerPriority()
			a.tracks, a.err = s.read(s.ctx)
			if a.err != nil && a.tracks != nil {
				a.tracks.Close()
				a.tracks = nil
			}
		}()
	}
	a := s.attempt
	s.mu.Unlock()
	select {
	case <-a.done:
		return a.tracks, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// close frees the tracks after the read has ended (cancel the store's ctx
// first). No get may be running.
func (s *trackStore) close() {
	s.wg.Wait()
	if s.attempt != nil && s.attempt.tracks != nil {
		s.attempt.tracks.Close()
		s.attempt.tracks = nil
	}
}

func newSubSwitch(ctx context.Context, load subLoader, streams []media.SubtitleStream, cfg subs.Config) *subSwitch {
	return &subSwitch{ctx: ctx, load: load, streams: streams, cfg: cfg, done: make(chan subLoad, 1)}
}

// subEnv is what installing a loaded track needs from the picture owner.
type subEnv struct {
	log     io.Writer
	decoder *media.Decoder
	overlay func() (*gpu.Overlay, error)
	// w, h is the subtitle frame size now (it may have changed while the
	// track loaded).
	w, h int
	// shown publishes the track on screen (-1 none); failed reports a
	// failed switch to the OSD/status message.
	shown  func(int)
	failed func(string)
}

// step applies a new request (req may be nil) and installs a finished load.
// It never blocks.
func (sw *subSwitch) step(cur *pictureSubs, req *subRequest, env subEnv) *pictureSubs {
	if req != nil {
		sw.switched = true
		sw.generation++
		if sw.cancel != nil {
			sw.cancel()
			sw.cancel = nil
		}
		switch {
		case req.track == -1:
			if cur != nil && cur.renderer != nil {
				env.decoder.SetSubtitleSink(-1, nil, nil)
				old := cur.renderer
				cur.renderer = nil
				go old.Close()
			}
			fmt.Fprintf(env.log, "event=subtitles source=none reason=%q\n", "sub_track off")
			env.shown(-1)
		case req.track < subs.SidecarTrack || req.track >= len(sw.streams) || (req.track == subs.SidecarTrack && sw.sidecar == ""):
			env.failed(fmt.Sprintf("SUBTITLES: no track %d", req.track))
		default:
			s := media.SubtitleStream{Index: subs.SidecarTrack, Stream: -1, Codec: "ass"}
			if req.track >= 0 {
				s = sw.streams[req.track]
			}
			cfg := sw.cfg
			cfg.FrameWidth, cfg.FrameHeight = env.w, env.h
			ctx, cancel := context.WithCancel(sw.ctx)
			sw.cancel = cancel
			generation := sw.generation
			sw.wg.Add(1)
			go func() {
				defer sw.wg.Done()
				started := time.Now()
				r, err := sw.load(ctx, s, cfg)
				l := subLoad{generation: generation, renderer: r, track: s.Index, stream: s.Stream, w: cfg.FrameWidth, h: cfg.FrameHeight, err: err}
				if err == nil {
					fmt.Fprintf(env.log, "event=subtitles_loaded track=%d codec=%s events=%d fonts=%d ms=%d\n", s.Index, s.Codec, r.Events(), r.Fonts(), time.Since(started).Milliseconds())
				}
				if ctx.Err() == nil {
					select {
					case sw.done <- l:
						if sw.wake != nil {
							sw.wake()
						}
						return
					case <-ctx.Done():
					}
				}
				if r != nil {
					r.Close()
				}
			}()
		}
	}
	var l subLoad
	select {
	case l = <-sw.done:
	default:
		return cur
	}
	if l.generation != sw.generation {
		if l.renderer != nil {
			go l.renderer.Close()
		}
		return cur
	}
	if sw.cancel != nil {
		sw.cancel()
		sw.cancel = nil
	}
	if l.err != nil {
		fmt.Fprintf(env.log, "event=subtitles switch_failed=true track=%d error=%q\n", l.track, l.err)
		env.failed("SUBTITLES: " + l.err.Error())
		return cur
	}
	if l.w != env.w || l.h != env.h {
		l.renderer.Resize(env.w, env.h)
	}
	if cur == nil {
		overlay, err := env.overlay()
		if err != nil {
			go l.renderer.Close()
			fmt.Fprintf(env.log, "event=subtitles switch_failed=true track=%d error=%q\n", l.track, err)
			env.failed("SUBTITLES: " + err.Error())
			return nil
		}
		cur = &pictureSubs{decoder: env.decoder, overlay: overlay}
	}
	// Attaching the new sink replaces the old one, so the old renderer is
	// unreferenced before it is freed (off this thread).
	fn, ctx := l.renderer.Sink()
	if err := env.decoder.SetSubtitleSink(l.stream, fn, ctx); err != nil {
		fmt.Fprintf(env.log, "event=subtitles live_feed_error=%q\n", err)
	}
	if old := cur.renderer; old != nil {
		go old.Close()
	}
	cur.renderer, cur.track, cur.failed = l.renderer, l.track, false
	source := "embedded"
	if l.track == subs.SidecarTrack {
		source = "file"
	}
	fmt.Fprintf(env.log, "event=subtitles source=%s track=%d stream=%d reason=%q frame=%dx%d\n", source, l.track, l.stream, "sub_track", env.w, env.h)
	env.shown(l.track)
	return cur
}

// close cancels a load in flight; loaders still running free what they
// built, and a result already queued is freed once they are all done.
func (sw *subSwitch) close() {
	if sw == nil {
		return
	}
	if sw.cancel != nil {
		sw.cancel()
	}
	if sw.stop != nil {
		sw.stop()
	}
	go func() {
		sw.wg.Wait()
		select {
		case l := <-sw.done:
			if l.renderer != nil {
				l.renderer.Close()
			}
		default:
		}
		if sw.release != nil {
			sw.release()
		}
	}()
}
