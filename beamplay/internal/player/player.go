// Package player keeps SDL input independent of media and GPU calls.
package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/osd"
	"beamplay/internal/pipeline"
	"beamplay/internal/present"
	"context"
	"fmt"
	"image"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type Audio interface {
	UpdateClock(audio.Clock)
	Status() audio.PlaybackStatus
	CloseAsync() <-chan struct{}
	RequestDeviceChange()
	Nudge(float64)
	SetOffset(float64)
	RebaseOffset(string, float64) error
}

// Window calls belong exclusively to the main SDL OS thread. Renderer may
// block in native acquisition; it cannot prevent this owner from hiding on Esc.
type Window interface {
	Show() error
	Hide()
	PollEvents() (present.Events, error)
}

// StartupWindow reports settled compositor geometry without blocking input.
type StartupWindow interface {
	StartupReady() bool
}

// StateObserver receives input-owned safety transitions, never render IO.
type StateObserver interface{ StateChanged(Snapshot) }

const startupTimeout = 2 * time.Second

func startupExpired(start, now time.Time) bool { return now.Sub(start) >= startupTimeout }

type Renderer interface {
	Run(context.Context, *atomic.Pointer[Snapshot], chan<- Status)
}
type AudioControls interface {
	AudioEvents(AudioInput) audio.PlaybackStatus
}
type CriticalEvents interface{ CriticalStatus() Status }

type Status struct {
	// Notification carries a message without replacing the render clock or readiness.
	Notification, PanelFailed          bool
	Message                            string
	Ready, BeamAllowed, FramePresented bool
	Fatal                              bool
	MediaPTS, Speed                    float64
	// BeamHz is the planned tube rate; zero from renderers without a plan.
	BeamHz     float64
	Generation uint64
	// Native playback's first submitted decoded picture. Zero opts out for
	// patterns and stand-in renderers; the input owner qualifies startup.
	StartupPresentID uint64
	StartupPending   bool // native owner has not submitted its first picture yet
}
type Snapshot struct {
	PacingFeedback present.Feedback
	PhaseSource    string
	TimingReason   string
	Beam, Paused   bool
	TimingReady    bool
	// Windowed: out of fullscreen (or switching); the renderer keeps the
	// beam off whatever Beam says.
	Windowed              bool
	WhiteNits, MeasuredHz float64
	// Only a viewer's B press can authorize a slow rate on the render thread.
	approvedSlowHz      float64
	MSC, SeekGeneration uint64
	// PresentID is the newest drained feedback's request ID (presented or
	// discarded). Renderers subtract it from their submit count to learn how
	// many frames are still queued ahead of the next one.
	PresentID uint64
	// Answers counts Left, Right and Space presses for the T4 match test.
	Answers        [3]uint64
	SeekSeconds    float64
	ElapsedSeconds float64
	OSD            [192]uint32
	// OSDVisible is false once the OSD has been idle for osdLinger; the
	// renderer then skips the overlay pass entirely.
	OSDVisible bool
	// DecayScene/DecayValue are set only by the calibration mode.
	DecayScene string
	DecayValue float64
	// AB is set during a blind A/B test: Variant picks the preset (0 = A,
	// 1 = B; the renderer switches at seek generations), Blank draws black.
	AB, Blank bool
	Variant   int
	// Tune holds the live-tuned knobs of the preset on screen (letter keys);
	// the renderer uses them instead of the preset's when TuneActive.
	Tune       TuneValues
	TuneActive bool
	// Look is the live look (control socket look; nil: the launch presets).
	// The renderer switches to it at a seek generation (look.go).
	Look *lookSet
}

// Model owns safety on the input thread. Clamp counts are diagnostic under the
// owner's updated policy; missed-present bursts still disable beam.
type Model struct {
	Safety                               pipeline.Safety
	Config                               config.Config
	TimingReady, MediaReady, BeamAllowed bool
	BeamHz                               float64 // planned tube rate; 0 = unknown
	approvedSlowHz                       float64 // anchored to B, never to a later measurement
	fileGeneration                       uint64  // first seek generation of this film
	Message, Blocked                     string
	TimingReason                         string
	PhaseSource                          string
	MeasuredHz                           float64
	MSC, missed, presentID               uint64
	misses                               missHistory
	pacingFeedback                       present.Feedback
	answers                              [3]uint64
	SeekGeneration                       uint64
	SeekSeconds                          float64
	MediaPTS                             float64
	AVOffset                             float64
	Clamped, ClampsSkipped               uint64
	mediaGeneration                      uint64
	startupBeam                          startupBeam
	ab                                   *ABSession
	compare                              *compareState
	decay                                *decayState
	tune                                 *tuneState
	slackSweep                           *SlackSweep
	abWhite                              [2]float64
	// Volume (0-1, clamped) and Muted are the audio gain; gainAudio/gainApplied
	// what was last handed to the audio owner.
	Volume      float64
	Muted       bool
	gainAudio   Audio
	gainApplied float64
	// screen is the fullscreen <-> window switch (control socket).
	screen screenState
	// look is the live look on screen (control socket look; nil: the launch
	// config), lookPath its preset file for status.
	look     *lookSet
	lookPath string
	// lookUser is the config under the launch shader (play --look), or with
	// play --source and no shader the launch config without the layer
	// (attachSource); nil: Config. A successful live look updates this base.
	lookUser   *config.Config
	lookReload func() (config.Config, string, error)
	// source is the source layer over the look (source.go; play --source
	// and the source command), lookRaw the look on screen without it (nil:
	// lookConfig, no source layer has been applied yet).
	source  config.Source
	lookRaw *config.Config
}

func NewModel(c config.Config) Model {
	c = config.ForLaunch(c)
	s := pipeline.NewSafety()
	return Model{Safety: s, Config: c, Message: "LOADING - ESC QUITS", Volume: config.ClampVolume(c.Volume), gainApplied: 1}
}
func (m *Model) Events(e present.Events) {
	m.events(e, keyBindings(&e))
}

func (m *Model) events(e present.Events, input keyActions) {
	// Misses in this batch happened under the beam state from before it: the
	// same batch may turn the beam off below.
	beamBefore := m.Safety.Beam
	if m.Config.Pacing == "compositor" && e.Presented && !e.Feedback.Discarded {
		m.pacingFeedback = e.Feedback
	}
	previousTimingReason := m.TimingReason
	m.TimingReason = e.TimingReason
	m.PhaseSource = e.PhaseSource
	m.TimingReady, m.MeasuredHz, m.MSC = e.TimingReady, e.MeasuredHz, e.TargetMSC
	if !m.startupBeam.observe(&e) {
		m.TimingReady = false
		if e.TimingReady {
			m.TimingReason = "waiting for steady startup presents"
		}
	}
	if e.Presented && e.Feedback.PresentID > m.presentID {
		m.presentID = e.Feedback.PresentID
	}
	if !m.TimingReady {
		m.Safety.Beam = false
		if e.TimingReason != "" {
			m.Safety.Reason = e.TimingReason
		}
	} else if previousTimingReason != "" && m.Safety.Reason == previousTimingReason {
		m.Safety.Reason = "safe mode: beam off"
	}
	if e.FeedbackFailed {
		const reason = "HARDWARE PRESENT TIMING UNAVAILABLE - RESTART PLAYER"
		if m.Blocked == "" {
			fmt.Fprintf(os.Stderr, "event=beam_blocked reason=%q restart_required=true\n", reason)
		}
		m.Blocked = reason
	}
	if e.PropertiesChanged {
		m.Blocked = "OUTPUT CHANGED - RESTART TO REPROBE"
		if e.PropertiesReason != "" {
			m.Blocked += ": " + e.PropertiesReason
		}
	}
	if m.Blocked != "" {
		m.Safety.Beam = false
		m.Safety.Reason = m.Blocked
	}
	// Esc wins even when Space/B arrive in the same SDL batch.
	if input.keys&1 != 0 {
		m.Safety.Key(27)
		return
	}
	if input.keys&2 != 0 {
		m.Safety.Key(' ')
	}
	if input.keys&2 != 0 {
		m.answers[2]++
	}
	if input.seekDelta < 0 {
		m.answers[0]++
	} else if input.seekDelta > 0 {
		m.answers[1]++
	}
	if input.keys&4 != 0 {
		m.beamKey()
	}
	if input.seekDelta != 0 && m.ab == nil { // the A/B test owns seeking
		target := m.seekPosition() + input.seekDelta
		m.SeekGeneration++
		m.SeekSeconds = max(0, target)
		m.Message = "SEEKING - ESC QUITS"
	}
	var misses, delayed uint64
	if e.Missed > m.missed {
		misses = e.Missed - m.missed
		m.missed = e.Missed
		m.misses.add(time.Now(), misses, beamBefore)
	}
	sweep := m.slackSweep
	if sweep != nil {
		delayed = sweep.delayedMisses(&e, misses)
	}
	// In a composited window, count misses without feeding the burst cut-off.
	if misses > 0 && m.screen.full() {
		now := missTimestamp(e)
		if delayed > 0 {
			sweep.missed(&m.Safety, now, delayed)
		}
		if ordinary := misses - delayed; ordinary > 0 {
			beam, bursts := m.Safety.Beam, m.Safety.Bursts
			m.Safety.Missed(now, ordinary)
			if sweep != nil {
				sweep.normalMissed(ordinary, beam && m.Safety.Bursts != bursts)
			}
		}
	}
}

// beamKey is one B press: toggle only with qualified timing, media and
// cadence and nothing blocked; otherwise the beam stays off with the reason.
// The control socket's beam command uses exactly this gate.
func (m *Model) beamKey() { m.toggleBeam(false) }

func (m *Model) toggleBeam(automatic bool) {
	switch {
	case m.Blocked != "":
		m.Safety.Beam = false
		m.Safety.Reason = m.Blocked
	case m.slowPlanPending():
		// beamReason reports the temporary wait until the first picture.
		return
	case m.beamReady():
		if automatic && !beamRateAllowed(m.approvedSlowHz, m.BeamHz) {
			m.Safety.Reason = m.slowBeamReason()
			return
		}
		m.Safety.Key('B')
		if !automatic {
			m.approvedSlowHz = 0
			if m.Safety.Beam && !m.autoBeamRate() {
				m.approvedSlowHz = m.BeamHz
			}
		}
	case !m.screen.full():
		m.Safety.Beam = false
		m.Safety.Reason = windowedReason
	default:
		m.Safety.Beam = false
		m.Safety.Reason = "HARDWARE TIMING OR CADENCE NOT READY"
		if m.TimingReason != "" {
			m.Safety.Reason = m.TimingReason
		}
	}
}

// missTimestamp is when this batch's misses were seen: the newest presented
// feedback's scanout time. A discarded feedback has no timestamp (ns=0) and
// would corrupt the burst windows, so it is skipped; with no presented
// feedback in the batch the monotonic clock (same base) stands in.
func missTimestamp(e present.Events) int64 {
	if !e.Feedback.Discarded && e.Feedback.TimestampNS > 0 {
		return e.Feedback.TimestampNS
	}
	for i := min(e.FeedbackCount, len(e.Feedbacks)) - 1; i >= 0; i-- {
		if f := e.Feedbacks[i]; !f.Discarded && f.TimestampNS > 0 {
			return f.TimestampNS
		}
	}
	return present.MonotonicNS()
}

// osdLinger is how long the OSD stays up after anything it shows changes or a
// key is pressed. Errors and blocked states keep it up.
var osdLinger = 3 * time.Second

// Snapshot returns the full state with the OSD rendered and visible.
func (m *Model) Snapshot() Snapshot {
	s := m.state()
	osd.Encode(&s.OSD, m.osdText(s))
	s.OSDVisible = true
	return s
}

// state is Snapshot without the OSD, cheap enough for every 1 ms poll.
func (m *Model) state() Snapshot {
	s := Snapshot{PhaseSource: m.PhaseSource, Beam: m.Safety.Beam && m.TimingReady && m.MediaReady && m.Blocked == "" && m.screen.full(), Windowed: !m.screen.full(), Paused: m.Safety.Paused, TimingReady: m.TimingReady, WhiteNits: m.Config.WhiteNits, MeasuredHz: m.MeasuredHz, approvedSlowHz: m.approvedSlowHz, MSC: m.MSC, PresentID: m.presentID, Answers: m.answers, SeekGeneration: m.SeekGeneration, SeekSeconds: m.SeekSeconds}
	if m.Config.Pacing == "compositor" {
		s.PacingFeedback = m.pacingFeedback
	}
	s.TimingReason = m.TimingReason
	m.abApply(&s)
	m.compareApply(&s)
	m.lookApply(&s)
	m.tuneApply(&s)
	m.decayApply(&s)
	return s
}

// osdKey is the part of the OSD whose change brings it back: beam mode,
// white and the message/reason. The miss count and phase source are shown
// but do not re-show it (they change every few seconds during playback and
// kept a second 4K pass running; the phase source flips with DRM matching).
func (m *Model) osdKey(s Snapshot) string {
	reason := m.Message
	if m.Safety.Reason != "" && m.Safety.Reason != "safe mode: beam off" {
		reason = m.Safety.Reason
	}
	key := fmt.Sprintf("%t %t %.0f %s %d %s", s.Beam, s.Paused, s.WhiteNits, reason, s.Variant, m.tune.key())
	if m.decay != nil {
		key += fmt.Sprintf(" %s %g", s.DecayScene, s.DecayValue)
	}
	return key
}

// osdText changes only when something worth showing changes (no per-refresh
// counters), so the input loop can cache the encoded glyphs.
func (m *Model) osdText(s Snapshot) string {
	if m.slackSweep != nil {
		return slackNotice
	}
	if m.decay != nil {
		return m.decayText(s)
	}
	if m.compare != nil {
		return m.compareOSDText(s)
	}
	if m.ab != nil {
		return m.abOSDText(s)
	}
	mode := "BEAM OFF"
	if s.Beam {
		mode = "BEAM ON"
	}
	if m.Config.PresentQueue == 1 || m.Config.PresentQueue == 2 {
		mode += fmt.Sprintf(" QUEUE %d", m.Config.PresentQueue)
	}
	if s.Paused {
		mode += " PAUSED"
	}
	reason := m.Message
	if m.Safety.Reason != "" && m.Safety.Reason != "safe mode: beam off" {
		reason = m.Safety.Reason
	}
	// No measured A/V drift here: it changes every few ms, which kept the OSD
	// (a second 4K GPU pass) visible for the whole film.
	if t := m.tune.recent(time.Now()); t != "" {
		reason = t
	}
	return fmt.Sprintf("ESC QUITS  SPACE PAUSES  B BEAM\n%s %s W %.0F\n%s MISS %d", mode, m.PhaseSource, s.WhiteNits, reason, m.missed)
}

// sticky reports states whose OSD must stay up (errors, blocked output).
func (m *Model) sticky() bool {
	return m.Blocked != "" || strings.HasPrefix(m.Message, "MEDIA ERROR") || strings.HasPrefix(m.Safety.Reason, "missed present burst")
}

// Run does not wait for renderer shutdown on Esc. The caller must retain its
// native owners until renderer Done; a timed-out GPU call is quarantined.
func Run(ctx context.Context, w Window, r Renderer, caps Capabilities, c config.Config, onShown func() error) (<-chan struct{}, error) {
	return run(ctx, w, r, caps, c, onShown, nil)
}

// RunControlled is Run driven by a control socket client (ui/PROTOCOL.md):
// commands and status go through srv; the exit event is queued on return
// (the caller's srv.Close flushes it). A nil srv is plain Run.
func RunControlled(ctx context.Context, w Window, r Renderer, caps Capabilities, c config.Config, onShown func() error, srv *ControlServer) (<-chan struct{}, error) {
	if srv == nil {
		return Run(ctx, w, r, caps, c, onShown)
	}
	ctl := newControlLoop(srv, caps)
	done, err := run(ctx, w, r, caps, c, onShown, ctl)
	ctl.exit(exitReason(ctx, err), err)
	return done, err
}

func run(ctx context.Context, w Window, r Renderer, caps Capabilities, c config.Config, onShown func() error, ctl *controlLoop) (<-chan struct{}, error) {
	ctx, cancel := context.WithCancel(ctx)
	m := NewModel(c)
	sweep := caps.SlackSweep
	m.slackSweep = sweep
	m.attachScreen(caps.Fullscreen)
	if src := caps.AB; src != nil {
		if a, white := src.ABSession(); a != nil {
			m.abWhite = white
			m.attachAB(a, time.Now())
		}
	}
	if src := caps.Compare; src != nil {
		if names, white := src.CompareSet(); len(names) > 0 {
			m.compare = &compareState{names: names, white: white}
		}
	}
	if src := caps.Decay; src != nil {
		if scene := src.DecayCalibration(); scene != "" {
			m.decay = &decayState{scene: scene, index: 3}
		}
	}
	m.lookReload = caps.LookUserConfig
	m.attachSource(caps.SourceOrigin)
	if src := caps.Tune; src != nil && m.ab == nil && m.decay == nil {
		if base := src.TuneBase(); len(base) > 0 {
			if m.lookRaw != nil && len(base) == 1 {
				// Tuning saves the shader, never the source layer.
				base = []config.Config{*m.lookRaw}
			}
			m.tune = newTuneState(base)
		}
	}
	if src := caps.LookOrigin; src != nil {
		if path, user := src.LookOrigin(); path != "" {
			m.lookPath, m.lookUser = path, &user
		}
	}
	if observer := caps.LookObserver; observer != nil {
		observer.LookChanged(m.lookPath, m.Config)
	}
	if src := caps.Start; src != nil && m.ab == nil {
		if start := src.Start(); start > 0 {
			m.SeekGeneration++
			m.SeekSeconds = start
		}
	}
	var listRun *playlistRun
	if caps.Playlist != nil {
		listRun = caps.Playlist.attach(caps)
	}
	var settings *nativePanel
	if caps.Panel != nil && m.tune != nil {
		looks := ctl
		if listRun != nil {
			looks = listRun.live
		} else if looks == nil {
			looks = newControlLoop(nil, caps)
		}
		settings = &nativePanel{output: caps.Panel, pointer: caps.PanelPointer, looks: looks}
		if caps.PlaybackBar != nil {
			settings.direct = caps.PlaybackBar.Direct
			settings.bar = &playbackUI{owner: settings, playlist: caps.Playlist, lastAt: image.Pt(-1, -1)}
			defer func() {
				if settings.bar.kit != nil {
					settings.bar.kit.Close()
				}
			}()
		}
		if ctl != nil {
			ctl.settings = settings
		}
		defer func() {
			if settings.form != nil {
				settings.form.Close()
			}
		}()
	}
	var snapshot atomic.Pointer[Snapshot]
	first := m.Snapshot()
	snapshot.Store(&first)
	status := make(chan Status, 8)
	done := make(chan struct{})
	if err := w.Show(); err != nil {
		cancel()
		close(done)
		return done, err
	}
	if listRun != nil {
		defer func() {
			listRun.checkpoint(&m, time.Now(), false)
			// Esc can arrive before the decoder's first position. Keep the
			// selected start in that case, too.
			caps.Playlist.save()
		}()
	}
	started := false
	defer func() {
		if !started {
			close(done)
		}
	}()
	startRenderer := func() {
		started = true
		go func() { defer close(done); r.Run(ctx, &snapshot, status) }()
	}
	startup := caps.Startup
	if startup == nil {
		startRenderer()
	}
	gainSource := caps.Control
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	defer cancel()
	shownRecorded := false
	// Automatic startup and an optional test duration. Miss withdrawal always
	// leaves B to the viewer; AutoBeamOnce also stops after other withdrawals.
	autoBeam, quitAfter := c.Diag.AutoBeam, c.Diag.QuitAfter
	if sweep != nil {
		quitAfter = 0 // the sweep ends the run itself
	}
	autoBeamWas, autoBeamOff := false, time.Time{}
	// Set once automatic beam-on has pressed B; autoBeamBursts is the burst
	// count at that press. Start-up misses before the first press do not count.
	autoBeamArmed, autoBeamBursts := false, uint64(0)
	var osdCache [192]uint32
	var osdLast, osdKeyLast string
	var osdBuilt time.Time
	osdUntil := time.Now().Add(osdLinger)
	startupOrigin := time.Now()
	origin := startupOrigin
	avLogger := avLog{origin: startupOrigin}
	for {
		select {
		case <-ctx.Done():
			w.Hide()
			return done, nil
		case s := <-status:
			if s.Message != "" {
				m.Message = s.Message
			}
			if settings != nil {
				if s.PanelFailed {
					_ = settings.close(ctl.connected())
					if settings.bar != nil {
						settings.bar.hide()
					}
				} else if s.Notification && strings.HasPrefix(s.Message, "SUBTITLES: ") &&
					settings.bar != nil && (settings.direct || !ctl.connected()) {
					settings.bar.notice("subtitles · "+strings.TrimPrefix(s.Message, "SUBTITLES: "), true, time.Now())
				}
			}
			if !s.Notification {
				if s.StartupPending {
					m.startupBeam.required = true
				}
				m.startupBeam.begin(s.StartupPresentID)
				m.MediaReady, m.BeamAllowed = s.Ready, s.BeamAllowed
				if s.Ready {
					m.setBeamHz(s.BeamHz)
				}
				if s.Ready && !s.BeamAllowed {
					// The renderer withdrew beam (e.g. a media error): keep the
					// OSD honest instead of showing BEAM ON over a beam-off frame.
					m.Safety.Beam = false
				}
				m.MediaPTS = s.MediaPTS
				if s.Ready {
					m.mediaGeneration = s.Generation
				}
			}
			if s.FramePresented && !shownRecorded && onShown != nil {
				shownRecorded = true
				go func() {
					if err := onShown(); err != nil {
						offer(status, Status{Message: err.Error(), Fatal: true})
					}
				}()
			}
			if s.Fatal {
				m.Safety.Beam = false
				m.Blocked = s.Message
				w.Hide()
				cancel()
				return done, fmt.Errorf("player: %s", s.Message)
			}
		case <-ticker.C:
		}
		if critical := caps.Critical; critical != nil {
			s := critical.CriticalStatus()
			if s.FramePresented && !shownRecorded && onShown != nil {
				shownRecorded = true
				go func() {
					if err := onShown(); err != nil {
						offer(status, Status{Message: err.Error(), Fatal: true})
					}
				}()
			}
			if s.Fatal {
				w.Hide()
				cancel()
				return done, fmt.Errorf("player: %s", s.Message)
			}
		}
		e, err := w.PollEvents()
		// A connected control client owns every binding except Esc, so
		// filter before the audio nudge keys reach the audio owner.
		var ct controlTick
		if ctl != nil && err == nil {
			ct = ctl.step(&m, &e, started, time.Now())
			if ct.disconnected {
				osdUntil = time.Now().Add(osdLinger) // the normal OSD returns
			}
		}
		if settings != nil && err == nil {
			if ctl == nil && settings.looks.look != nil {
				settings.looks.lookStep(&m)
			}
			settings.poll(&m, &e, ctl.connected(), time.Now())
		}
		if listRun != nil && err == nil && !e.PropertiesChanged {
			if listErr := listRun.step(&m, &e, started, time.Now()); listErr != nil {
				w.Hide()
				if _, restart := listErr.(*RestartEntry); restart && (m.Blocked != "" || e.FeedbackFailed) {
					return done, fmt.Errorf("playlist position saved; hardware timing blocked, restart manually")
				}
				return done, listErr
			}
		}
		input := keyBindings(&e)
		var audioStatus audio.PlaybackStatus
		if controls := caps.Audio; controls != nil {
			audioStatus = controls.AudioEvents(audioInput(e.AudioDevices, input))
			m.AVOffset = audioStatus.AVOffsetSeconds
		}
		if gainSource != nil {
			m.applyGain(gainSource.ControlAudio())
		}
		if caps.Diagnostics != nil {
			d := caps.Diagnostics()
			m.Clamped, m.ClampsSkipped = d.Clamped, d.ClampsSkipped
		}
		if err != nil || e.PropertiesChanged {
			// A changed physical output invalidates even the beam-off encoding
			// budget. Hide immediately rather than showing stale R/P values.
			w.Hide()
			cancel()
			if err != nil {
				return done, fmt.Errorf("player output: %w", err)
			}
			return done, fmt.Errorf("player output changed: %s; restart to re-probe", e.PropertiesReason)
		}
		m.events(e, input)
		beamInput := input.keys&4 != 0 || ct.beam
		if settings != nil && settings.bar != nil {
			beamInput = beamInput || settings.bar.beamInput
			settings.bar.beamInput = false
		}
		if beamInput {
			autoBeam = false // the owner took over B
		}
		// Fullscreen <-> window switch: SDL window calls on this thread.
		m.screenStep(time.Now(), started, beamInput)
		// Seen off before arming: otherwise a burst in this step re-arms at once
		// (autoBeamOff still zero) instead of 2 s later.
		if autoBeam && !m.Safety.Beam && autoBeamWas {
			autoBeamOff = time.Now()
			fmt.Fprintf(os.Stderr, "event=auto_beam on=false elapsed_s=%.3f reason=%q\n", time.Since(origin).Seconds(), m.Safety.Reason)
			if c.Diag.AutoBeamOnce || strings.HasPrefix(m.Safety.Reason, "missed present burst:") {
				autoBeam = false // no re-arm for a viewer (DESIGN.md): B is theirs now
			}
		}
		// A miss burst after automatic beam-on ends it for good, in whatever
		// order things happened: a timing loss may have turned the beam off a
		// step before the burst limit tripped.
		if autoBeam && autoBeamArmed && m.Safety.Bursts != autoBeamBursts {
			autoBeam = false
			fmt.Fprintf(os.Stderr, "event=auto_beam ended=true elapsed_s=%.3f reason=%q\n", time.Since(origin).Seconds(), "missed present burst")
		}
		if autoBeam && started && !m.Safety.Beam && !m.Safety.Quit && m.beamReady() && m.autoBeamRate() && time.Since(autoBeamOff) > 2*time.Second {
			m.Safety.Key('B')
			autoBeamArmed, autoBeamBursts = true, m.Safety.Bursts
			fmt.Fprintf(os.Stderr, "event=auto_beam on=true elapsed_s=%.3f\n", time.Since(origin).Seconds())
		}
		autoBeamWas = m.Safety.Beam
		if quitAfter > 0 && started && time.Since(origin) >= quitAfter {
			fmt.Fprintf(os.Stderr, "event=quit_after elapsed_s=%.3f\n", time.Since(origin).Seconds())
			m.Safety.Key(27)
		}
		if started {
			m.abStep(input.keys, time.Now())
			actions := input.intents()
			actions.merge(ct.actions)
			m.applyActions(actions, time.Now())
			if rd := caps.Redraw; rd != nil {
				if generation, seconds, ok := rd.TakeRedraw(); ok {
					m.redrawStill(generation, seconds)
				}
			}
		}
		if m.Safety.Quit {
			w.Hide()
			cancel()
			return done, nil
		}
		if sweep != nil && started {
			if strings.HasPrefix(m.Message, "MEDIA ERROR") {
				sweep.finish(m.Message)
			} else {
				sweep.update(&e, m.MediaReady && m.startupBeam.first != 0, m.state().Beam, time.Now())
				// Measuring mode only: a burst at normal timing cut the beam
				// as usual; the next cycle turns it back on through the B gate.
				if sweep.rearm() && !m.Safety.Beam && m.beamReady() && beamRateAllowed(m.approvedSlowHz, m.BeamHz) {
					m.Safety.Key('B')
					sweep.rearmedBeam()
				}
			}
			if sweep.result != nil {
				w.Hide()
				cancel()
				if sweep.result.Reason != "" {
					return done, fmt.Errorf("player: %s", sweep.result.Reason)
				}
				return done, nil
			}
		}
		if !started {
			if !startup.StartupReady() {
				if startupExpired(startupOrigin, time.Now()) {
					w.Hide()
					return done, fmt.Errorf("player startup geometry did not settle within %s", startupTimeout)
				}
				continue
			}
			origin = time.Now()
			next := m.Snapshot()
			snapshot.Store(&next)
			startRenderer()
		}
		// Rebuild OSD glyphs only when its text changes (at most every 50 ms),
		// and hide it after osdLinger without changes or keys.
		next := m.state()
		now := time.Now()
		if settings != nil && settings.bar != nil && (settings.direct || !ctl.connected()) {
			settings.bar.observe(&m, next.Beam, beamInput, now)
		}
		avLogger.record(os.Stderr, now, &m, next.Beam, audioStatus)
		if input.keys != 0 || input.seekDelta != 0 || input.audioNudge != 0 {
			osdUntil = now.Add(osdLinger)
		}
		if now.Sub(osdBuilt) >= 50*time.Millisecond {
			osdBuilt = now
			if text := m.osdText(next); text != osdLast {
				osdLast = text
				osd.Encode(&osdCache, text)
				if key := m.osdKey(next); key != osdKeyLast {
					osdKeyLast = key
					osdUntil = now.Add(osdLinger)
				}
			}
		}
		next.OSD = osdCache
		next.OSDVisible = now.Before(osdUntil) || m.sticky() || m.decay != nil
		if m.ab != nil {
			next.OSDVisible = m.ab.osdVisible(now) || m.sticky()
		}
		if ctl.connected() && !c.Diag.OSDWithClient { // the shell's overlay replaces the OSD
			next.OSDVisible = m.sticky()
		}
		if sweep != nil {
			next.OSDVisible = sweep.visible(now)
		}
		next.ElapsedSeconds = time.Since(origin).Seconds()
		if observer := caps.StateObserver; observer != nil {
			observer.StateChanged(next)
		}
		snapshot.Store(&next)
		if ctl.connected() {
			ctl.publish(&m, &next, now)
		}
	}
}

// FrameTarget returns the vblank index the next submitted frame will land on.
// s.MSC is the index after the newest observed present; every frame already
// submitted but not yet fed back occupies one refresh ahead of it. Targets
// never repeat or regress, so rendering ahead cannot submit one beam phase
// twice, and a real miss (observed index jumping) re-anchors forward.
// Zero means hardware timing is unavailable.
func FrameTarget(s *Snapshot, submitted, lastTarget uint64) uint64 {
	if s == nil || s.MSC == 0 {
		return 0
	}
	queued := uint64(0)
	if submitted > s.PresentID {
		queued = submitted - s.PresentID
	}
	target := s.MSC + queued
	if lastTarget > 0 && target <= lastTarget {
		target = lastTarget + 1
	}
	return target
}
