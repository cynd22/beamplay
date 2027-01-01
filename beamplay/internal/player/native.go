package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type NativeRenderer struct {
	// ShaderCachePath enables optional persistent compiled-shader reuse.
	ShaderCachePath                                  string
	panel                                            panelOutput
	Display                                          present.Display
	Config                                           config.Config
	Path, Guest, GuestLUT                            string
	AudioFactory                                     func(string) (Audio, error)
	Subtitles                                        subs.Options
	SlackSweep                                       *SlackSweep
	safeToClose                                      atomic.Bool
	cadence                                          pictureCadence
	controlAudio                                     atomic.Pointer[audioHolder]
	firstFrame                                       atomic.Bool
	fatal                                            atomic.Pointer[Status]
	clamped, skipped, clampSubmitted, clampCompleted atomic.Uint64
	// Per-interval maxima, reset when read by Diagnostics (one log row).
	gpuMaxNS, gpuLastNS, lockWaitMaxNS atomic.Uint64
	plan                               atomic.Pointer[PlanInfo]
	media                              atomic.Pointer[mediaState]
	// durationBits is the file's duration (float64 seconds), stored once by
	// the picture owner when the file opens; read by the control socket.
	durationBits atomic.Uint64
	// Control socket track switching: tracks is published by the picture
	// owner when the file opens; subRequest is the newest sub_track request
	// (input thread → picture owner); subTrack is the shown track + 1.
	tracks     atomic.Pointer[MediaTracks]
	subRequest atomic.Pointer[subRequest]
	subTrack   atomic.Int32
	// redraw is the picture owner's note that the still it drew (at that
	// generation and pts) predates a subtitle change; a paused input
	// thread re-seeks there so the still is redrawn.
	redraw atomic.Pointer[stillRedraw]
	// Control socket load (load.go): the newest request (input thread ->
	// picture owner), the input thread's commit, and the picture owner's
	// reports. pictureLive is the picture owner's state while its frame
	// loop runs (nil before and after), file the absolute path playing.
	loadSeq     atomic.Uint64
	loadRequest atomic.Pointer[LoadRequest]
	loadCommit  atomic.Pointer[loadCommit]
	loadOnce    sync.Once
	loadChannel chan LoadEvent
	pictureLive atomic.Pointer[pictureState]
	file        atomic.Pointer[string]
	// Looks enables live shader switching from the settings panel or control
	// socket during media playback: the halation images and the look pipelines are
	// prepared at startup, so a switch never allocates or compiles on the
	// render thread. lookRequest is the newest request (input thread ->
	// picture owner); answers go out on lookChannel.
	Looks bool
	// LookPath is the shader the run started on (play --look; "" = the
	// config alone) and LookUser the config under it, the base every live
	// look layers over (config.Layer); unset, the base is Config.
	LookPath string
	LookUser config.Config
	// Source is the source layer the run started with (play --source;
	// source.go) and SourceBase the launch look without it.
	Source        config.Source
	SourceBase    config.Config
	debandFailure atomic.Pointer[string]
	lookSeq       atomic.Uint64
	lookRequest   atomic.Pointer[lookRequest]
	lookOnce      sync.Once
	lookChannel   chan LookEvent

	// Blind A/B test: AB runs the session and Variants are its two presets
	// (A, B), switched at seek generations; Config must equal Variants[0] on
	// every key that cannot switch live (abLiveKeys in cmd/beamplay/ab.go).
	Variants []config.Config
	// CompareNames turns Variants into an open comparison: number keys pick
	// the preset, the OSD names it (beamplay compare).
	CompareNames []string
	DecaySweep   bool // pattern decay --clip: live uniform changes, no seek
	// StartSeconds seeks there before playback starts (compare --start).
	StartSeconds float64
	AB           *ABSession
}

// PlanInfo is the cadence chosen for the open file, published for logs.
type PlanInfo struct {
	Source             string
	Decode             string
	TargetCRTHz, CRTHz float64
	FPH                string
	Flashes            int
	Speed              float64
	Beam               bool
	Reason             string
}

func millis(d time.Duration) float64 { return float64(d) / 1e6 }

// mediaState is a sticky media outcome: an error stops the beam; end of
// file holds the navigation clock and replaces the status text. Playback
// never overwrites either; a seek back clears the end-of-file state.
type mediaState struct {
	message  string
	stopBeam bool
	// endSeconds is the completed file endpoint, when known.
	endSeconds float64
}

// mediaFailed records a terminal media error from either owner thread.
func (r *NativeRenderer) mediaFailed(status chan<- Status, err string) {
	r.media.Store(&mediaState{message: "MEDIA ERROR: " + err + " - ESC QUITS", stopBeam: true})
	r.publish(status, Status{Message: "MEDIA ERROR: " + err + " - ESC QUITS"})
}

// Plan returns the current file's cadence, or nil before metadata loads.
func (r *NativeRenderer) Plan() *PlanInfo { return r.plan.Load() }

type Diagnostics struct{ Clamped, ClampsSkipped, ClampSubmitted, ClampCompleted uint64 }

func (r *NativeRenderer) Diagnostics() Diagnostics {
	return Diagnostics{r.clamped.Load(), r.skipped.Load(), r.clampSubmitted.Load(), r.clampCompleted.Load()}
}

// RefreshTiming is measured with --gpu-time: since the previous
// TakeRefreshTiming call, the beam pass GPU time (max, last) and the longest
// wait for the global GPU-object lock in one refresh.
type RefreshTiming struct{ GPUMaxNS, GPULastNS, LockWaitMaxNS uint64 }

// TakeRefreshTiming returns and resets the per-interval maxima (one log row).
func (r *NativeRenderer) TakeRefreshTiming() RefreshTiming {
	return RefreshTiming{r.gpuMaxNS.Swap(0), r.gpuLastNS.Load(), r.lockWaitMaxNS.Swap(0)}
}

func (r *NativeRenderer) CriticalStatus() Status {
	if s := r.fatal.Load(); s != nil {
		copy := *s
		copy.FramePresented = copy.FramePresented || r.firstFrame.Load()
		return copy
	}
	return Status{FramePresented: r.firstFrame.Load()}
}
func (r *NativeRenderer) publish(ch chan<- Status, s Status) {
	if s.FramePresented {
		r.firstFrame.Store(true)
	}
	if s.Fatal {
		copy := s
		r.fatal.Store(&copy)
	}
	offer(ch, s)
}

func (r *NativeRenderer) AudioEvents(e AudioInput) audio.PlaybackStatus {
	if holder := r.controlAudio.Load(); holder != nil {
		if e.DeviceChanged {
			holder.player.RequestDeviceChange()
		}
		if e.Nudge != 0 {
			holder.player.Nudge(e.Nudge)
		}
		return holder.player.Status()
	}
	return audio.PlaybackStatus{}
}

func (r *NativeRenderer) SafeToClose() bool { return r.safeToClose.Load() }

// MediaFile implements ControlSource: the absolute path being played (a
// load replaces it when the new file is swapped in).
func (r *NativeRenderer) MediaFile() string {
	if f := r.file.Load(); f != nil {
		return *f
	}
	if abs, err := filepath.Abs(r.Path); err == nil {
		return abs
	}
	return r.Path
}

// MediaDuration implements ControlSource: seconds, 0 until the file opens.
func (r *NativeRenderer) MediaDuration() float64 {
	return math.Float64frombits(r.durationBits.Load())
}

// ControlAudio implements ControlSource: the audio owner once open, else nil.
func (r *NativeRenderer) ControlAudio() Audio {
	if holder := r.controlAudio.Load(); holder != nil {
		return holder.player
	}
	return nil
}

// MediaTracks implements ControlTracks: published by the picture owner when
// the file opens (and when a load swaps one in), nil before.
func (r *NativeRenderer) MediaTracks() *MediaTracks { return r.tracks.Load() }

// SubtitleTrack implements ControlTracks: the embedded subtitle track on
// screen, -1 for none, subs.SidecarTrack for an external script.
func (r *NativeRenderer) SubtitleTrack() int { return int(r.subTrack.Load()) - 1 }

// SwitchSubtitle implements ControlTracks (input thread): it validates the
// track and leaves the request for the picture owner, which loads and swaps
// it in between source frames. track -1 switches subtitles off.
func (r *NativeRenderer) SwitchSubtitle(track int) error {
	t := r.tracks.Load()
	if t == nil {
		return errors.New("media not open yet")
	}
	if track >= 0 {
		if track >= len(t.Subtitles) {
			return fmt.Errorf("no subtitle track %d (file has %d)", track, len(t.Subtitles))
		}
		if err := subs.Switchable(t.Subtitles[track]); err != nil {
			return err
		}
	} else if track == subs.SidecarTrack {
		if t.SidecarSubtitle == "" {
			return errors.New("no sidecar subtitle")
		}
	} else if track != -1 {
		return errors.New("invalid subtitle track")
	}
	r.subRequest.Store(&subRequest{track: track})
	if p := r.pictureLive.Load(); p != nil {
		p.poke()
	}
	return nil
}

// stillRedraw is a picture to draw again: its generation and pts seconds.
type stillRedraw struct {
	generation uint64
	seconds    float64
}

// TakeRedraw implements StillRedraw: the newest subtitle change since the
// last call, with the generation and pts of the still drawn before it.
func (r *NativeRenderer) TakeRedraw() (generation uint64, seconds float64, ok bool) {
	if d := r.redraw.Swap(nil); d != nil {
		return d.generation, d.seconds, true
	}
	return 0, 0, false
}

// TuneBase implements TuneSource: the presets the letter keys tune.
func (r *NativeRenderer) TuneBase() []config.Config { return r.variants() }

// Start implements StartSource.
func (r *NativeRenderer) Start() float64 { return r.StartSeconds }

// CompareSet implements CompareSource: preset names and white levels.
func (r *NativeRenderer) CompareSet() ([]string, []float64) {
	if len(r.CompareNames) == 0 || len(r.CompareNames) != len(r.Variants) {
		return nil, nil
	}
	white := make([]float64, len(r.Variants))
	for i, v := range r.Variants {
		white[i] = v.WhiteNits
	}
	return r.CompareNames, white
}

// ABSession implements ABSource: the session and each variant's white level.
func (r *NativeRenderer) ABSession() (*ABSession, [2]float64) {
	if r.AB == nil || len(r.Variants) != 2 {
		return nil, [2]float64{}
	}
	return r.AB, [2]float64{r.Variants[0].WhiteNits, r.Variants[1].WhiteNits}
}

// variants returns the presets this run switches between (one without A/B
// or compare).
func (r *NativeRenderer) variants() []config.Config {
	if (r.AB != nil && len(r.Variants) == 2) || (len(r.CompareNames) > 0 && len(r.CompareNames) == len(r.Variants)) {
		return r.Variants
	}
	return []config.Config{r.Config}
}

type pictureState struct {
	slotRing
	wanted         atomic.Int64
	lead           atomic.Int64 // how far past wanted the worker draws ahead
	paused         atomic.Bool
	seekGeneration atomic.Uint64
	seekNS         atomic.Int64
	// seekVariant is the A/B variant of the newest seek generation; stored
	// before seekGeneration.
	seekVariant atomic.Int32
	// seekLook is the live look of the newest seek generation (nil: none
	// yet); stored before seekGeneration, like seekVariant.
	seekLook atomic.Pointer[lookSet]
	audio    atomic.Pointer[audioHolder]
	// tune is the live-tuned beam (nil = the preset's); read per frame.
	tune atomic.Pointer[TuneValues]
	// The picture worker parks instead of polling (park, nudge). wake has
	// capacity 1; parkTimer is the worker's own.
	wake               chan struct{}
	parked, parkPaused atomic.Bool
	parkFor            atomic.Int32 // parkSlot, parkMailbox or 0
	parkDue            atomic.Int64
	parkGeneration     atomic.Uint64
	parkTimer          *time.Timer
}
type audioHolder struct{ player Audio }

// takePicture is the render thread's choice to take the mailbox slot
// (generation, pts) into the ring. Playing: a picture of this generation
// once it is due (the first one at once). Paused: only the first picture of
// a new generation, so a seek, look or subtitle redraw while paused shows;
// after it the paused still stays put. For paused false this is the
// condition the loop always had.
func takePicture(paused, started bool, slotGeneration, generation uint64, due bool) bool {
	return (!paused || !started) && slotGeneration == generation && (!started || due)
}

// tryLog queues line for the render thread's stderr writer, or drops it
// if the writer is 64 lines behind: it never blocks.
func tryLog(ch chan<- string, line string) bool {
	select {
	case ch <- line:
		return true
	default:
		return false
	}
}

func offer(ch chan<- Status, s Status) {
	select {
	case ch <- s:
	default:
	}
}

// lastFrame returns the file's last video frame for a seek to target that
// found none (target at or past the end). It seeks back from the end, a
// second first and four times further each try, and decodes to the end,
// keeping the last frame; io.EOF only if there is none even from the start.
// It runs on the picture worker, never the render thread. The decoder is
// left at EOF, as after playing to the end.
func lastFrame(ctx context.Context, decoder *media.Decoder, target time.Duration) (*media.Frame, error) {
	end := target
	if m := decoder.Metadata(); m.Duration > 0 {
		end = min(end, m.Start+m.Duration)
	}
	for back := time.Second; ; back *= 4 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		from := max(0, end-back)
		if err := decoder.Seek(from); err != nil {
			return nil, err
		}
		var last *media.Frame
		for {
			f, err := decoder.Next()
			if err == io.EOF {
				break
			}
			if err == nil {
				err = ctx.Err()
				if err != nil {
					f.Close()
				}
			}
			if err != nil {
				if last != nil {
					last.Close()
				}
				return nil, err
			}
			if last != nil {
				last.Close()
			}
			last = f
		}
		if last != nil {
			return last, nil
		}
		if from == 0 {
			return nil, io.EOF
		}
	}
}

// newSubSwitcher is the live sub_track switcher for the file at path.
func newSubSwitcher(ctx context.Context, path string, tracks *MediaTracks, meta media.Metadata, decoder *media.Decoder, options subs.Options) *subSwitch {
	// Every text track of the file is read once, on the first switch, by
	// one low-priority reader; every switch then builds from memory.
	readCtx, stop := context.WithCancel(ctx)
	store := newTrackStore(readCtx, func(ctx context.Context) (*subs.Tracks, error) {
		started := time.Now()
		t, err := subs.ReadTracks(ctx, path)
		if err == nil {
			fmt.Fprintf(os.Stderr, "event=subtitle_tracks_read ms=%d bytes=%d\n", time.Since(started).Milliseconds(), t.Bytes())
		}
		return t, err
	})
	attachments, _ := decoder.Attachments()
	storageW, storageH, _ := meta.DisplayGeometry()
	sw := newSubSwitch(ctx, func(ctx context.Context, s media.SubtitleStream, cfg subs.Config) (*subs.Renderer, error) {
		lowerWorkerPriority() // this loader goroutine's own thread (libass, fontconfig)
		if s.Index == subs.SidecarTrack {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return subs.Open(subs.Choice{Source: "file", File: tracks.SidecarSubtitle}, attachments, cfg)
		}
		t, err := store.get(ctx)
		if err != nil {
			return nil, err
		}
		return subs.LoadCached(t, s, cfg)
	}, tracks.Subtitles, subs.Config{StorageWidth: storageW, StorageHeight: storageH, VideoMatrix: meta.Color.Matrix, VideoRange: meta.Color.Range, Style: options.Style, Font: options.Font})
	sw.sidecar = tracks.SidecarSubtitle
	sw.stop, sw.release = stop, store.close
	return sw
}

const (
	// parkLimit is park's safety net if the render thread stops nudging
	// (stalled compositor); ctx still ends a park at once.
	parkLimit = 100 * time.Millisecond
)

// What else a parked picture worker waits for (park's what).
const (
	parkSlot    = 1 // a free field slot
	parkMailbox = 2 // the pending mailbox emptied
)

// park blocks the picture worker until the render thread's state meets its
// condition: wanted >= due; what (a free slot or an empty mailbox); a seek
// past generation; or paused changing from the given value. It also
// returns when parkLimit passes, and returns false at once when ctx ends.
// The render thread checks the condition in nudge once per refresh, after
// updating that state, and wakes the worker only when it holds. This
// replaces ~1000 1 ms sleeps a second (each ~20 us of CPU on a locked
// thread) with about one wake per source frame.
func (p *pictureState) park(ctx context.Context, generation uint64, paused bool, due int64, what int32) bool {
	p.parkDue.Store(due)
	p.parkFor.Store(what)
	p.parkGeneration.Store(generation)
	p.parkPaused.Store(paused)
	p.parked.Store(true)
	// Re-check after arming: a nudge before the arm saw parked false.
	if p.parkDone() {
		p.parked.Store(false)
		return ctx.Err() == nil
	}
	if p.parkTimer == nil {
		p.parkTimer = time.NewTimer(parkLimit)
	} else {
		p.parkTimer.Reset(parkLimit)
	}
	ok := true
	select {
	case <-ctx.Done():
		ok = false
	case <-p.wake:
	case <-p.parkTimer.C:
	}
	p.parkTimer.Stop()
	p.parked.Store(false)
	return ok
}

func (p *pictureState) parkDone() bool {
	if p.seekGeneration.Load() != p.parkGeneration.Load() || p.paused.Load() != p.parkPaused.Load() || p.wanted.Load() >= p.parkDue.Load() {
		return true
	}
	switch p.parkFor.Load() {
	case parkSlot:
		return p.hasFree()
	case parkMailbox:
		return p.mailboxEmpty()
	}
	return false
}

// nudge is the render thread's once-per-refresh wake for a parked picture
// worker: at most one channel send per park, none while it isn't parked.
func (p *pictureState) nudge() {
	if p.parked.Load() && p.parkDone() && p.parked.CompareAndSwap(true, false) {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

func storeMax(v *atomic.Uint64, n uint64) {
	for {
		old := v.Load()
		if n <= old || v.CompareAndSwap(old, n) {
			return
		}
	}
}

// warmLook compiles every look pass pipeline (fp16 targets, and the
// deflicker measurement's fp32 grid).
func warmLook(d *gpu.Device) error {
	const w, h = 64, 32
	var ts []*gpu.Texture
	defer func() {
		d.Finish()
		for _, t := range ts {
			t.Close()
		}
	}()
	for _, size := range [][2]int{{w, h}, {w, h}, {w, h}, {w, h}, {w / look.Downsample, h / look.Downsample}, {w / look.Downsample, h / look.Downsample}, {w / look.Downsample, h / look.Downsample}, {w / look.Downsample, h / look.Downsample}} {
		t, err := d.NewTexture(size[0], size[1], 16)
		if err != nil {
			return err
		}
		t.Clear(0, 0, 0, 1)
		ts = append(ts, t)
	}
	sig, err := look.NewSignal("p22", 6500, 2.4, true, "rec709")
	if err != nil {
		return err
	}
	if err := d.LookSignal(ts[1], ts[0], ts[2], 0, 0, sig, w); err != nil {
		return err
	}
	if err := d.ApplyGlass(ts[3], ts[1], ts[4], ts[5], ts[6], ts[7], gpu.Glass{Diffusion: .1, DiffusionSigma: 1, Halation: true, HalationSigma: 1, ScanTransmission: 1}); err != nil {
		return err
	}
	// Deflicker: the measurement (an RGBA32F target) and the gain.
	grid, err := d.NewTexture(look.DeflickerGrid, look.DeflickerGrid, 32)
	if err != nil {
		return err
	}
	ts = append(ts, grid)
	if err := d.LookMean(grid, ts[0], 0, 0, w, h); err != nil {
		return err
	}
	return d.LookGain(ts[1], ts[0], 0, 0, 1.05, true)
}

// setThreadPriority is present.ThreadPriority; tests replace it.
var setThreadPriority = present.ThreadPriority

// raiseRenderPriority applies Config.Diag.RenderPriority (0 leaves the thread
// alone). Callers raise it only once every pipeline has compiled (see the
// RLIMIT_RTTIME note in NativeRenderer.Run) and reset it before returning.
func raiseRenderPriority(level int) {
	if level <= 0 {
		return
	}
	desc, ok := setThreadPriority(level)
	fmt.Fprintf(os.Stderr, "event=thread_priority thread=render level=%d ok=%t %s\n", level, ok, desc)
}

// newLoadedSubSwitcher preserves the effective choice already installed by
// openLoad, including automatic selection and explicit off, across resizes.
func newLoadedSubSwitcher(ctx context.Context, path string, tracks *MediaTracks, meta media.Metadata, decoder *media.Decoder, options subs.Options) *subSwitch {
	sw := newSubSwitcher(ctx, path, tracks, meta, decoder, options)
	sw.switched = true
	return sw
}
