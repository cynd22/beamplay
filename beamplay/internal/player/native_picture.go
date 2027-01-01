package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/signal"
	"beamplay/internal/subs"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func (r *NativeRenderer) picture(ctx context.Context, d *gpu.Device, p *pictureState, w, h int, metadata chan<- renderPlanUpdate, setup <-chan []pictureSetup, status chan<- Status) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer r.pictureLive.Store(nil)
	o := &pictureWorker{r: r, ctx: ctx, d: d, p: p, w: w, h: h, metadata: metadata, setup: setup, status: status}
	decoder, err := media.OpenWithOptions(r.Path, media.OpenOptions{ColorProfile: r.Config.ColorProfile})
	if err != nil {
		r.mediaFailed(status, err.Error())
		return
	}
	o.decoder = decoder
	defer func() {
		if d.Failed() {
			o.decoder.Quarantine()
		} else {
			o.decoder.Close()
		}
	}()
	if !o.handshake() || !o.loadGuest() {
		return
	}
	// One tube-line texture per distinct size (A/B variants may differ in
	// tube_lines or fit); the field slots are output-sized for every variant.
	o.tex, err = picture.NewTextures(d, o.setups, w, h)
	defer func() { o.tex.Close() }()
	if err != nil {
		r.mediaFailed(status, err.Error())
		return
	}
	o.native = o.tex.Natives[0]
	o.publishFile()
	o.subtitles = openSubtitles(os.Stderr, d, o.decoder, o.path, r.subtitleOptions(), o.meta, o.subW, o.subH)
	defer func() { o.subtitles.close() }()
	r.subTrack.Store(int32(o.subtitles.shownTrack() + 1))
	o.subSwitcher = newLoadedSubSwitcher(ctx, o.path, o.tracks, o.meta, o.decoder, o.r.subtitleOptions())
	o.subSwitcher.wake = p.poke
	defer func() { o.subSwitcher.close() }()
	// The playing file's plans, as the render thread made them (pure), to
	// tell whether a loaded file needs the render thread to adopt new plans.
	o.cfgs = r.variants()
	o.plans, _ = planVariantsWithDecay(o.cfgs, o.meta, w, h, r.DecaySweep)
	o.loads = newLoadSwitch(ctx, openLoad, p.poke)
	defer func() { o.loads.close() }()
	defer func() {
		if o.prepared != nil {
			o.prepared.tex.Close()
		}
	}()
	if a, ok := o.openAudio(); ok {
		defer a.CloseAsync()
	}
	defer o.closeFrames()
	o.first = true
	r.pictureLive.Store(p)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		o.serveRequests()
		if requested := p.seekGeneration.Load(); requested != o.generation {
			if !o.seek(requested) {
				return
			}
		}
		if !o.first && o.atEOF && o.eof == nil && o.playbackComplete() {
			o.eof = &mediaState{message: "END OF FILE - ESC QUITS", endSeconds: playbackEnd(o.frame.Metadata(), o.meta).Seconds()}
			if o.r.media.CompareAndSwap(nil, o.eof) {
				o.r.publish(o.status, Status{Message: o.eof.message, Notification: true})
			}
		}
		if p.paused.Load() && !o.first {
			p.park(ctx, o.generation, true, math.MaxInt64, 0)
			continue
		}
		if o.frame == nil && o.noPicture {
			// Nothing to show for this generation: wait for a seek or load
			// (the loop above handles those), never return.
			p.park(ctx, o.generation, p.paused.Load(), math.MaxInt64, 0)
			continue
		}
		if o.frame == nil {
			show, ok := o.decodeFirst()
			if !ok {
				return
			}
			if !show {
				continue
			}
		}
		changed, ok := o.advance()
		if !ok {
			return
		}
		if !changed {
			o.idle()
			continue
		}
		if !o.deliver() {
			return
		}
	}
}

// pictureWorker is the picture owner's state (picture): the playing file,
// its decoder, textures and subtitles, and the frames around the render
// thread's wanted time. Only the picture owner's goroutine touches it.
type pictureWorker struct {
	r        *NativeRenderer
	ctx      context.Context
	d        *gpu.Device
	p        *pictureState
	w, h     int
	metadata chan<- renderPlanUpdate
	setup    <-chan []pictureSetup
	status   chan<- Status

	decoder   *media.Decoder
	meta      media.Metadata
	setups    []pictureSetup
	spec      pictureSetup
	specIndex int
	tex       *picture.Textures
	native    *gpu.Texture
	// Subtitles are drawn into whichever texture the picture is rendered to
	// last before the signal stage: the tube-line image when scanlines are on
	// (so text gets scanlines, mask and beam like burned-in subs on a TV),
	// else the picture rectangle of the field image itself (subtitleSize).
	path        string
	subW, subH  int
	tracks      *MediaTracks
	subtitles   *pictureSubs
	subSwitcher *subSwitch
	cfgs        []config.Config
	plans       []variantPlan
	loads       *loadSwitch
	// A live look prepared and reported, waiting for the seek generation
	// that carries it (look.go); its textures are ours until installed.
	prepared *preparedLook
	// debandFailed is the deband failure already logged (reportDeband).
	debandFailed string

	frame, next *media.Frame
	generation  uint64
	first       bool
	// atEOF: the decoder returned io.EOF for the lookahead, so frame is the
	// last picture; it is not asked again until a seek. eof is the status
	// stored after playback completes, cleared by a seek back.
	atEOF bool
	// completionSeek preserves EOF for explicit end seeks and redraws of a completed still.
	completionSeek bool
	// noPicture: this generation has no frame at all (a file with no video
	// frame left even from its start); the worker waits for the next seek.
	noPicture bool
	eof       *mediaState
}

// handshake publishes the opened file's metadata to the render thread and
// takes the picture setups it plans. False when ctx ended first.
func (o *pictureWorker) handshake() bool {
	o.meta = o.decoder.Metadata()
	o.r.durationBits.Store(math.Float64bits(o.meta.Duration.Seconds()))
	select {
	case o.metadata <- renderPlanUpdate{meta: o.meta}:
	case <-o.ctx.Done():
		return false
	}
	select {
	case o.setups = <-o.setup:
	case <-o.ctx.Done():
		return false
	}
	o.spec, o.specIndex = o.setups[0], 0
	return true
}

// loadGuest loads the guest shader (play --guest), if any. False after a
// media error.
func (o *pictureWorker) loadGuest() bool {
	r := o.r
	if r.Guest != "" {
		text, e := signal.LoadGuest(r.Guest, r.GuestLUT)
		if e == nil {
			e = o.d.LoadGuest(text)
		}
		if e != nil {
			r.mediaFailed(o.status, e.Error())
			return false
		}
	}
	return true
}

// publishFile publishes the launch file's absolute path and tracks and sets
// the subtitle size for the first setup.
func (o *pictureWorker) publishFile() {
	r := o.r
	path := r.Path
	if abs, e := filepath.Abs(path); e == nil {
		path = abs
	}
	o.path = path
	launched := path // path changes with a load; the published copy never does
	r.file.Store(&launched)
	o.subW, o.subH = subtitleSize(o.spec)
	o.tracks = publishTracks(o.decoder)
	o.tracks.SidecarSubtitle = subs.ExternalFile(o.path, r.Subtitles)
	r.tracks.Store(o.tracks)
}

// openAudio opens the launch file's audio owner (AudioFactory). ok: it
// opened, and picture closes a when it returns.
func (o *pictureWorker) openAudio() (a Audio, ok bool) {
	r, p := o.r, o.p
	if r.AudioFactory == nil {
		return nil, false
	}
	a, e := r.AudioFactory(r.Path)
	if e != nil {
		fmt.Fprintf(os.Stderr, "event=audio_failed err=%q\n", e)
		r.publish(o.status, Status{Message: "AUDIO: " + e.Error()})
		return nil, false
	}
	p.audio.Store(&audioHolder{a})
	r.controlAudio.Store(p.audio.Load())
	return a, true
}

// closeFrames releases the held frames as picture returns (quarantined if
// the device failed).
func (o *pictureWorker) closeFrames() {
	if o.frame != nil {
		if o.d.Failed() {
			o.frame.Quarantine()
		} else {
			o.frame.Close()
		}
	}
	if o.next != nil {
		if o.d.Failed() {
			o.next.Quarantine()
		} else {
			o.next.Close()
		}
	}
}

// loadCfgs are the presets a loader plans for: a prepared look is
// installed at a seek generation before any load commits (the input thread
// refuses a load while a look is in flight, and the reverse).
func (o *pictureWorker) loadCfgs() []config.Config {
	if o.prepared != nil {
		return o.prepared.set.cfgs
	}
	return o.cfgs
}

// serveRequests steps the control socket's load, look and sub_track
// requests: between source frames, never blocking.
func (o *pictureWorker) serveRequests() {
	r, d, p := o.r, o.d, o.p
	// A load request or a finished loader (load.go): between source
	// frames, never blocking. The swap itself waits for the seek
	// generation the input thread commits the load to.
	if req := r.loadRequest.Swap(nil); req != nil || o.loads.pending() {
		env := loadEnv{cfgs: o.loadCfgs(), decay: r.DecaySweep, w: o.w, h: o.h, colorProfile: r.Config.ColorProfile, subs: r.subtitleOptions(), variant: o.specIndex, log: os.Stderr}
		if holder := p.audio.Load(); holder != nil {
			env.audio, _ = holder.player.(fileAudio)
		}
		o.loads.step(req, r.loadCommit.Load(), env, r.emitLoad)
	}
	// A look request (look.go): planned between source frames, one at a
	// time (a newer one waits until the prepared one is installed).
	if o.prepared == nil {
		if req := r.lookRequest.Swap(nil); req != nil {
			o.prepared = r.prepareLook(req, func(c config.Config) (variantPlan, error) {
				return planVariantWithDecay(c, o.meta, o.w, o.h, r.DecaySweep)
			}, o.setups,
				func(s []pictureSetup) (*picture.Textures, error) { return picture.NewTextures(d, s, o.w, o.h) })
		}
	}
	// A sub_track request or a finished track load: between source
	// frames, so the next picture draws with the new track.
	if req := r.subRequest.Swap(nil); req != nil || len(o.subSwitcher.done) > 0 {
		o.subtitles = o.subSwitcher.step(o.subtitles, req, subEnv{log: os.Stderr, decoder: o.decoder, overlay: d.NewOverlay, w: o.subW, h: o.subH,
			shown: func(track int) {
				r.subTrack.Store(int32(track + 1))
				if o.frame != nil { // drawn with the old track (paused: on screen until redrawn)
					r.redraw.Store(&stillRedraw{o.generation, o.frame.Metadata().Timestamp.Seconds()})
				}
			},
			failed: func(msg string) { r.publish(o.status, Status{Message: msg, Notification: true}) }})
	}
}

// seek starts seek generation requested: it drops the held frames, installs
// a live look or a committed load that carries it, switches the A/B
// variant, and seeks the decoder. False when picture must return.
func (o *pictureWorker) seek(requested uint64) bool {
	r, p := o.r, o.p
	o.completionSeek = o.eof != nil && o.frame != nil && p.seekNS.Load() >= int64(o.frame.Metadata().Timestamp)
	o.atEOF, o.noPicture = false, false
	if o.eof != nil {
		r.media.CompareAndSwap(o.eof, nil)
		o.eof = nil
	}
	if o.frame != nil {
		o.frame.Close()
		o.frame = nil
	}
	if o.next != nil {
		o.next.Close()
		o.next = nil
	}
	// A live look: from this generation on the pictures are drawn
	// with it (the render thread adopts it with the first of them).
	if o.prepared != nil && p.seekLook.Load() == o.prepared.set {
		o.cfgs, o.plans, o.setups = o.prepared.set.cfgs, o.prepared.set.plans, o.prepared.setups
		if o.prepared.tex != nil {
			o.prepared.tex.Looks.AdoptDeflicker(o.tex.Looks)
			o.tex.Close()
			o.tex = o.prepared.tex
		}
		o.prepared = nil
		o.spec, o.specIndex, o.native = o.setups[0], 0, o.tex.Natives[0]
		o.d.ResetDeband() // a deband that failed tries again with the new look
		o.r.publishDeband(o.debandFailed, "")
		o.debandFailed = ""
		fmt.Fprintf(os.Stderr, "event=look generation=%d path=%q signal=%t svideo=%t diffusion=%g halation=%t scanlines=%t lines=%d deflicker=%g deband=%t\n", requested, p.seekLook.Load().path, o.spec.Signal.On, o.spec.Signal.SVideo, o.spec.Glass.Diffusion, o.spec.Glass.Halation, o.spec.Scanlines, o.spec.Lines, o.spec.Deflicker, o.spec.Deband.On())
		o.fitSubtitles()
	}
	if l := o.loads.take(r.loadCommit.Load(), requested); l != nil {
		if !o.swapIn(l, requested) {
			return false
		}
		o.tex.Looks.ForgetDeflicker() // another file: its flicker is its own
		o.d.ResetDeband()             // and its format may deband where this one failed
		o.r.publishDeband(o.debandFailed, "")
		o.debandFailed = ""
	}
	// A/B: switch the picture pass with the seek; subtitles are
	// reopened only if the variant draws them at another size.
	if v := int(p.seekVariant.Load()); v != o.specIndex && v >= 0 && v < len(o.setups) {
		o.spec, o.specIndex, o.native = o.setups[v], v, o.tex.Natives[v]
		fmt.Fprintf(os.Stderr, "event=look variant=%d signal=%t svideo=%t diffusion=%g halation=%t\n", v, o.spec.Signal.On, o.spec.Signal.SVideo, o.spec.Glass.Diffusion, o.spec.Glass.Halation)
		o.fitSubtitles()
	}
	o.tex.Looks.ResetDeflicker() // a seek, look or load: no history at a new spot
	if err := o.decoder.Seek(time.Duration(p.seekNS.Load())); err != nil {
		r.mediaFailed(o.status, err.Error())
		return false
	}
	o.generation = requested
	o.first = true
	return true
}

// fitSubtitles follows a new spec's subtitle size: the switched track is
// resized (keeping the client's track and its events), else the file's
// subtitles are reopened at the new size.
func (o *pictureWorker) fitSubtitles() {
	if sw, sh := subtitleSize(o.spec); sw != o.subW || sh != o.subH {
		o.subW, o.subH = sw, sh
		if o.subSwitcher.switched { // keep the client's track (and its events)
			o.subtitles.resize(o.subW, o.subH)
		} else {
			o.subtitles.close()
			o.subtitles = openSubtitles(os.Stderr, o.d, o.decoder, o.path, o.r.subtitleOptions(), o.meta, o.subW, o.subH)
			o.r.subTrack.Store(int32(o.subtitles.shownTrack() + 1))
		}
	}
}

// swapIn makes a committed load the playing file at generation gen
// (between source frames; frame and next are already closed): black
// first, then the render thread adopts any changed plans, then the
// decoder, textures, subtitles, tracks and audio are swapped. False when
// the picture owner must stop (ctx ended, or a texture allocation failed).
func (o *pictureWorker) swapIn(l *loadedMedia, gen uint64) bool {
	r, d, p, ctx := o.r, o.d, o.p, o.ctx
	o.completionSeek = false
	defer l.close() // whatever was not handed over
	started := time.Now()
	if !p.publishBlack(ctx, d, gen, p.seekNS.Load()) {
		return false
	}
	nextSetups := make([]pictureSetup, len(l.variants))
	for i := range l.variants {
		nextSetups[i] = l.variants[i].setup
	}
	change := renderPlanChange(o.plans, l.variants, o.meta, l.meta)
	if change != "" {
		// With black on screen, hand over the loader's immutable plans.
		// The reply acknowledges adoption before any new picture is drawn.
		if !p.waitTaken(ctx) {
			return false
		}
		lines := make([]string, len(l.variants))
		for i, v := range l.variants {
			lines[i] = planLogLine(i, len(o.cfgs), o.cfgs[i], l.meta, v)
		}
		select {
		case o.metadata <- renderPlanUpdate{meta: l.meta, variants: l.variants, setups: nextSetups, logLines: lines}:
		case <-ctx.Done():
			return false
		}
		select {
		case nextSetups = <-o.setup:
		case <-ctx.Done():
			return false
		}
	}
	if textureLayoutChanged(o.setups, nextSetups) {
		t, e := picture.NewTextures(d, nextSetups, o.w, o.h)
		if e != nil {
			t.Close()
			r.mediaFailed(o.status, e.Error())
			return false
		}
		o.tex.Close()
		o.tex = t
	}
	o.subtitles.close()
	o.subSwitcher.close()
	old := o.decoder
	o.decoder, o.meta, o.setups, o.plans, o.path, o.tracks = l.decoder, l.meta, nextSetups, l.variants, l.path, l.tracks
	l.decoder = nil
	if d.Failed() {
		old.Quarantine()
	} else {
		old.Close()
	}
	if o.specIndex >= len(o.setups) {
		o.specIndex = 0
	}
	o.spec, o.native = o.setups[o.specIndex], o.tex.Natives[o.specIndex]
	o.subW, o.subH = subtitleSize(o.spec)
	o.subtitles = l.subs.install(os.Stderr, d.NewOverlay)
	l.subs = nil
	if o.subtitles != nil && (l.subW != o.subW || l.subH != o.subH) {
		o.subtitles.resize(o.subW, o.subH)
	}
	r.tracks.Store(o.tracks)
	r.subTrack.Store(int32(o.subtitles.shownTrack() + 1))
	r.durationBits.Store(math.Float64bits(o.meta.Duration.Seconds()))
	r.file.Store(&l.path)
	o.subSwitcher = newLoadedSubSwitcher(ctx, o.path, o.tracks, o.meta, o.decoder, o.r.subtitleOptions())
	o.subSwitcher.wake = p.poke
	if holder := p.audio.Load(); holder != nil {
		if fa, ok := holder.player.(fileAudio); ok && l.useAudio {
			if e := fa.SwitchFile(o.path, l.audio, l.audioTrack, gen); e != nil {
				fmt.Fprintf(os.Stderr, "event=audio_failed path=%q err=%q\n", o.path, e)
			}
			l.audio = nil
		}
	} else if r.AudioFactory != nil { // the launch file's audio never opened
		if a, e := r.AudioFactory(o.path); e != nil {
			fmt.Fprintf(os.Stderr, "event=audio_failed err=%q\n", e)
		} else {
			p.audio.Store(&audioHolder{a})
			r.controlAudio.Store(p.audio.Load())
		}
	}
	fmt.Fprintf(os.Stderr, "event=load seq=%d path=%q start=%.3f duration=%.3f source=%s size=%dx%d replan=%q ms=%.1f\n", l.seq, o.path, float64(p.seekNS.Load())/1e9, o.meta.Duration.Seconds(), o.meta.FrameRate, o.meta.Width, o.meta.Height, change, millis(time.Since(started)))
	r.emitLoad(l.event(LoadSwapped))
	return true
}

// decodeFirst decodes this generation's first frame (the last picture for
// a seek at or past the end). show: there is a frame; !show with ok: there
// is none, so the worker waits for a seek; !ok: picture must return.
func (o *pictureWorker) decodeFirst() (show, ok bool) {
	r, p := o.r, o.p
	var err error
	o.frame, err = o.decoder.Next()
	if err == io.EOF {
		// A seek (or --start, or a load's start) at or past the end:
		// the decoder dropped every frame before the target. Show
		// the last picture instead, as playing to the end does.
		o.frame, err = lastFrame(o.ctx, o.decoder, time.Duration(p.seekNS.Load()))
		if err == nil {
			o.next, o.atEOF, o.completionSeek = nil, true, true
		}
	}
	if err != nil {
		if err != io.EOF {
			if o.ctx.Err() == nil {
				r.mediaFailed(o.status, err.Error())
			}
			return false, false
		}
		// No video frame anywhere: say so, and keep serving seeks.
		o.eof = &mediaState{message: "END OF FILE - ESC QUITS"}
		r.media.Store(o.eof)
		r.publish(o.status, Status{Message: o.eof.message, Notification: true})
		o.noPicture = true
		return false, true
	}
	return true, true
}

// advance decodes ahead to the newest frame due by the render thread's
// wanted time. changed: frame is new (or this generation's first) and must
// be drawn; !ok: picture must return.
func (o *pictureWorker) advance() (changed, ok bool) {
	changed = o.first
	// Drawing ahead is for the pictures that follow. The first one of a
	// start or seek is shown at once, even paused: it must be the one asked
	// for, not its successor.
	due := o.p.wanted.Load()
	if !o.first {
		due += o.p.lead.Load()
	}
	for {
		if o.next == nil {
			if o.atEOF {
				break
			}
			var err error
			o.next, err = o.decoder.Next()
			if err == io.EOF {
				o.next, o.atEOF = nil, true
				break
			}
			if err != nil {
				o.r.mediaFailed(o.status, err.Error())
				return changed, false
			}
		}
		if int64(o.next.Metadata().Timestamp) > due {
			break
		}
		o.frame.Close()
		o.frame = o.next
		o.next = nil
		changed = true
	}
	return changed, true
}

// playbackEnd includes the last picture's display duration, even when the
// container omits duration. The container may also describe a longer audio tail.
func playbackEnd(frame media.FrameMetadata, meta media.Metadata) time.Duration {
	duration := frame.Duration
	if duration <= 0 && meta.FrameRate.Num > 0 && meta.FrameRate.Den > 0 {
		duration = time.Duration(float64(time.Second) / meta.FrameRate.Float64())
	}
	return max(meta.Duration, frame.Timestamp+duration)
}

func (o *pictureWorker) playbackComplete() bool {
	if o.completionSeek {
		return true
	}
	if o.frame == nil {
		return false
	}
	end := playbackEnd(o.frame.Metadata(), o.meta)
	if o.p.wanted.Load() < int64(end) {
		return false
	}
	if holder := o.p.audio.Load(); holder != nil {
		return audioTailComplete(holder.player.Status(), o.generation, float64(o.p.wanted.Load())/float64(time.Second))
	}
	return true
}

// Decoder EOF can precede the last audible sample by a whole queued buffer.
// Use the audio owner's clock and remaining latency to find that sample's due
// time. A failed optional audio device must not prevent video completion.
func audioTailComplete(s audio.PlaybackStatus, generation uint64, position float64) bool {
	if s.Error != "" {
		return true
	}
	if !s.Ready {
		return false
	}
	if !s.HasAudio {
		return true
	}
	if s.Generation != generation || !s.EOF {
		return false
	}
	return position >= s.AudioPTS+s.Latency.Seconds()*s.Ratio
}

// idle parks the worker until the next frame is due (or a seek or pause).
func (o *pictureWorker) idle() {
	// Sleep until the next frame is due (or a seek/pause), not 1 ms.
	due := int64(math.MaxInt64)
	if o.next != nil {
		due = int64(o.next.Metadata().Timestamp) - o.p.lead.Load()
	} else if o.atEOF && o.eof == nil && o.frame != nil {
		end := int64(playbackEnd(o.frame.Metadata(), o.meta))
		if o.p.wanted.Load() < end {
			due = end
		}
	}
	o.p.park(o.ctx, o.generation, o.p.paused.Load(), due, 0)
}

// deliver draws frame into a free slot and publishes it in the mailbox for
// the render thread. False when picture must return.
func (o *pictureWorker) deliver() bool {
	r, ctx, d, p, frame := o.r, o.ctx, o.d, o.p, o.frame
	var err error
	var slot *pictureSlot
	var index int
	for slot == nil {
		select {
		case <-ctx.Done():
			return false
		default:
		}
		slot, index = p.claim()
		if slot == nil { // slots are freed by the render thread
			p.park(ctx, o.generation, p.paused.Load(), math.MaxInt64, parkSlot)
		}
	}
	if err = picture.Wait(ctx, d, func() (bool, error) { return slot.texture.PollIdle() }); err != nil {
		return false
	}
	// A single look with halation off never samples a halo. Leave the
	// preallocated live-look texture idle until a look actually needs it.
	halo := slot.halo
	if len(o.setups) == 1 && !o.spec.Glass.Halation {
		halo = nil
	}
	var overlay *gpu.Overlay
	o.tex.Looks.FrameAt(frame.Metadata().Timestamp)
	overlay, err = o.subtitles.prepare(os.Stderr, frame.Metadata().Timestamp)
	if err == nil {
		err = drawPicture(ctx, d, slot.texture, halo, o.tex.Looks, o.spec, o.specIndex, o.native, o.tex.BlurFor(o.spec, o.native), frame.AVFrame(), overlay, p.tune.Load())
	}
	if err != nil && ctx.Err() != nil {
		return false // Esc during the render: not a picture failure
	}
	if err != nil {
		r.publish(o.status, Status{Message: err.Error(), Fatal: true})
		o.decoder.Quarantine()
		frame.Quarantine()
		return false
	}
	failed := reportDeband(os.Stderr, d, o.spec.Deband.On(), o.debandFailed)
	o.r.publishDeband(o.debandFailed, failed) // status source.deband_error
	o.debandFailed = failed
	if err = picture.Wait(ctx, d, func() (bool, error) {
		idle, err := slot.texture.PollIdle()
		if idle && err == nil && halo != nil {
			idle, err = halo.PollIdle()
		}
		return idle, err
	}); err != nil {
		return false
	}
	if r.Looks {
		top := -1
		if overlay != nil {
			_, _, _, _, parts := o.subtitles.renderer.Overlay()
			top = subtitleTop(o.spec, parts)
		}
		slot.texture.SetSubtitleTop(top)
	}
	p.ready(index, int64(frame.Metadata().Timestamp), o.generation)
	for !p.publish(index) {
		if p.seekGeneration.Load() != o.generation {
			p.abandon(index)
			slot = nil
			break
		}
		// The render thread empties the mailbox at its next cycle.
		if !p.park(ctx, o.generation, p.paused.Load(), math.MaxInt64, parkMailbox) {
			return false
		}
	}
	if slot == nil {
		return true
	}
	o.first = false
	return true
}
