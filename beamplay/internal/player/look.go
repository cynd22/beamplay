package player

// Live look (control socket `look`, ui/PROTOCOL.md): the running player
// switches to another preset without a restart when the preset differs from
// the running look only in config.LiveKeys, the keys A/B and compare switch
// live too.
//
// Who does what:
//   - Input thread (controlLoop.lookCommand): loads the preset with the
//     loader compare/ab use (config.Load), keeps the running window, probed
//     display, audio and diagnostic values, refuses any other difference
//     ("needs restart: k1, k2") and hands the config to the renderer
//     (LookSwitcher.SwitchLook).
//   - Picture owner, between source frames: plans the preset for the open
//     file (planVariant, pure) and allocates its media-sized textures if
//     their layout changes; reports the prepared set (LookEvent). The render
//     thread does nothing yet.
//   - Input thread (lookStep): puts the set in the snapshot and starts a
//     seek generation at the current position, as selectPreset does; tuning
//     restarts from the new preset; replies; status `look`.
//   - Picture owner: at that generation installs the set and draws the new
//     look.
//   - Render thread: at that generation notes the set; at the generation's
//     first picture it adopts the prepared plans (pointer assignments, no
//     planning), so pictures of the old look never show with the new look's
//     brightness budget or the other way round (no light step). The budget
//     and its ceiling then come from the new look every refresh, as for
//     A/B variants.

import (
	"beamplay/internal/config"
	"beamplay/internal/picture"
	"beamplay/internal/player/control"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// lookSet is a live look: the presets the render thread switches between
// (one: the look) and their plans for the file open when it was built.
// Immutable once reported.
type lookSet struct {
	path  string // absolute preset file
	cfgs  []config.Config
	plans []variantPlan
}

// LookEvent is the picture owner's answer to look request Seq: the prepared
// set, or why the look cannot be planned for the open file.
type LookEvent struct {
	Seq uint64
	Set *lookSet
	Err error
}

// LookSwitcher is implemented by renderers that switch the look live.
// SwitchLook validates and stores a request (input thread) and returns its
// sequence number; the outcome comes back on LookEvents.
type LookSwitcher interface {
	SwitchLook(path string, c config.Config) (uint64, error)
	LookEvents() <-chan LookEvent
}

// lookRequest is a validated look command (input thread -> picture owner).
type lookRequest struct {
	seq  uint64
	path string
	cfg  config.Config
}

// preparedLook is a set the picture owner built and reported, installed at
// the seek generation whose snapshot carries it. tex is nil when the
// current textures fit it.
type preparedLook struct {
	set    *lookSet
	setups []pictureSetup
	tex    *picture.Textures
}

// lookPreset loads a shader file for a live switch: the rule play --look
// uses (config.Layer, ui/PROTOCOL.md section 4). The shader's keys apply
// over the user's config (user: config.toml and flags, the look keys used
// where the shader sets none) except config.UserKeys, which are the running
// player's (running: the window, the probed display, audio); the
// diagnostics stay the running ones too.
func lookPreset(path string, user, running config.Config) (config.Config, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return config.Config{}, err
	}
	if fi.IsDir() {
		return config.Config{}, fmt.Errorf("%s is a directory", path)
	}
	if !fi.Mode().IsRegular() {
		return config.Config{}, fmt.Errorf("%s is not a regular file", path)
	}
	base, err := config.WithUserKeys(user, running)
	if err != nil {
		return config.Config{}, err
	}
	c, err := config.LayerFile(base, path)
	if err != nil {
		return config.Config{}, err
	}
	c = config.ForLaunch(c)
	if err := c.Validate(); err != nil {
		return config.Config{}, err
	}
	return c, nil
}

// LookOrigin is implemented by renderers that may start on a shader (play
// --look): its path ("" = none) and the user's config under it.
type LookOrigin interface {
	LookOrigin() (path string, user config.Config)
}

// LookObserver receives the effective config at launch and after successful
// live switches, on the input thread. It does no work on ordinary refreshes.
type LookObserver interface {
	LookChanged(path string, c config.Config)
}

// LookOrigin implements LookOrigin.
func (r *NativeRenderer) LookOrigin() (string, config.Config) { return r.LookPath, r.LookUser }

// lookUserConfig is the config live looks layer over: the one under the
// last successful shader apply, else the launch shader/config. The optional
// lookReload reader supplies a fresh base for each look command.
func (m *Model) lookUserConfig() config.Config {
	if m.lookUser != nil {
		return *m.lookUser
	}
	return m.Config
}

// lookConfig is the look on screen: the last switched-to preset, else the
// launch config.
func (m *Model) lookConfig() config.Config {
	if m.look != nil && len(m.look.cfgs) > 0 {
		return m.look.cfgs[0]
	}
	return m.Config
}

// lookBase is the look on screen without the source layer (source.go):
// what a source command lays its fixes over and what tuning saves.
func (m *Model) lookBase() config.Config {
	if m.lookRaw != nil {
		return *m.lookRaw
	}
	return m.lookConfig()
}

// applyLook makes a prepared set the look: into the snapshot, a seek
// generation at the current position (the renderer switches there). raw is
// the set's look without the source layer. A shader switch restarts tuning
// from the new preset; a source switch (keepTune) keeps it, since the
// shader under it is the same.
func (m *Model) applyLook(set *lookSet, raw config.Config, keepTune bool) {
	m.look, m.lookPath, m.lookRaw = set, set.path, &raw
	at := max(0, m.seekPosition())
	m.SeekGeneration++
	m.SeekSeconds = at
	if m.tune != nil && !keepTune {
		m.tune = newTuneState([]config.Config{raw})
	}
}

// lookApply puts the look and its white level into a snapshot (before
// tuning, which overrides the white).
func (m *Model) lookApply(s *Snapshot) {
	if m.look == nil {
		return
	}
	s.Look = m.look
	s.WhiteNits = m.look.cfgs[0].WhiteNits
}

// pendingLook is a look or source command in flight (controlLoop): the
// clients waiting for its reply, the look under the source layer, and for a
// source switch (isSource) the source layer it installs.
type pendingLook struct {
	panelEdit bool
	onDone    func(error)
	seq       uint64
	waiters   []lookWaiter
	path      string
	raw       config.Config
	user      *config.Config
	isSource  bool
	notice    string
	source    config.Source
}

// lookWaiter is one deferred reply.
type lookWaiter struct {
	id   json.RawMessage
	conn *controlConn
}

// lookCommand starts a live look switch (input thread). Refusals reply at
// once; otherwise the reply waits for the picture owner (lookStep).
func (l *controlLoop) lookCommand(m *Model, req *control.Request, started bool) error {
	return l.requestLook(m, req, started, l.cur)
}
func (l *controlLoop) requestLook(m *Model, req *control.Request, started bool, requester *controlConn) error {
	switch {
	case l.looker == nil:
		return errors.New("look unavailable")
	case m.ab != nil:
		return errors.New("the A/B test owns the look")
	case m.compare != nil:
		return errors.New("comparing presets: use preset")
	case !started:
		return errors.New("not started yet")
	case m.Safety.Quit:
		return errors.New("quitting")
	case req.Path == "":
		return errors.New("look needs path")
	case !filepath.IsAbs(req.Path):
		return errors.New("look: path must be absolute")
	case l.look != nil:
		return errors.New("look: another look is being prepared")
	case l.pending != nil || len(l.committed) > 0:
		return errors.New("look: a load is in progress")
	}
	path := filepath.Clean(req.Path)
	base := m.lookConfig()
	user := m.lookUserConfig()
	notice := ""
	if m.lookReload != nil {
		var err error
		user, notice, err = m.lookReload()
		if err != nil {
			return err
		}
	}
	raw, err := lookPreset(path, user, m.Config)
	if err != nil {
		return fmt.Errorf("look: %w", err)
	}
	// The source layer stays on top of the new shader (source.go).
	c, err := m.source.Apply(raw)
	if err != nil {
		return fmt.Errorf("look: %w", err)
	}
	live, fixed := config.LiveMismatch(base, c)
	if len(fixed) > 0 {
		return fmt.Errorf("needs restart: %s", strings.Join(fixed, ", "))
	}
	if len(live) == 0 {
		// The look on screen under another name: nothing to switch (no
		// re-seek); tuning restarts from it as for any switch. Its own
		// source keys may differ under the source layer: they are the ones
		// a later source change falls back to.
		m.lookPath, m.lookRaw, m.lookUser = path, &raw, &user
		if notice != "" {
			m.Message = notice
		}
		if m.tune != nil {
			m.tune = newTuneState([]config.Config{raw})
		}
		if l.lookObserver != nil {
			l.lookObserver.LookChanged(path, c)
		}
		l.reply(requester, req.ID, nil)
		l.statusNow = true
		return nil
	}
	seq, err := l.looker.SwitchLook(path, c)
	if err != nil {
		return err
	}
	l.look = &pendingLook{seq: seq, waiters: []lookWaiter{{req.ID, requester}}, path: path, raw: raw, user: &user, notice: notice}
	fmt.Fprintf(os.Stderr, "event=look_request seq=%d path=%q differing=%q\n", seq, path, strings.Join(live, ", "))
	return nil
}

// lookStep applies the picture owner's look reports (every tick, client or
// not, like loadStep).
func (l *controlLoop) lookStep(m *Model) {
	if l.looker == nil {
		return
	}
	events := l.looker.LookEvents()
	for range controlMaxPerTick {
		var ev LookEvent
		select {
		case ev = <-events:
		default:
			return
		}
		p := l.look
		if p == nil || p.seq != ev.Seq {
			continue
		}
		l.look = nil
		if ev.Err == nil && ev.Set == nil {
			ev.Err = errors.New("look: not prepared")
		}
		if ev.Err == nil && p.isSource {
			m.source = p.source
		}
		if ev.Err == nil {
			m.applyLook(ev.Set, p.raw, p.isSource || p.panelEdit)
			if p.panelEdit && m.tune != nil {
				m.tune.base[0] = p.raw
			}
			if p.notice != "" {
				m.Message = p.notice
			}
			if p.user != nil {
				m.lookUser = p.user
			}
			if l.lookObserver != nil && !p.isSource {
				l.lookObserver.LookChanged(m.lookPath, m.lookConfig())
			}
			l.statusNow = true
		}
		if p.onDone != nil {
			p.onDone(ev.Err)
		}
		for _, w := range p.waiters {
			l.reply(w.conn, w.id, ev.Err)
		}
		l.sourceNext(m)
	}
}

// reply answers a deferred command if its client is still connected.
func (l *controlLoop) reply(conn *controlConn, id json.RawMessage, err error) {
	if conn == nil || conn != l.cur {
		return
	}
	r := control.Reply{Ev: "reply", ID: id, OK: err == nil}
	if err != nil {
		r.Error = err.Error()
	}
	conn.send(control.Line(r))
}

// SwitchLook implements LookSwitcher (input thread): the request is left
// for the picture owner, which plans it between source frames.
func (r *NativeRenderer) SwitchLook(path string, c config.Config) (uint64, error) {
	if !r.Looks || r.AB != nil || len(r.CompareNames) > 0 {
		return 0, errors.New("look unavailable")
	}
	p := r.pictureLive.Load()
	if p == nil {
		return 0, errors.New("look: media not open")
	}
	req := &lookRequest{seq: r.lookSeq.Add(1), path: path, cfg: c}
	r.lookRequest.Store(req)
	p.poke()
	return req.seq, nil
}

// LookEvents implements LookSwitcher.
func (r *NativeRenderer) LookEvents() <-chan LookEvent { return r.lookEvents() }

func (r *NativeRenderer) lookEvents() chan LookEvent {
	r.lookOnce.Do(func() { r.lookChannel = make(chan LookEvent, 4) })
	return r.lookChannel
}

// emitLook never blocks the picture owner (the input thread drains the
// channel every tick; one look is in flight at a time).
func (r *NativeRenderer) emitLook(ev LookEvent) {
	select {
	case r.lookEvents() <- ev:
	default:
		fmt.Fprintf(os.Stderr, "event=look_event_dropped seq=%d\n", ev.Seq)
	}
}

// prepareLook is the picture owner's side of a look request: plan it for
// the open file (w x h field) and allocate textures if their layout differs
// from setups. It reports the outcome; nil when the look cannot be used.
func (r *NativeRenderer) prepareLook(req *lookRequest, plan func(config.Config) (variantPlan, error), setups []pictureSetup, alloc func([]pictureSetup) (*picture.Textures, error)) *preparedLook {
	started := time.Now()
	v, err := plan(req.cfg)
	if err != nil {
		r.emitLook(LookEvent{Seq: req.seq, Err: fmt.Errorf("look: %w", err)})
		return nil
	}
	next := []pictureSetup{v.setup}
	pl := &preparedLook{set: &lookSet{path: req.path, cfgs: []config.Config{req.cfg}, plans: []variantPlan{v}}, setups: next}
	if textureLayoutChanged(setups, next) {
		if pl.tex, err = alloc(next); err != nil {
			pl.tex.Close()
			r.emitLook(LookEvent{Seq: req.seq, Err: fmt.Errorf("look: %w", err)})
			return nil
		}
	}
	fmt.Fprintf(os.Stderr, "event=look_prepared seq=%d path=%q fph=%s crt_hz=%.6f beam=%t textures=%t ms=%.1f\n", req.seq, req.path, v.fph.String(), v.plan.CRTHz, v.plan.Beam, pl.tex != nil, millis(time.Since(started)))
	r.emitLook(LookEvent{Seq: req.seq, Set: pl.set})
	return pl
}

// lookAdoption is the render thread's side: the set a seek generation
// named waits for that generation's first picture.
type lookAdoption struct {
	current, pending *lookSet
}

// seek notes the set of a new seek generation (nil: no live look yet).
func (a *lookAdoption) seek(s *lookSet) {
	if s != nil && s != a.current {
		a.pending = s
	} else {
		a.pending = nil
	}
}

// take returns the set to adopt now (and makes it current), or nil.
func (a *lookAdoption) take() *lookSet {
	s := a.pending
	if s != nil {
		a.current, a.pending = s, nil
	}
	return s
}

// anyHalation: some preset of the set draws halation.
func anyHalation(cfgs []config.Config) bool {
	for _, c := range cfgs {
		if c.Halation > 0 {
			return true
		}
	}
	return false
}
