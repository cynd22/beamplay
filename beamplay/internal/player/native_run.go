package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/budget"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/present"
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"sync/atomic"
	"time"
)

// Run owns the swapchain/GPU refresh on a locked thread. Opening, decoding,
// seeking and picture conversion belong exclusively to the picture owner.
func (r *NativeRenderer) Run(ctx context.Context, snapshots *atomic.Pointer[Snapshot], status chan<- Status) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer r.Display.EndRenderThread()
	l := renderLoop{r: r, ctx: ctx, status: status}
	if !l.open() {
		return
	}
	l.cache = loadShaderCache(l.d, r.ShaderCachePath)
	r.publish(status, Status{StartupPending: true})
	d, p, w, h := l.d, l.p, l.w, l.h
	if r.Config.Pacing == "compositor" && !r.Display.KMS() {
		l.pacing = newCompositorPacing()
		l.clearPacing = d.SetSourceGate(func(cost int64) error { return l.pacing.source(ctx, cost) })
	}

	metadata := make(chan renderPlanUpdate, 1)
	setup := make(chan []pictureSetup, 1)
	pictureDone := make(chan struct{})
	l.setup = setup
	go func() { defer close(pictureDone); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer l.close(cancel, pictureDone)
	defer func() { fmt.Fprintf(os.Stderr, "event=picture_cadence %s\n", &r.cadence) }()
	l.init()
	if err := l.warmShaders(); err != nil {
		r.publish(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	if r.Looks && l.panelErr == nil {
		l.panelDone = r.panel.start(ctx, image.Pt(w, h), d.SetInterfaceRegions, d.SetInterfaceCursor, func(err error) {
			r.publish(status, Status{Message: "SETTINGS: " + err.Error(), Notification: true, PanelFailed: true})
		})
	}
	// Real-time scheduling for the refresh loop: it needs ~0.25 ms per 4.17 ms
	// refresh, but on time. Raised only after the warm-up: rtkit grants RT on
	// condition of RLIMIT_RTTIME (~200 ms without blocking), and the shader
	// compiles above exceed it (the kernel SIGKILLs the process). The loop
	// blocks every refresh. Reset before the thread returns to Go's pool.
	raiseRenderPriority(r.Config.Diag.RenderPriority)
	// slow_refresh lines go through a buffered writer goroutine: a blocking
	// stderr write (terminal, pipe) must never stall the render thread.
	slowLog := make(chan string, 64)
	defer close(slowLog)
	go func() {
		for line := range slowLog {
			os.Stderr.WriteString(line)
		}
	}()
	l.slowLog = slowLog
	defer present.ThreadPriority(0)
	l.first = true
	// Render whenever a feedback slot is free; wait only when all slots are
	// in flight. One frame per wake lost a slot whenever two feedbacks
	// drained in one poll, locking presents at 120/s or 160/s.
	//
	// The wait reads the Wayland socket on this (locked, real-time) thread
	// itself: no input-thread tick, Go channel or goroutine hop between the
	// compositor's feedback event and the next refresh. It is bounded, so
	// a stalled compositor or Esc (ctx) is noticed within FeedbackWait.
	l.needWake = false
	for {
		if l.needWake {
			if !l.waitFeedback() {
				return
			}
		}
		s := snapshots.Load()
		if s == nil {
			l.needWake = true
			continue
		}
		select {
		case update := <-metadata:
			l.replan(update)
		default:
		}
		if !l.first {
			retry, ok := l.acquire(s)
			if retry {
				continue
			}
			if !ok {
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		if !l.refresh(s) {
			return
		}
	}
}

// renderLoop is Run's state: the render thread's own, set up by open and
// init and carried from one refresh to the next. It lives on Run's stack;
// the picture owner sees only pictureState (p).
type renderLoop struct {
	cache          *shaderCacheFile
	panelDone      <-chan struct{}
	panelErr       error
	clearPacing    func()
	pacing         *compositorPacing
	pacingDecision PacingDecision
	r              *NativeRenderer
	ctx            context.Context
	status         chan<- Status
	d              *gpu.Device
	p              *pictureState
	frame          present.NativeFrame
	w, h           int
	target         *gpu.Texture
	setup          chan<- []pictureSetup
	slowLog        chan<- string
	// still is the beam-off picture at the fullscreen size while the window
	// is out of fullscreen (control socket), area-scaled into the window.
	// Allocated on first use; never touched in fullscreen.
	still *gpu.Texture

	cfgs []config.Config
	// Live looks (look.go): any look may follow, so halation images and look
	// pipelines are ready from the start (halos), while the beam pass reads
	// the halation images only when the presets on screen halate (halation).
	halation, lookPasses, halos bool

	fph                                clock.Rational
	plan                               clock.PlanResult
	multi, ab                          bool
	cfg                                *config.Config
	variants                           []variantPlan // per variant once metadata loads
	variant                            int
	ring                               [3]int
	meta                               media.Metadata
	loaded, started                    bool
	lastMSC, lastCycle                 uint64
	pictureCycle                       uint64 // sweep the newest picture started with
	counted                            bool   // pictureCycle is valid
	lastSubmittedMSC, submitted        uint64
	firstPicturePresentID              uint64
	generation                         uint64
	anchorSeconds                      float64
	integratedSeconds, lastElapsed     float64
	playingMessage                     string
	scanTransmission                   float64
	whiteNits                          float64 // last budget for the picture on screen
	lookPlan                           *variantPlan
	pictureFrame                       [4]float32 // light stays inside it; the rest is PQ code 0
	damperRows                         [2]float32
	tunedSigma, tunedPitch, tunedTrans float64
	tunedMaskPlan                      *variantPlan
	tunedMaskSize, tunedMaskStrength   float64
	tunedMask                          maskPlan
	params                             gpu.RefreshParameters
	// Live look (look.go): the set a seek generation named is adopted at
	// that generation's first picture (or by a plan update over black).
	adopt lookAdoption

	first, needWake   bool
	tBegin, tAcquired time.Time
}

// fail publishes msg as a fatal status; it returns false for the caller to
// return (Run then returns).
func (l *renderLoop) fail(msg string) bool {
	l.r.publish(l.status, Status{Message: msg, Fatal: true})
	return false
}

// open borrows the display's GPU, acquires the first swapchain image and
// creates the picture slots (and their halation images when any preset or
// live look may halate). False when Run must return; it has published why.
func (l *renderLoop) open() bool {
	r := l.r
	d, err := gpu.NewBorrowed(r.Display.GPUHandle())
	if err != nil {
		return l.fail(err.Error())
	}
	return l.openGPU(d, r.Display.Begin, r.Display.AbortFrame, d.NewTexture)
}

// openGPU is startup's resource transaction. The callbacks keep partial
// allocation and acquired-frame failures testable with a headless GPU.
func (l *renderLoop) openGPU(d *gpu.Device, begin func() (present.NativeFrame, error), abort func() error, newTexture func(int, int, int) (*gpu.Texture, error)) (opened bool) {
	r := l.r
	l.d = d
	acquired := false
	defer func() {
		if !opened {
			if !acquired {
				abort = func() error { return nil }
			}
			l.closeGPU(abort)
		}
	}()
	// No picture owner exists yet; failed startup can release these directly.
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.slotRing.init()
	p.paused.Store(true)
	l.p = p
	var err error
	l.frame, err = begin()
	if err != nil {
		return l.fail(err.Error())
	}
	acquired = true
	w, h := l.frame.Width, l.frame.Height
	l.w, l.h = w, h
	if l.frame.Flipped {
		return l.fail("UNEXPECTED FLIPPED VULKAN TARGET")
	}
	for i := range p.slots {
		p.slots[i].texture, err = newTexture(w, h, 16)
		if err != nil {
			return l.fail(err.Error())
		}
		p.slots[i].texture.Clear(0, 0, 0, 1)
	}
	l.cfgs = r.variants()
	looks := r.Looks && r.AB == nil && len(r.CompareNames) == 0
	l.halation, l.lookPasses = false, looks
	for _, c := range l.cfgs {
		l.halation = l.halation || c.Halation > 0
		l.lookPasses = l.lookPasses || c.Halation > 0 || c.Diffusion > 0 || (c.TubePrimaries != "" && c.TubePrimaries != "off") || (c.VideoLink != "" && c.VideoLink != "rgb") || c.Deflicker > 0
	}
	l.halos = l.halation || looks
	if l.halos {
		for i := range p.slots {
			p.slots[i].halo, err = newTexture((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample, 16)
			if err != nil {
				return l.fail(err.Error())
			}
			p.slots[i].halo.Clear(0, 0, 0, 1)
		}
	}
	p.hold(0)
	l.target, err = d.WrapTexture(l.frame.Texture)
	if err != nil {
		return l.fail(err.Error())
	}
	return true
}

// close is Run's teardown (deferred once the picture owner is started): it
// stops the picture and settings workers and, once both have joined and the device is
// healthy, frees the render thread's GPU objects.
func (l *renderLoop) close(cancel context.CancelFunc, pictureDone <-chan struct{}) {
	d, p := l.d, l.p
	joined := false
	cancel()
	if a := p.audio.Load(); a != nil {
		a.player.CloseAsync()
	}
	select {
	case <-pictureDone:
		joined = true
	case <-time.After(3 * time.Second):
	}
	if l.panelDone != nil {
		select {
		case <-l.panelDone:
		case <-time.After(3 * time.Second):
			return
		}
	}
	if !joined || d.Failed() {
		return
	} // Retain, never free beneath an active C call.
	if l.clearPacing != nil {
		l.clearPacing()
	}
	l.cache.save(d)
	l.closeGPU(l.r.Display.AbortFrame)
}

// closeGPU releases an acquired frame before its textures and borrowed device.
// Startup calls it before any worker starts; shutdown only after the worker
// joins. Failed abort/completion retains resources, as in normal shutdown.
func (l *renderLoop) closeGPU(abort func() error) {
	d, p := l.d, l.p
	if d.Failed() {
		return
	}
	if err := abort(); err != nil {
		return
	}
	d.Finish()
	if d.Failed() {
		return
	}
	if l.target != nil {
		l.target.Close()
	}
	if l.still != nil {
		l.still.Close()
	}
	for i := range p.slots {
		if p.slots[i].texture != nil {
			p.slots[i].texture.Close()
		}
		if p.slots[i].halo != nil {
			p.slots[i].halo.Close()
		}
	}
	l.r.safeToClose.Store(d.CloseSafely())
}

// init sets the cadence and beam parameters used until metadata loads.
func (l *renderLoop) init() {
	r := l.r
	l.fph = clock.New(4, 1)
	l.plan = clock.PlanResult{FPH: l.fph, Flashes: 1, Speed: 1, CRTHz: r.Config.NominalHz / 4}
	l.multi, l.ab = len(l.cfgs) > 1, r.AB != nil
	l.cfg = &l.cfgs[0]
	l.scanTransmission = 1.0
	l.tunedSigma, l.tunedPitch, l.tunedTrans = 0.0, 0.0, 1.0
	l.params = gpu.RefreshParameters{FPH: 4, Gain: float32(r.Config.Gain), PeakNits: float32(r.Config.PeakNits), ReferenceNits: float32(r.Config.ReferenceNits), AbsolutePQ: r.Config.PQMapping == "absolute", Mask: r.Config.Mask, MaskSize: 2, MaskStrength: .7, MaskCut: .7, Dither: true, Encode: true, CountClamps: r.Config.Diag.CountClamps}
}

// useVariant puts variant i's preset and (once metadata loaded) its plan on
// screen.
func (l *renderLoop) useVariant(i int) {
	l.variant, l.cfg = i, &l.cfgs[i]
	if l.variants == nil {
		return
	}
	v := &l.variants[i]
	l.tunedSigma = 0 // a new variant can have a different emitter layout
	l.plan, l.fph, l.scanTransmission, l.playingMessage = v.plan, v.fph, v.scanTransmission, v.message
	l.lookPlan = v
	l.pictureFrame = v.setup.PictureFrame()
	l.damperRows = v.damperRows
	// Plans are immutable; publish the field without allocating on load.
	l.r.plan.Store(&v.info)
}

// adoptCfgs makes a live look's presets the ones on screen.
func (l *renderLoop) adoptCfgs(set *lookSet) {
	l.cfgs, l.multi = set.cfgs, len(set.cfgs) > 1
	l.halation = l.halos && anyHalation(l.cfgs)
	if !l.halation {
		l.params.Halos = [3]*gpu.Texture{}
	}
}

// warmShaders compiles every beam shader variant now, into the real
// swapchain image (pipelines depend on its format) before it is first
// shown. RADV takes ~20 ms per first use, i.e. ~5 missed refreshes when a
// variant first appears mid-playback: 5 history patterns x with/without
// clamp counter (only when requested) x generic/common/default-grille programs.
func (l *renderLoop) warmShaders() error {
	d, p := l.d, l.p
	t0 := time.Now()
	a, b, c := p.slots[0].texture, p.slots[1].texture, p.slots[2].texture
	warm := l.params
	warm.Beam, warm.SlotNits = true, 1
	variantsPerVisibility := 15
	if l.params.CountClamps {
		variantsPerVisibility *= 2
	}
	// The first use of a new shader can cost several refreshes. Compile
	// the visible and hidden forms before normal media playback starts.
	warmHistory := func() error {
		for _, count := range []bool{true, false} {
			// Counting is fixed for this run. When requested, warm the
			// regular path as well in case the counter slots fill up.
			if count && !l.params.CountClamps {
				continue
			}
			warm.CountClamps = count
			for _, set := range [][3]*gpu.Texture{{a, a, a}, {a, a, b}, {a, b, a}, {a, b, b}, {a, b, c}} {
				if err := d.WarmRefresh(l.target, set[0], set[1], set[2], warm); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := warmHistory(); err != nil {
		return err
	}
	variantCount := variantsPerVisibility
	if l.r.Looks {
		// Leave all counter slots available for the second batch of draws.
		if l.params.CountClamps {
			d.Finish()
		}
		pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
		err := d.SetInterface(pixel)
		if err == nil {
			err = warmHistory()
		}
		if clearErr := d.SetInterface(nil); clearErr != nil {
			return clearErr
		}
		if err != nil {
			l.panelErr = fmt.Errorf("settings unavailable: %w", err)
			fmt.Fprintln(os.Stderr, l.panelErr)
			l.r.publish(l.status, Status{Message: l.panelErr.Error(), Notification: true})
		} else {
			variantCount += variantsPerVisibility
		}
	}
	// The look passes run on the picture worker, which holds the shared
	// GPU-object lock while a pipeline compiles: compile them here too, so
	// a compare/A-B switch to a look preset never stalls the refresh.
	if l.lookPasses {
		if err := warmLook(d); err != nil {
			return err
		}
	}
	d.Finish()
	fmt.Fprintf(os.Stderr, "event=shader_warmup variants=%d look=%t ms=%.1f\n", variantCount, l.lookPasses, millis(time.Since(t0)))
	return nil
}

// waitFeedback blocks (bounded) for the compositor's next feedback event.
// False when ctx has ended.
func (l *renderLoop) waitFeedback() bool {
	if _, err := l.r.Display.WaitFeedback(present.FeedbackWait); err != nil {
		// The input thread sees the failure flag and withdraws the beam;
		// sleep rather than spin on a dead socket while it shuts down.
		time.Sleep(present.FeedbackWait)
	}
	if l.ctx.Err() != nil {
		return false
	}
	l.needWake = false
	return true
}

// renderPlanUpdate carries startup metadata, or a loader's already prepared
// immutable plans and setups. Only startup needs planning on the render thread.
type renderPlanUpdate struct {
	meta     media.Metadata
	variants []variantPlan
	setups   []pictureSetup
	logLines []string // formatted off-thread, queued without blocking here
}

// replan adopts a load's prepared plans, or plans startup's metadata, and
// acknowledges the picture owner. A startup planning error withdraws the beam.
func (l *renderLoop) replan(update renderPlanUpdate) {
	l.meta = update.meta
	// A live look waiting for its first picture is already included in the
	// loader's plans; adopt its configs along with those plans over black.
	if set := l.adopt.take(); set != nil {
		l.adoptCfgs(set)
	}
	vs, setups := update.variants, update.setups
	if vs == nil {
		vs = make([]variantPlan, len(l.cfgs))
		setups = make([]pictureSetup, len(l.cfgs))
		for i, c := range l.cfgs {
			v, e := planVariantWithDecay(c, l.meta, l.w, l.h, l.r.DecaySweep)
			if e != nil {
				l.r.mediaFailed(l.status, e.Error())
				return
			}
			vs[i], setups[i] = v, v.setup
			// Startup only; load plan lines arrive already formatted.
			tryLog(l.slowLog, planLogLine(i, len(l.cfgs), c, l.meta, v))
		}
	} else {
		for _, line := range update.logLines {
			tryLog(l.slowLog, line)
		}
	}
	if l.r.DecaySweep {
		for i := range vs {
			if !decayPlanAllowed(l.cfgs[i], vs[i].plan, vs[i].fph) {
				vs[i].plan.Beam, vs[i].info.Beam = false, false
				vs[i].plan.Reason, vs[i].info.Reason = "decay calibration: invalid tube cadence", "decay calibration: invalid tube cadence"
				vs[i].message = "DECAY CALIBRATION: INVALID TUBE CADENCE - BEAM REFUSED"
			}
		}
	}
	l.setup <- setups
	l.loaded, l.variants = true, vs
	l.useVariant(l.variant)
	if l.generation == 0 {
		l.anchorSeconds = 0
		l.p.wanted.Store(0)
	}
}

// acquire begins the next refresh's swapchain image. retry: the image is
// not available yet (wait for feedback, then try again); !ok: Run must
// return (a fatal status was published).
func (l *renderLoop) acquire(s *Snapshot) (retry, ok bool) {
	var err error
	l.tBegin = time.Now()
	l.frame, err = l.r.Display.BeginAt(present.MonotonicNS(), s.PresentID)
	l.tAcquired = time.Now()
	if err != nil {
		if present.Retry(err) {
			l.needWake = true
			return true, false
		}
		return false, l.fail(err.Error())
	}
	if l.frame.Flipped {
		return false, l.fail("UNEXPECTED FLIPPED VULKAN TARGET")
	}
	// A frame of another size is the window out of fullscreen (our
	// own switch; Begin refuses any other size change): drawn
	// beam-off at the fullscreen size and scaled into it below.
	if err = l.target.Rebind(l.frame.Texture); err != nil {
		return false, l.fail(err.Error())
	}
	return false, true
}

// refresh draws snapshot s into the acquired image and presents it. False
// when Run must return (a fatal status was published, or ctx ended).
func (l *renderLoop) refresh(s *Snapshot) bool {
	msc := FrameTarget(s, l.submitted, l.lastSubmittedMSC)
	if s.SeekGeneration != l.generation {
		l.newGeneration(s) // may switch the plan, and with it the sweep numbers
	}
	cycle, e := clock.Cycle(msc, l.fph)
	if e != nil {
		return l.fail(e.Error())
	}
	cycle, mediaSeconds, speed := l.advance(s, msc, cycle)
	mediaSeconds = l.rotate(s, cycle, mediaSeconds)
	speed = l.planSpeed(s) // rotate may have adopted a look with another plan
	l.handOff(s, mediaSeconds, speed)
	base := l.cfg
	eff := *l.cfg
	trans := l.tune(s, &eff)
	cfg := &eff
	scaled, b, ms, ok := l.beam(s, msc, cfg, base, trans)
	if !ok {
		return false
	}
	tRefresh, tSubmit, ok := l.present(s, scaled, b)
	if !ok {
		return false
	}
	return l.finish(msc, mediaSeconds, speed, ms, tRefresh, tSubmit)
}

// newGeneration restarts the cadence, ring and picture pass at snapshot s's
// seek generation.
func (l *renderLoop) newGeneration(s *Snapshot) {
	p := l.p
	l.generation = s.SeekGeneration
	// A/B: the variant switches only with a new seek generation, so
	// the cadence, ring and picture pass all restart together.
	if l.multi && s.Variant != l.variant && s.Variant >= 0 && s.Variant < len(l.cfgs) {
		l.useVariant(s.Variant)
	}
	p.seekVariant.Store(int32(l.variant))
	p.seekLook.Store(s.Look)
	l.adopt.seek(s.Look)
	l.anchorSeconds = s.SeekSeconds
	l.started = false
	l.integratedSeconds = 0
	p.seekNS.Store(int64(s.SeekSeconds * float64(time.Second)))
	p.seekGeneration.Store(l.generation)
}

func (l *renderLoop) measuredHz(s *Snapshot) float64 {
	if s.MeasuredHz > 0 {
		return s.MeasuredHz
	}
	return l.r.Config.NominalHz
}

// planSpeed is the playback speed that keeps the plan's sweeps on the display.
func (l *renderLoop) planSpeed(s *Snapshot) float64 {
	if trueVFR(l.meta) {
		return 1
	}
	if l.loaded && l.plan.Beam && l.plan.Flashes > 0 {
		return (l.measuredHz(s) / l.fph.Float64()) / (l.meta.FrameRate.Float64() * float64(l.plan.Flashes))
	}
	return l.plan.Speed
}

// advance moves the media clock to refresh msc and tells the picture owner
// the time it wants. It returns the cadence cycle (integrated when there
// is no MSC), the media time and the playback speed.
func (l *renderLoop) advance(s *Snapshot, msc, cycle uint64) (uint64, float64, float64) {
	delta := uint64(0)
	if l.started && l.lastMSC > 0 && msc > l.lastMSC && !s.Paused {
		delta = msc - l.lastMSC
	}
	measured, speed := l.measuredHz(s), l.planSpeed(s)
	// A completed file holds its navigation clock along with its last picture.
	// Display refreshes and beam phase continue independently.
	ms := l.r.media.Load()
	completed := ms != nil && !ms.stopBeam
	if l.started && !s.Paused && !completed {
		if msc > 0 && l.lastMSC > 0 {
			l.integratedSeconds += float64(delta) / measured * speed
		} else {
			l.integratedSeconds += max(0, s.ElapsedSeconds-l.lastElapsed) * speed
		}
	}
	l.lastElapsed, l.lastMSC = s.ElapsedSeconds, msc
	mediaSeconds := l.anchorSeconds + l.integratedSeconds
	if completed && ms.endSeconds > 0 {
		mediaSeconds = min(mediaSeconds, ms.endSeconds)
	}
	if msc == 0 && l.started {
		cycle = uint64(math.Floor(l.integratedSeconds * (measured / l.fph.Float64())))
	}
	l.p.wanted.Store(int64(mediaSeconds * float64(time.Second)))
	// The worker draws one sweep ahead, so a picture is ready when its
	// sweep starts.
	l.p.lead.Store(l.sweepNS())
	l.p.paused.Store(s.Paused || !l.loaded)
	return cycle, mediaSeconds, speed
}

// sweepNS is the media time of one planned sweep when every source picture
// gets the same whole number of them, else 0: pulldown and variable rates
// place pictures by their timestamps alone.
func (l *renderLoop) sweepNS() int64 {
	if !l.loaded || !l.plan.Beam || l.plan.Flashes < 1 || trueVFR(l.meta) || l.meta.FrameRate.Num <= 0 || l.meta.FrameRate.Den <= 0 {
		return 0
	}
	return int64(1e9 / (l.meta.FrameRate.Float64() * float64(l.plan.Flashes)))
}

// pictureDue says whether the published picture starts with this sweep.
//
// At a fixed frame rate the timestamps alone cannot decide it: pictures fall
// due at the same point of a sweep every time, and when that point is a sweep
// boundary, half a millisecond of container rounding moves each one to the
// sweep before or after, so pictures lasted three, four or five sweeps with
// no refresh missed. So the count decides: the next picture starts when the
// last has had its planned sweeps. The clock overrules it only when the
// picture would be more than three quarters of a sweep early, or that much
// more than one sweep late.
func (l *renderLoop) pictureDue(cycle uint64, pts, wanted int64) bool {
	sweep := l.sweepNS()
	if sweep == 0 || !l.started || !l.counted || cycle < l.pictureCycle {
		return pts <= wanted
	}
	if cycle-l.pictureCycle >= uint64(l.plan.Flashes) {
		return pts <= wanted+sweep*3/4
	}
	return pts <= wanted-sweep*3/4
}

// rotate advances the history ring on a new cadence cycle, takes the
// published picture from the mailbox when it is due, and frees the slots
// nothing holds any more. It returns the media time, re-anchored on the
// first picture of a generation.
func (l *renderLoop) rotate(s *Snapshot, cycle uint64, mediaSeconds float64) float64 {
	p, ring := l.p, &l.ring
	// Snapshot before consuming the publication mailbox protects a producer
	// which publishes after the retained-set snapshot (same A6 lease rule).
	prior := p.snapshot()
	if !l.started || cycle != l.lastCycle {
		l.r.cadence.cycle(cycle > l.lastCycle+1, s.Paused)
		if l.started && cycle > l.lastCycle+1 {
			ring[1], ring[2] = ring[0], ring[0]
		} else {
			ring[2], ring[1] = ring[1], ring[0]
		}
		idx := p.peek()
		if idx >= 0 && takePicture(s.Paused, l.started, p.slots[idx].generation, l.generation, l.pictureDue(cycle, p.slots[idx].pts, p.wanted.Load())) {
			if p.take(idx) {
				ring[0] = idx
				if !l.started {
					l.r.cadence.restart()
				}
				if !l.started {
					// A live look switches with its first picture: the
					// plans the picture owner made (no planning here).
					if set := l.adopt.take(); set != nil {
						l.adoptCfgs(set)
						l.variants = set.plans
						l.useVariant(0)
						// This sweep and the next must be numbered alike.
						cycle = 0
						if l.lastMSC > 0 {
							cycle, _ = clock.Cycle(l.lastMSC, l.fph)
						}
						p.lead.Store(l.sweepNS())
					}
					l.anchorSeconds = max(l.anchorSeconds, float64(p.slots[idx].pts)/float64(time.Second))
					mediaSeconds = l.anchorSeconds
					ring[1], ring[2] = idx, idx
					l.integratedSeconds = 0
					l.started = !p.slots[idx].transition
				}
				l.pictureCycle, l.counted = cycle, l.started
				if l.started && l.sweepNS() > 0 {
					l.r.cadence.picture(p.slots[idx].pts, int64(mediaSeconds*1e9), l.plan.Flashes, 1e9/l.meta.FrameRate.Float64())
				} else {
					l.r.cadence.restart()
				}
			}
		}
	}
	l.lastCycle = cycle
	p.dropStale(l.generation)
	p.release(prior, *ring)
	return mediaSeconds
}

// handOff passes this refresh's clock to the picture owner (and wakes it
// if parked), the audio owner, and the live-tuned beam knobs.
func (l *renderLoop) handOff(s *Snapshot, mediaSeconds, speed float64) {
	p := l.p
	p.paused.Store(s.Paused || !l.started)
	p.nudge() // after the wanted, seek, pending and slot updates above
	if a := p.audio.Load(); a != nil {
		a.player.UpdateClock(audio.Clock{MediaPTS: mediaSeconds, PlannedSpeed: max(.00001, speed), Generation: l.generation, Paused: s.Paused || !l.started})
	}
	// Live tuning (letter keys) overrides the preset's knobs; the beam
	// knobs reach the picture thread, which uses them from its next frame.
	if s.TuneActive {
		if t := p.tune.Load(); t == nil || *t != s.Tune {
			tv := s.Tune
			p.tune.Store(&tv)
		}
	} else if p.tune.Load() != nil {
		p.tune.Store(nil)
	}
}

// tune applies the live-tuned knobs of s to eff (a copy of the preset on
// screen) and returns the scanline transmission for the tuned beam.
func (l *renderLoop) tune(s *Snapshot, eff *config.Config) float64 {
	trans := l.scanTransmission
	if s.TuneActive {
		s.Tune.Apply(eff)
		if eff.BeamSigma != l.cfg.BeamSigma && l.variants != nil && l.variants[l.variant].setup.Scanlines {
			if pitch := l.variants[l.variant].setup.Rect.Pitch; l.tunedSigma != eff.BeamSigma || l.tunedPitch != pitch {
				l.tunedSigma, l.tunedPitch, l.tunedTrans = eff.BeamSigma, pitch, l.variants[l.variant].setup.ScanlineTransmission(eff.BeamSigma)
			}
			trans = l.tunedTrans
		}
	}
	return trans
}

// mask is the grille for cfg (base is the untuned preset): its plan and the
// white transmission and luminance the budget uses.
func (l *renderLoop) mask(cfg, base *config.Config) (mask maskPlan, tm, whiteY float64) {
	lookPlan := l.lookPlan
	tm, whiteY = 1.0, 1.0
	if cfg.Mask {
		tm = 1 - cfg.MaskStrength/2 // stripes alternate full and (1 - strength)
	}
	if lookPlan != nil {
		mask = maskPlan{lookPlan.maskTransmission, lookPlan.maskStripe, lookPlan.maskCell}
		// Tuned grille knobs change the light the mask passes (the
		// budget) and, for the RGB family, the stripe/cell geometry.
		if cfg.MaskSize != base.MaskSize || cfg.MaskStrength != base.MaskStrength {
			if l.tunedMaskPlan != lookPlan || l.tunedMaskSize != cfg.MaskSize || l.tunedMaskStrength != cfg.MaskStrength {
				l.tunedMaskPlan, l.tunedMaskSize, l.tunedMaskStrength = lookPlan, cfg.MaskSize, cfg.MaskStrength
				l.tunedMask = planMask(lookPlan, *cfg)
			}
			mask = l.tunedMask
		}
		tm, whiteY = mask.transmission, lookPlan.white
	}
	return mask, tm, whiteY
}

// beam computes the light budget for cfg (the effective preset; base the
// untuned one, trans its scanline transmission) and sets the beam pass
// parameters for refresh msc. scaled: the window is out of fullscreen. ms
// is the sticky media state it read. !ok: Run must return.
func (l *renderLoop) beam(s *Snapshot, msc uint64, cfg, base *config.Config, trans float64) (scaled bool, b budget.Result, ms *mediaState, ok bool) {
	p, ring, lookPlan, params := l.p, &l.ring, l.lookPlan, &l.params
	// Out of fullscreen the beam is off whatever the snapshot says: the
	// window gets the beam-off picture at the same average light.
	scaled = l.frame.Width != l.w || l.frame.Height != l.h
	beamOn := s.Beam && !s.Windowed && !scaled && beamRateAllowed(s.approvedSlowHz, l.plan.CRTHz)
	gain := cfg.Gain
	if !beamOn {
		gain = 1
	}
	mask, tm, whiteY := l.mask(cfg, base)
	// The budget (and its 0.95 x peak ceiling) is recomputed every
	// refresh from the variant on screen: white, gain, mask, scanlines.
	white := s.WhiteNits
	if l.adopt.pending != nil {
		// The snapshot already describes the next look. Keep the last displayed
		// white (including live tuning) until its first picture is adopted.
		white = l.whiteNits
		if white == 0 {
			white = cfg.WhiteNits
		}
	} else {
		l.whiteNits = white
	}
	request := budget.Request{WhiteNits: white, PeakNits: cfg.PeakNits, Gain: gain, MaskTransmission: tm, ScanlineTransmission: trans, WhiteLuminance: whiteY}
	if cfg.Halation > 0 {
		request.SteadyNits, request.SteadyFraction, request.HaloStrobe = cfg.BlackLift, cfg.Halation, cfg.HalationStrobe
		if cfg.Mask {
			request.HaloMask = cfg.HalationMask
		}
	}
	b, e := budget.Compute(request)
	if e != nil {
		return scaled, b, nil, l.fail(e.Error())
	}
	params.FPH, params.Phase, params.Gain = float32(l.fph.Float64()), float32(clock.Phase(msc, l.fph)), float32(gain)
	ms = l.r.media.Load()
	params.Beam = beamOn && l.plan.Beam && s.TimingReady && (ms == nil || !ms.stopBeam)
	params.Mask = cfg.Mask
	params.MaskSize, params.MaskStrength, params.MaskCut = float32(cfg.MaskSize), float32(cfg.MaskStrength), float32(cfg.EffectiveMaskCut())
	if lookPlan != nil {
		params.MaskType, params.MaskStripe, params.MaskCell = lookPlan.maskType, mask.stripe, mask.cell
	}
	params.HaloNits, params.HaloShape, params.HaloPeakNits = float32(b.ReserveNits), float32(cfg.HalationShape), 0
	params.HaloMask = float32(request.HaloMask)
	if cfg.HalationStrobe {
		params.HaloPeakNits = float32(b.HaloPeakNits)
	}
	if l.halation {
		params.Halos = [3]*gpu.Texture{p.slots[ring[0]].halo, p.slots[ring[1]].halo, p.slots[ring[2]].halo}
	}
	params.SeamSoften = float32(cfg.SeamSoften)
	params.MinFlash = float32(cfg.MinFlash)
	params.PhosphorDecay, params.BlackLift = float32(cfg.PhosphorDecay), float32(cfg.BlackLift)
	params.FlashBalance = float32(cfg.FlashBalance)
	if l.r.DecaySweep {
		params.Beam = params.Beam && decayPlanAllowed(*cfg, l.plan, l.fph)
		params.PhosphorDecay = float32(s.DecayValue)
	}
	params.Picture = l.pictureFrame
	// Damper wires only remove light, so the budget is unchanged.
	params.DamperRows, params.DamperStrength = l.damperRows, 0
	if cfg.Mask && cfg.DamperWires > 0 && lookPlan != nil {
		params.DamperStrength = float32(cfg.DamperStrength)
	}
	params.SlotNits = float32(b.SlotNits)
	// A/B: black between segments and until the new segment's first
	// picture, so no frame of one variant shows with the other's look.
	if l.ab && (s.Blank || !l.started) {
		params.SlotNits, params.BlackLift, params.HaloNits, params.HaloPeakNits = 0, 0, 0, 0
	}
	params.TemporalSeed = uint32(msc)
	return scaled, b, ms, true
}

// present records the beam pass (into the still and scaled, out of
// fullscreen), the OSD pass, and submits the image. It returns when the
// beam pass and the submit started; !ok: Run must return.
func (l *renderLoop) present(s *Snapshot, scaled bool, b budget.Result) (tRefresh, tSubmit time.Time, ok bool) {
	r, d, p, ring := l.r, l.d, l.p, &l.ring
	var err error
	if l.pacing != nil {
		l.pacing.feedback(s.PacingFeedback)
		l.pacingDecision, err = l.pacing.refresh(l.ctx, s, FrameTarget(s, l.submitted, l.lastSubmittedMSC))
		if err != nil {
			return tRefresh, tSubmit, false
		}
	}
	tRefresh = time.Now()
	out := l.target
	if scaled {
		if l.still == nil {
			if l.still, err = d.NewTexture(l.w, l.h, 16); err != nil {
				return tRefresh, tSubmit, l.fail(err.Error())
			}
		}
		out = l.still
	}
	if err = d.Refresh(out, p.slots[ring[0]].texture, p.slots[ring[1]].texture, p.slots[ring[2]].texture, l.params); err != nil {
		return tRefresh, tSubmit, l.fail(err.Error())
	}
	if l.pacing != nil {
		l.pacingDecision.ActualSubmitNS = d.PacedRefreshSubmitNS()
	}
	if scaled {
		if err = d.ScaleEncoded(l.target, l.still); err != nil {
			return tRefresh, tSubmit, l.fail(err.Error())
		}
	}
	// OSD is a second, unstrobed pass after the fixed beam/mask/output pass.
	mapping := budget.PQRelative
	if r.Config.PQMapping == "absolute" {
		mapping = budget.PQAbsolute
	}
	code, _ := budget.Encode(min(.5*r.Config.ReferenceNits, b.CeilingNits), r.Config.ReferenceNits, mapping)
	if r.DecaySweep {
		code, _ = budget.Encode(min(2, b.CeilingNits), r.Config.ReferenceNits, mapping)
	}
	code = math.Floor(code*1023) / 1023
	// The OSD is a second GPU pass; skip it entirely while hidden.
	if s.OSDVisible {
		if err = r.Display.Overlay(l.frame, &s.OSD, float32(code)); err != nil {
			return tRefresh, tSubmit, l.fail(err.Error())
		}
	}
	if l.ctx.Err() != nil {
		return tRefresh, tSubmit, false
	}
	var heldNS int64
	if sweep := r.SlackSweep; sweep != nil {
		heldNS = sweep.waitBeforeSubmit(l.submitted + 1)
		if l.ctx.Err() != nil {
			return tRefresh, tSubmit, false
		}
	}
	tSubmit = time.Now()
	if l.pacing != nil {
		if log, ok := r.Display.(pacingRecorder); ok {
			log.RecordPacing(l.submitted+1, l.pacingDecision)
		}
	}
	if err = r.Display.Submit(); err != nil {
		return tRefresh, tSubmit, l.fail(err.Error())
	}
	if l.pacing != nil {
		// Read the GPU outside the estimator mutex: deband callbacks own
		// the GPU object guard before entering the source gate.
		gpuNS := d.GPUTimeNS()
		l.pacing.mu.Lock()
		// CPU recording and submission cost is a conservative lower bound on
		// completion; GPU timer, when available, raises it separately below.
		cost := present.MonotonicNS() - l.pacingDecision.ActualStartNS - heldNS
		if gpuNS > 0 {
			cost = max(cost, int64(gpuNS))
		}
		l.pacing.estimator.Complete(l.pacingDecision.ActualStartNS, l.pacingDecision.ActualStartNS+cost)
		l.pacing.mu.Unlock()
	}
	r.firstFrame.Store(true)
	return tRefresh, tSubmit, true
}

// finish logs a slow refresh, reads the GPU diagnostics and publishes the
// refresh's status. False when Run must return (the device was lost).
func (l *renderLoop) finish(msc uint64, mediaSeconds, speed float64, ms *mediaState, tRefresh, tSubmit time.Time) bool {
	r, d := l.r, l.d
	// Stage timing for slow refreshes only (a whole refresh is 4.17 ms at
	// 240 Hz): acquire = waiting for a swapchain image (compositor
	// releasing buffers); prepare = media/plan work; beam = recording the
	// GPU pass (blocks if libplacebo waits on earlier GPU work); present
	// = overlay + queue submit/present.
	if tDone := time.Now(); !l.first && !l.tBegin.IsZero() && tDone.Sub(l.tBegin) > 3*time.Millisecond && r.SlackSweep == nil {
		select {
		case l.slowLog <- fmt.Sprintf("event=slow_refresh total_ms=%.2f acquire_ms=%.2f prepare_ms=%.2f beam_ms=%.2f present_ms=%.2f msc=%d\n",
			millis(tDone.Sub(l.tBegin)), millis(l.tAcquired.Sub(l.tBegin)), millis(tRefresh.Sub(l.tAcquired)), millis(tSubmit.Sub(tRefresh)), millis(tDone.Sub(tSubmit)), msc):
		default:
		}
	}
	if r.Config.Diag.GPUTime {
		if ns := d.GPUTimeNS(); ns > 0 {
			r.gpuLastNS.Store(ns)
			storeMax(&r.gpuMaxNS, ns)
		}
		storeMax(&r.lockWaitMaxNS, d.LastRefreshObjectWaitNS())
	}
	l.submitted++
	if msc > 0 {
		l.lastSubmittedMSC = msc
	}
	feedback := d.PollClamps() // Diagnostic counts never change beam state.
	r.clamped.Store(feedback.ClampedPixels)
	r.skipped.Store(feedback.ClampsSkipped)
	r.clampSubmitted.Store(feedback.Submitted)
	r.clampCompleted.Store(feedback.Completed)
	if feedback.Failed {
		return l.fail("GPU DEVICE LOST")
	}
	if l.started {
		if l.firstPicturePresentID == 0 {
			l.firstPicturePresentID = l.submitted
		}
		message, allowed := l.playingMessage, l.plan.Beam
		if ms != nil {
			message, allowed = ms.message, l.plan.Beam && !ms.stopBeam
		}
		r.publish(l.status, Status{Message: message, Ready: true, BeamAllowed: allowed, FramePresented: l.first, MediaPTS: mediaSeconds, Speed: speed, BeamHz: l.plan.CRTHz, Generation: l.generation, StartupPresentID: l.firstPicturePresentID})
	} else if l.first {
		r.publish(l.status, Status{FramePresented: true})
	}
	l.first = false
	return true
}
