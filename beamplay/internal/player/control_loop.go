package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"
)

// ControlSource is implemented by renderers that can describe the open file
// to a control client. Every method is a cheap atomic read.
type ControlSource interface {
	MediaFile() string
	MediaDuration() float64
	ControlAudio() Audio
}

// ControlWindow is implemented by windows that can forward input and show
// the cursor. All three run on the input thread (the one calling PollEvents).
type ControlWindow interface {
	SetInputForward(bool)
	DrainInput([]present.InputEvent) int
	SetCursorVisible(bool)
}

// MediaTracks is the open file's tracks and chapters (subtitle headers
// dropped), for validating switches and the hello event.
type MediaTracks struct {
	Video           media.Metadata
	Audio           []media.AudioStream
	Subtitles       []media.SubtitleStream
	Chapters        []media.Chapter
	SidecarSubtitle string
}

// publishTracks reads the tracks once at open (picture owner, setup time).
func publishTracks(decoder *media.Decoder) *MediaTracks {
	t := &MediaTracks{Video: decoder.Metadata(), Audio: []media.AudioStream{}, Subtitles: []media.SubtitleStream{}, Chapters: []media.Chapter{}}
	if a, err := decoder.AudioStreams(); err == nil && a != nil {
		t.Audio = a
	}
	if s, err := decoder.SubtitleStreams(); err == nil && s != nil {
		for i := range s {
			s[i].Header = nil
		}
		t.Subtitles = s
	}
	if c, err := decoder.Chapters(); err == nil {
		t.Chapters = c
	}
	return t
}

// ControlTracks is implemented by renderers that can switch subtitle
// tracks live. MediaTracks and SubtitleTrack are atomic reads;
// SwitchSubtitle validates and stores a request (input thread).
type ControlTracks interface {
	MediaTracks() *MediaTracks
	SubtitleTrack() int
	SwitchSubtitle(track int) error
}

// trackSwitcher is the audio owner's live track switch (audio.Playback).
type trackSwitcher interface{ SwitchTrack(int) error }

type gainSetter interface{ SetGain(float64) }

// controlStatusInterval is the steady status rate while connected.
const controlStatusInterval = 100 * time.Millisecond

// controlMoveInterval coalesces forwarded mouse motion to at most 60/s.
const controlMoveInterval = time.Second / 60

// controlSeekEndMargin keeps seeks this far before the end of the file.
const controlSeekEndMargin = .5

// controlMaxPerTick bounds the commands applied in one 1 ms tick.
const controlMaxPerTick = 32

// controlLoop is the input-thread side of the control socket. Only the
// input loop touches it.
type controlLoop struct {
	settings             *nativePanel
	srv                  *ControlServer
	cur                  *controlConn
	src                  ControlSource
	win                  ControlWindow
	plan                 func() *PlanInfo
	timing               func() TimingFacts
	tracks               ControlTracks
	debandError          func() string
	defaultCursorVisible func() bool
	input                [present.InputCapacity]present.InputEvent
	lastStatus           time.Time
	lastEdge             control.Status
	edgeSent             bool
	statusNow            bool
	pendingMove          present.InputEvent
	movePending          bool
	lastMove             time.Time
	// Live load: loader is the renderer's (nil: unsupported); pending is
	// the newest load not answered yet, committed the answered ones whose
	// swap (the loaded event) is still to come.
	loader    ControlLoader
	pending   *pendingLoad
	committed []*pendingLoad
	// Live look (look.go): the renderer's switcher (nil: unsupported) and
	// the look command waiting for the picture owner.
	looker       LookSwitcher
	look         *pendingLook
	lookObserver LookObserver
	// queued is a source command waiting for that look (source.go).
	queued *queuedSource
}

// pendingLoad is a load command in flight.
type pendingLoad struct {
	onResult    func(error) // optional local playlist observer, called on failure or swap
	seq         uint64
	id          json.RawMessage
	conn        *controlConn
	start       float64
	audioOffset *float64
}

// controlTick is what one tick of commands asks of the input loop.
type controlTick struct {
	actions      modelActions // deferred preset/tune requests for this poll
	beam         bool         // the client took over the beam (stops auto-beam)
	disconnected bool         // the client left: the normal OSD returns
}

func newControlLoop(srv *ControlServer, caps Capabilities) *controlLoop {
	return &controlLoop{srv: srv, src: caps.Control, win: caps.ControlWindow,
		loader: caps.Loader, looker: caps.Look, lookObserver: caps.LookObserver,
		plan: caps.Plan, timing: caps.TimingFacts, tracks: caps.Tracks, debandError: caps.DebandFailure,
		defaultCursorVisible: caps.DefaultCursorVisible}
}

func (l *controlLoop) connected() bool { return l != nil && l.cur != nil }

// controlFilter leaves raw backend notifications while the shell owns keys.
// Esc is forwarded to the shell (which closes its menu or leaves playback).
// Window close and client disconnect remain independent exit paths.
func controlFilter(e present.Events) present.Events {
	e.Keys = nil
	e.Escape = false
	return e
}

// step applies pending socket messages, forwards input and filters e. It
// never blocks.
func (l *controlLoop) step(m *Model, e *present.Events, started bool, now time.Time) controlTick {
	var t controlTick
drain:
	for range controlMaxPerTick {
		var msg controlMsg
		select {
		case msg = <-l.srv.in:
		default:
			break drain
		}
		switch msg.kind {
		case controlConnect:
			l.cur = msg.conn
			l.edgeSent, l.statusNow, l.movePending = false, true, false
			if l.win != nil {
				l.win.SetInputForward(true)
			}
			l.cur.send(control.Line(l.hello(m)))
		case controlDisconnect:
			if msg.conn == l.cur {
				l.cur = nil
				t.disconnected = true
				if l.win != nil {
					l.win.SetInputForward(l.settings != nil && l.settings.bar != nil)
					// The client may have shown or hidden the cursor: back to
					// how the player started (hidden in fullscreen).
					if l.defaultCursorVisible != nil {
						l.win.SetCursorVisible(l.defaultCursorVisible())
					}
				}
			}
		case controlCommand:
			if msg.conn != l.cur {
				continue
			}
			if msg.req.Cmd == "load" { // answered when the file is open
				if err := l.loadCommand(m, &msg.req, started); err != nil {
					l.cur.send(control.Line(control.Reply{Ev: "reply", ID: msg.req.ID, Error: err.Error()}))
				}
				continue
			}
			if msg.req.Cmd == "look" || msg.req.Cmd == "source" { // answered when the look is prepared
				command := l.lookCommand
				if msg.req.Cmd == "source" {
					command = l.sourceCommand
				}
				if err := command(m, &msg.req, started); err != nil {
					l.cur.send(control.Line(control.Reply{Ev: "reply", ID: msg.req.ID, Error: err.Error()}))
				}
				continue
			}
			env := controlEnv{started: started, now: now}
			l.fill(&env)
			if l.win != nil {
				env.cursor = l.win.SetCursorVisible
			}
			actions, err := m.controlCommand(&msg.req, &env)
			t.actions.merge(actions)
			t.beam = t.beam || env.beam
			reply := control.Reply{Ev: "reply", ID: msg.req.ID, OK: err == nil}
			if err != nil {
				reply.Error = err.Error()
				if msg.req.Cmd == "tune" && msg.req.Action == "save" && l.settings != nil && l.settings.direct && l.settings.bar != nil {
					l.settings.bar.notice("save failed · "+err.Error(), true, now)
				}
			} else {
				reply.Path, reply.Details = env.replyPath, env.details
			}
			l.cur.send(control.Line(reply))
			if env.status {
				l.statusNow = true
			}
		}
	}
	l.loadStep(m)
	l.lookStep(m)
	if l.cur == nil {
		return t
	}
	if l.win != nil {
		n := l.win.DrainInput(l.input[:])
		for i := range n {
			ev := &l.input[i]
			if p := l.settings; p != nil && (p.pointer == nil || p.direct) {
				if ev.Kind == present.InputKey {
					key := present.KeyEvent{Key: ev.Key, Mods: ev.Mods, Repeat: ev.Repeat}
					if p.localKey(m, key, now) {
						continue
					}
				} else if p.direct && p.pointer != nil {
					p.localPointer(m, l.input[i:i+1], now)
					continue
				}
			}
			l.forward(ev, now)
		}
	}
	if l.movePending && now.Sub(l.lastMove) >= controlMoveInterval {
		l.movePending = false
		l.lastMove = now
		l.cur.send(control.Line(mouseEvent(&l.pendingMove)))
	}
	*e = controlFilter(*e)
	return t
}

func (l *controlLoop) forward(ev *present.InputEvent, now time.Time) {
	switch ev.Kind {
	case present.InputKey:
		l.cur.send(control.Line(keyEvent(ev)))
	case present.InputMove:
		if l.movePending { // accumulate relative motion of skipped moves
			ev.DX += l.pendingMove.DX
			ev.DY += l.pendingMove.DY
		}
		l.pendingMove, l.movePending = *ev, true
		if now.Sub(l.lastMove) >= controlMoveInterval {
			l.movePending = false
			l.lastMove = now
			l.cur.send(control.Line(mouseEvent(ev)))
		}
	case present.InputDown, present.InputUp, present.InputWheel, present.InputLeave:
		if l.movePending { // keep order: motion before a click or pointer leave
			l.movePending = false
			l.lastMove = now
			l.cur.send(control.Line(mouseEvent(&l.pendingMove)))
		}
		l.cur.send(control.Line(mouseEvent(ev)))
	}
}

func keyEvent(ev *present.InputEvent) control.Key {
	mods := []string{}
	for _, m := range [...]struct {
		bit  uint8
		name string
	}{{present.ModShift, "shift"}, {present.ModCtrl, "ctrl"}, {present.ModAlt, "alt"}, {present.ModGUI, "gui"}} {
		if ev.Mods&m.bit != 0 {
			mods = append(mods, m.name)
		}
	}
	return control.Key{Ev: "key", Key: ev.Name, Mods: mods, Repeat: ev.Repeat}
}

func mouseEvent(ev *present.InputEvent) control.Mouse {
	kind := "move"
	switch ev.Kind {
	case present.InputDown:
		kind = "down"
	case present.InputUp:
		kind = "up"
	case present.InputWheel:
		kind = "wheel"
	case present.InputLeave:
		kind = "leave"
	}
	return control.Mouse{Ev: "mouse", Kind: kind, X: float64(ev.X), Y: float64(ev.Y), Button: ev.Button, DX: float64(ev.DX), DY: float64(ev.DY), TimestampNS: ev.TimestampNS}
}

// fill reads the renderer's published state for one command or status.
func (l *controlLoop) fill(env *controlEnv) {
	if l.src != nil {
		env.audio, env.duration, env.file = l.src.ControlAudio(), l.src.MediaDuration(), l.src.MediaFile()
	}
	if l.plan != nil {
		env.plan = l.plan()
	}
	if l.timing != nil {
		env.timing = l.timing()
	}
	env.tracks = l.tracks
	if l.debandError != nil {
		env.debandError = l.debandError()
	}
}

func (l *controlLoop) hello(m *Model) control.Hello {
	h := control.Hello{Ev: "hello", Version: ControlProtocolVersion, Position: m.MediaPTS, Presets: []string{}, Chapters: []control.Chapter{}, ControlKeys: true}
	if l.tracks != nil {
		if mt := l.tracks.MediaTracks(); mt != nil {
			for _, c := range mt.Chapters {
				h.Chapters = append(h.Chapters, control.Chapter{Start: c.Start, End: c.End, Title: c.Title})
			}
		}
	}
	if m.MediaPTS == 0 && m.SeekGeneration > 0 { // before the first frame: where it starts
		h.Position = m.SeekSeconds
	}
	if l.src != nil {
		h.File, h.Duration = l.src.MediaFile(), l.src.MediaDuration()
	}
	if m.compare != nil {
		h.Presets = append(h.Presets, m.compare.names...)
		h.Preset = m.compare.current
	}
	return h
}

// publish sends status at controlStatusInterval, on any edge, and when a
// status command asked for one.
func (l *controlLoop) publish(m *Model, s *Snapshot, now time.Time) {
	if l.cur == nil {
		return
	}
	var env controlEnv
	l.fill(&env)
	st := m.controlStatus(s, &env, now)
	edge := st.Edge()
	if l.statusNow || !l.edgeSent || edge != l.lastEdge || now.Sub(l.lastStatus) >= controlStatusInterval {
		l.statusNow, l.edgeSent, l.lastEdge, l.lastStatus = false, true, edge, now
		l.cur.send(control.Line(st))
	}
}

// exit sends the last line; the server's Close flushes it.
func (l *controlLoop) exit(reason string, err error) {
	if l.cur == nil {
		return
	}
	x := control.Exit{Ev: "exit", Reason: reason}
	if err != nil {
		x.Error = err.Error()
	}
	l.cur.send(control.Line(x))
}

// exitReason maps how Run ended to the protocol's exit reasons.
func exitReason(parent context.Context, err error) string {
	switch {
	case err != nil && strings.Contains(err.Error(), "output changed"):
		return "output_changed"
	case err != nil:
		return "error"
	case parent.Err() != nil:
		return "signal"
	}
	return "quit"
}

// controlEnv is what a command may need beyond the model.
type controlEnv struct {
	started  bool
	now      time.Time
	audio    Audio
	duration float64
	plan     *PlanInfo
	timing   TimingFacts
	file     string
	tracks   ControlTracks
	cursor   func(bool)
	// debandError is the renderer's deband failure ("" = none).
	debandError string
	// Outputs.
	beam, status bool
	replyPath    string // the reply's path (tune save to a shader file)
	details      []control.Detail
}

// controlCommand applies one command through the same paths the keys use.
// Preset and tune intents wait until the end of the poll, after immediate
// commands and load/look reports, just as keyboard actions do.
func (m *Model) controlCommand(req *control.Request, env *controlEnv) (actions modelActions, err error) {
	switch req.Cmd {
	case "seek":
		if (req.To == nil) == (req.By == nil) {
			return modelActions{}, errors.New("seek needs to or by")
		}
		if m.ab != nil {
			return modelActions{}, errors.New("the A/B test owns seeking")
		}
		target := m.seekPosition()
		if req.To != nil {
			target = *req.To
		} else {
			target += *req.By
		}
		if math.IsNaN(target) || math.IsInf(target, 0) || target >= maxSeekSeconds {
			return modelActions{}, errors.New("seek time exceeds decoder range")
		}
		m.controlSeek(target, env)
	case "chapter":
		by, ok := wholeNumber(req.By)
		if !ok || (by != 1 && by != -1) {
			return modelActions{}, errors.New("chapter needs by +1 or -1")
		}
		if m.ab != nil {
			return modelActions{}, errors.New("the A/B test owns seeking")
		}
		var chapters []media.Chapter
		if env.tracks != nil {
			if t := env.tracks.MediaTracks(); t != nil {
				chapters = t.Chapters
			}
		}
		if len(chapters) == 0 {
			return modelActions{}, errors.New("no chapters")
		}
		target, ok := chapterTarget(chapters, m.seekPosition(), by)
		if !ok {
			return modelActions{}, errors.New("no next chapter")
		}
		m.controlSeek(target, env)
	case "sub_track":
		if env.tracks == nil {
			return modelActions{}, errors.New("subtitle switching unavailable")
		}
		track, err := subs.ParseTrack(req.Index)
		if err != nil {
			return modelActions{}, err
		}
		if err := env.tracks.SwitchSubtitle(track); err != nil {
			return modelActions{}, err
		}
	case "audio_track":
		i, ok := indexNumber(req.Index)
		if !ok || i < 0 {
			return modelActions{}, errors.New("audio_track needs index")
		}
		sw, ok := env.audio.(trackSwitcher)
		if !ok || env.audio == nil {
			return modelActions{}, errors.New("no audio")
		}
		if env.tracks != nil {
			if t := env.tracks.MediaTracks(); t != nil && i >= len(t.Audio) {
				return modelActions{}, fmt.Errorf("no audio track %d (file has %d)", i, len(t.Audio))
			}
		}
		if err := sw.SwitchTrack(i); err != nil {
			return modelActions{}, err
		}
	case "pause":
		if m.Safety.Quit {
			return modelActions{}, errors.New("quitting")
		}
		if req.Paused != nil {
			m.Safety.Paused = *req.Paused
		} else {
			m.Safety.Paused = !m.Safety.Paused
		}
	case "volume":
		if req.Level == nil {
			return modelActions{}, errors.New("volume needs level")
		}
		m.Volume = config.ClampVolume(*req.Level)
	case "mute":
		if req.Muted != nil {
			m.Muted = *req.Muted
		} else {
			m.Muted = !m.Muted
		}
	case "audio_offset_base":
		if env.audio == nil || req.To == nil || req.By != nil {
			return modelActions{}, errors.New("audio_offset_base needs audio, name and to")
		}
		return modelActions{}, env.audio.RebaseOffset(req.Name, *req.To)
	case "audio_offset":
		if (req.To == nil) == (req.By == nil) {
			return modelActions{}, errors.New("audio_offset needs to or by")
		}
		if env.audio == nil {
			return modelActions{}, errors.New("no audio")
		}
		if req.By != nil {
			env.audio.Nudge(*req.By) // clamped to ±10 s by the audio owner
		} else {
			to := math.Max(-10, math.Min(10, *req.To))
			env.audio.SetOffset(to)
		}
	case "beam":
		if req.Auto && (req.On == nil || !*req.On) {
			return modelActions{}, errors.New("automatic beam requires on=true")
		}
		want := !m.Safety.Beam
		if req.On != nil {
			want = *req.On
		}
		env.beam = true
		if !want {
			m.approvedSlowHz = 0
		}
		if want == m.Safety.Beam {
			return modelActions{}, nil
		}
		m.toggleBeam(req.Auto)
		if want && !m.Safety.Beam {
			if m.slowPlanPending() {
				return modelActions{}, errors.New(m.beamReason())
			}
			if m.Safety.Reason != "" {
				return modelActions{}, errors.New(m.Safety.Reason)
			}
			return modelActions{}, errors.New("beam refused")
		}
	case "preset":
		if m.compare == nil {
			return modelActions{}, errors.New("not comparing presets")
		}
		i, ok := indexNumber(req.Index)
		if !ok || i < 0 || i >= len(m.compare.names) {
			return modelActions{}, errors.New("preset index out of range")
		}
		if !env.started {
			return modelActions{}, errors.New("not started yet")
		}
		return modelActions{presetNumber: i + 1}, nil
	case "tune":
		if m.tune == nil {
			return modelActions{}, errors.New("tuning unavailable")
		}
		code := 0
		switch {
		case req.Action == "save" && req.Code == nil && req.Path != "":
			if !env.started {
				return modelActions{}, errors.New("not started yet")
			}
			path, err := m.tune.saveShader(m.tuneVariant(), req.Path, req.Name, m.lookUserConfig(), env.now)
			if err != nil {
				return modelActions{}, err
			}
			env.replyPath, env.status = path, true
			return modelActions{}, nil
		case req.Action == "save" && req.Code == nil:
			code = tuneSave
		case req.Action == "reset" && req.Code == nil:
			code = tuneReset
		case (req.Action == "" || req.Action == "step") && req.Code != nil:
			c, ok := wholeNumber(req.Code)
			if !ok || c < 1 || c > tuneReset || (req.Action == "step" && c >= tuneSave) {
				return modelActions{}, errors.New("tune code must be 1-20")
			}
			code = c
		default:
			return modelActions{}, errors.New("tune needs code or action save/reset")
		}
		if !env.started {
			return modelActions{}, errors.New("not started yet")
		}
		if req.Action == "step" {
			// Slider steps are ordered operations, independent of key batching.
			m.applyTune(code, env.now)
			return modelActions{}, nil
		}
		return modelActions{tuneCode: code}, nil
	case "cursor":
		if req.Visible == nil {
			return modelActions{}, errors.New("cursor needs visible")
		}
		if env.cursor == nil {
			return modelActions{}, errors.New("no cursor control")
		}
		env.cursor(*req.Visible)
	case "fullscreen":
		if err := m.fullscreenCommand(req.On, env); err != nil {
			return modelActions{}, err
		}
		env.status = true
	case "status":
		env.status = true
	case "details":
		env.details = m.details(env, env.now)
	case "quit":
		m.Safety.Key(27)
	case "load":
		return modelActions{}, errors.New("load unavailable") // controlLoop.loadCommand
	case "look":
		return modelActions{}, errors.New("look unavailable") // controlLoop.lookCommand
	case "source":
		return modelActions{}, errors.New("source unavailable") // controlLoop.sourceCommand
	case "":
		return modelActions{}, errors.New("missing cmd")
	default:
		return modelActions{}, errors.New("unknown cmd " + req.Cmd)
	}
	return modelActions{}, nil
}

// controlSeek starts a seek to target seconds (the seek command's path).
func (m *Model) controlSeek(target float64, env *controlEnv) {
	if env.duration > controlSeekEndMargin {
		// Stay just before the end so a seek lands on a playing picture.
		// A seek at or past the end is safe too (the picture worker shows
		// the last frame); this keeps the socket seek off END OF FILE.
		target = math.Min(target, env.duration-controlSeekEndMargin)
	}
	m.SeekGeneration++
	m.SeekSeconds = math.Max(0, target)
	m.Message = "SEEKING - ESC QUITS"
}

// seekPosition is where playback is, or is about to be: a seek not yet
// landed counts as its target, so chapter steps in quick succession move on.
func (m *Model) seekPosition() float64 {
	if m.SeekGeneration != m.mediaGeneration {
		return m.SeekSeconds
	}
	return m.MediaPTS
}

// chapterSlack: a seek lands on the frame at or just before a chapter start,
// so a position this close below a start counts as in that chapter.
const chapterSlack = .5

// chapterRestart: further than this into a chapter, "previous" restarts it.
const chapterRestart = 3.0

// chapterTarget is the chapter command's seek target from position pos:
// by +1 the next chapter's start; by -1 the current chapter's start when
// more than chapterRestart into it, else the previous chapter's start (the
// file start before the first chapter). ok is false when there is no next
// chapter. chapters are in start order.
func chapterTarget(chapters []media.Chapter, pos float64, by int) (float64, bool) {
	if by > 0 {
		for _, c := range chapters {
			if c.Start > pos+chapterSlack {
				return c.Start, true
			}
		}
		return 0, false
	}
	cur := -1
	for i, c := range chapters {
		if c.Start <= pos+chapterSlack {
			cur = i
		}
	}
	switch {
	case cur < 0:
		return 0, true
	case pos-chapters[cur].Start > chapterRestart || cur == 0:
		return chapters[cur].Start, true
	}
	return chapters[cur-1].Start, true
}

func indexNumber(raw json.RawMessage) (int, bool) {
	var v *float64
	if json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	return wholeNumber(v)
}

func wholeNumber(v *float64) (int, bool) {
	if v == nil || *v != math.Trunc(*v) || math.Abs(*v) > 1<<20 {
		return 0, false
	}
	return int(*v), true
}

// Until the first picture, BeamHz describes the previous film. B must
// never record its slow rate as approval for the new one. Fast beams
// carry no such approval and the renderer checks the new plan itself.
func (m *Model) slowPlanPending() bool {
	return m.mediaGeneration < m.fileGeneration && !m.autoBeamRate()
}

// beamReady is the B key's gate.
func (m *Model) beamReady() bool {
	return m.TimingReady && m.MediaReady && !m.slowPlanPending() &&
		m.BeamAllowed && m.Blocked == "" && m.screen.full()
}

// minAutoBeamHz is the slowest tube rate the beam may start at by itself.
// 50 Hz is the slowest rate broadcast televisions ran at; the half hertz
// below it allows for a display slightly slower than its nominal rate. Slower plans exist (25 fps on a
// 144 Hz panel gets 25 Hz, film on a 120 Hz panel 48 Hz) and stay available
// on B, the viewer's own choice.
const minAutoBeamHz = 49.5

// autoBeamRate says whether the beam may turn itself on at this rate.
func (m *Model) autoBeamRate() bool { return m.BeamHz == 0 || m.BeamHz >= minAutoBeamHz }

// beamRateAllowed says whether a beam switched on at approved Hz may run at
// hz: always from minAutoBeamHz up, below it only at the rate the viewer
// approved. The model and the render thread both use it, so the first
// refresh of a slower file or look is already dark. 0 is an unknown rate.
func beamRateAllowed(approved, hz float64) bool {
	return hz == 0 || hz >= minAutoBeamHz ||
		(approved > 0 && approved < minAutoBeamHz && math.Abs(hz-approved) <= 0.01*approved)
}

func (m *Model) slowBeamReason() string {
	return fmt.Sprintf("%.0f Hz flashes: press B to turn the beam on", m.BeamHz)
}

// setBeamHz records the plan's rate. A beam left on by the previous file or
// look does not carry on into a slower rate that could not start by itself.
func (m *Model) setBeamHz(hz float64) {
	m.BeamHz = hz
	if m.Safety.Beam && !beamRateAllowed(m.approvedSlowHz, hz) {
		m.Safety.Beam = false
		m.Safety.Reason = m.slowBeamReason()
	}
}

// beamReason says why the beam is not on ("" when it is, or when the viewer
// simply turned it off).
func (m *Model) beamReason() string {
	switch {
	case m.Blocked != "":
		return m.Blocked
	case !m.TimingReady:
		if m.TimingReason != "" {
			return m.TimingReason
		}
		return "hardware timing not ready"
	case !m.MediaReady || m.slowPlanPending():
		return "media not ready"
	case !m.BeamAllowed:
		return "cadence does not allow beam"
	case !m.screen.full():
		return windowedReason
	}
	if r := m.Safety.Reason; r != "" && r != "safe mode: beam off" && r != "beam off" {
		return r
	}
	if !m.autoBeamRate() {
		return m.slowBeamReason()
	}
	return ""
}

// osdMessage is the message line the bitmap OSD would show.
func (m *Model) osdMessage(now time.Time) string {
	reason := m.Message
	if m.Safety.Reason != "" && m.Safety.Reason != "safe mode: beam off" {
		reason = m.Safety.Reason
	}
	if t := m.tune.recent(now); t != "" {
		reason = t
	}
	return reason
}

// control.Status builds the status event from state the input thread
// already has (the snapshot it is about to publish, the plan pointer the
// renderer publishes on a variant change, the audio owner's atomics).
func (m *Model) controlStatus(s *Snapshot, env *controlEnv, now time.Time) control.Status {
	st := control.Status{Ev: "status", Position: m.MediaPTS, Duration: env.duration, Paused: m.Safety.Paused, EOF: strings.HasPrefix(m.Message, "END OF FILE"), Beam: s.Beam, BeamReady: m.beamReady(), BeamAuto: m.autoBeamRate(), Misses: m.missed, Volume: m.Volume, Muted: m.Muted, AudioOffset: m.Config.AudioOffsetSeconds, AudioOffsetBase: m.Config.AudioOffsetSeconds, Preset: s.Variant, WhiteNits: s.WhiteNits, Message: m.osdMessage(now), SubTrack: -1, AudioTrack: -1, Fullscreen: m.screen.fullscreen(), Look: m.lookPath, Source: m.sourceStatus(env.debandError)}
	st.Tune, st.Tuned = m.tuneStatus()
	if env.tracks != nil {
		st.SubTrack = control.SubtitleIndex(env.tracks.SubtitleTrack())
		if tracks := env.tracks.MediaTracks(); tracks != nil {
			st.SidecarSubtitle = tracks.SidecarSubtitle
		}
	}
	if !s.Beam {
		st.BeamReason = m.beamReason()
	}
	st.PanelHz = m.MeasuredHz
	if st.PanelHz <= 0 {
		st.PanelHz = m.Config.NominalHz
	}
	if p := env.plan; p != nil {
		st.FPH, st.CRTHz = p.FPH, p.CRTHz
		st.Decode, st.SourceRate = p.Decode, p.Source
	}
	if env.audio != nil {
		as := env.audio.Status()
		st.AudioOffset, st.AudioTrack = as.DeviceOffset, control.TrackIndex(as.Track)
		st.AudioOffsetBase, st.AudioDevice = as.BaseOffset, as.DeviceName
	}
	return st
}

// applyGain sends the wanted gain to the audio owner when it or the owner
// changed (the owner opens asynchronously). An atomic store; no SDL call.
func (m *Model) applyGain(a Audio) {
	if a == nil {
		return
	}
	want := m.Volume
	if m.Muted {
		want = 0
	}
	if a == m.gainAudio && want == m.gainApplied {
		return
	}
	if g, ok := a.(gainSetter); ok {
		g.SetGain(want)
	}
	m.gainAudio, m.gainApplied = a, want
}

var _ gainSetter = (*audio.Playback)(nil)

// maxSeekSeconds is an exclusive bound: float64(MaxInt64) rounds up to 2^63.
const maxSeekSeconds = float64(1<<63) / float64(time.Second)

// parseLoad validates a load command's fields.
func parseLoad(req *control.Request) (LoadRequest, error) {
	lr := LoadRequest{AudioTrack: -1}
	if req.Path == "" {
		return lr, errors.New("load needs path")
	}
	if !filepath.IsAbs(req.Path) {
		return lr, errors.New("load: path must be absolute")
	}
	lr.Path = filepath.Clean(req.Path)
	if req.Start != nil {
		if !(*req.Start >= 0) || *req.Start >= maxSeekSeconds {
			return lr, errors.New("load: start must be >= 0 and fit decoder range")
		}
		lr.Start = *req.Start
	}
	if req.AudioTrack != nil {
		i, ok := wholeNumber(req.AudioTrack)
		if !ok || i < 0 {
			return lr, errors.New("load: audio_track must be a track index")
		}
		lr.AudioTrack = i
	}
	var selection string
	if json.Unmarshal(req.SubTrack, &selection) == nil && selection == "auto" {
		lr.SubAuto = true
	} else if len(req.SubTrack) > 0 {
		track, err := subs.ParseTrack(req.SubTrack)
		if err != nil {
			return lr, fmt.Errorf("load: %w", err)
		}
		lr.SubSet, lr.SubTrack = true, track
	}
	if req.AudioOffset != nil && math.IsInf(*req.AudioOffset, 0) {
		return lr, errors.New("load: bad audio_offset")
	}
	return lr, nil
}

// loadCommand starts a load (input thread). The reply waits for the
// picture owner (loadStep); a newer load answers an older pending one
// ok=false.
func (l *controlLoop) loadCommand(m *Model, req *control.Request, started bool) error {
	switch {
	case l.loader == nil:
		return errors.New("load unavailable")
	case m.ab != nil:
		return errors.New("the A/B test owns the file")
	case l.look != nil:
		return errors.New("load: a look is being prepared")
	case !started:
		return errors.New("not started yet")
	case m.Safety.Quit:
		return errors.New("quitting")
	}
	lr, err := parseLoad(req)
	if err != nil {
		return err
	}
	seq, err := l.loader.Load(lr)
	if err != nil {
		return err
	}
	if p := l.pending; p != nil {
		l.answer(p, errors.New("load: cancelled by a newer load"))
	}
	l.pending = &pendingLoad{seq: seq, id: req.ID, conn: l.cur, start: lr.Start, audioOffset: req.AudioOffset}
	return nil
}

// answer replies to a load command if its client is still connected.
func (l *controlLoop) answer(p *pendingLoad, err error) {
	if p.conn == nil || p.conn != l.cur {
		return
	}
	reply := control.Reply{Ev: "reply", ID: p.id, OK: err == nil}
	if err != nil {
		reply.Error = err.Error()
	}
	p.conn.send(control.Line(reply))
}

// loadStep applies the picture owner's load reports (every tick, client or
// not, so a load in flight still lands after a disconnect). Opened: the
// load starts a new seek generation at its start (paused or not, it plays:
// the black picture and the new file need the render thread to take
// pictures), is committed to that generation and answered. Swapped: the
// loaded event, the audio_offset, a status edge.
func (l *controlLoop) loadStep(m *Model) {
	if l.loader == nil {
		return
	}
	events := l.loader.LoadEvents()
	for range controlMaxPerTick {
		var ev LoadEvent
		select {
		case ev = <-events:
		default:
			return
		}
		switch ev.Phase {
		case LoadFailed:
			if p := l.pending; p != nil && p.seq == ev.Seq {
				if p.onResult != nil {
					p.onResult(ev.Err)
				}
				l.answer(p, ev.Err)
				l.pending = nil
			}
		case LoadOpened:
			p := l.pending
			if p == nil || p.seq != ev.Seq {
				continue // superseded: the picture owner drops it at the newer request
			}
			m.SeekGeneration++
			// Revoke before publishing the generation that can draw the
			// new film. Seeks, look changes and failed opens skip this.
			m.fileGeneration = m.SeekGeneration
			m.approvedSlowHz = 0
			if !m.autoBeamRate() {
				m.Safety.Beam = false
			}
			m.SeekSeconds, m.MediaPTS = p.start, p.start
			m.Safety.Paused = false
			m.Message = "LOADING - ESC QUITS"
			l.loader.CommitLoad(p.seq, m.SeekGeneration)
			l.answer(p, nil)
			l.pending = nil
			l.committed = append(l.committed, p)
			l.statusNow = true
		case LoadSwapped:
			for i, p := range l.committed {
				if p.seq != ev.Seq {
					continue
				}
				l.committed = append(l.committed[:i], l.committed[i+1:]...)
				if p.onResult != nil {
					p.onResult(nil)
				}
				if p.audioOffset != nil && l.src != nil {
					if a := l.src.ControlAudio(); a != nil {
						to := math.Max(-10, math.Min(10, *p.audioOffset))
						a.SetOffset(to)
					}
				}
				if l.cur != nil {
					l.cur.send(control.Line(loadedEvent(ev, p.start)))
				}
				l.statusNow = true
				break
			}
		}
	}
}

func loadedEvent(ev LoadEvent, position float64) control.Loaded {
	e := control.Loaded{Ev: "loaded", File: ev.File, Duration: ev.Duration, Position: position, Chapters: []control.Chapter{}}
	for _, c := range ev.Chapters {
		e.Chapters = append(e.Chapters, control.Chapter{Start: c.Start, End: c.End, Title: c.Title})
	}
	return e
}
