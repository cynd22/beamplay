package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Fixed-seed CPU-only model probe. Channel endpoints and service fakes
// come from actions_test.go/load_test.go/look_switch_test.go.

type controlSequenceProbe struct {
	m      Model
	l      *controlLoop
	cc     *controlConn
	loader *fakeLoader
	looker *fakeLooker
	tracks *fakeTracks
	audio  *switchAudio
	screen *fakeScreen
	now    time.Time
}

func newControlSequenceProbe() *controlSequenceProbe {
	p := &controlSequenceProbe{m: NewModel(lookLaunch()), now: time.Unix(1000, 0)}
	p.m.tune = newTuneState([]config.Config{p.m.Config})
	p.m.MediaPTS, p.m.SeekSeconds = 30, 30
	p.m.MediaReady, p.m.TimingReady, p.m.BeamAllowed = true, true, true
	p.loader = &fakeLoader{events: make(chan LoadEvent, 64)}
	p.looker = &fakeLooker{events: make(chan LookEvent, 64)}
	p.audio = &switchAudio{}
	p.tracks = &fakeTracks{shown: -1, tracks: &MediaTracks{Audio: make([]media.AudioStream, 2), Subtitles: make([]media.SubtitleStream, 2), Chapters: testChapters}}
	p.screen = &fakeScreen{started: true}
	p.m.attachScreen(p.screen)
	p.cc = &controlConn{out: make(chan []byte, 256)}
	src := fakeControlSource{audio: p.audio}
	p.l = newControlLoop(&ControlServer{in: make(chan controlMsg, 64)}, Capabilities{Control: src, Plan: src.Plan, Loader: p.loader, Look: p.looker, Tracks: p.tracks})
	p.l.cur = p.cc
	return p
}
func (p *controlSequenceProbe) tick(reqs ...control.Request) []control.Reply {
	for _, req := range reqs {
		p.l.srv.in <- controlMsg{kind: controlCommand, conn: p.cc, req: req}
	}
	e := present.Events{}
	tick := p.l.step(&p.m, &e, true, p.now)
	p.m.screenStep(p.now, true, tick.beam)
	p.m.applyActions(tick.actions, p.now)
	p.now = p.now.Add(time.Millisecond)
	var out []control.Reply
	for len(p.cc.out) > 0 {
		line := <-p.cc.out
		var ev struct {
			Ev string `json:"ev"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			panic(err)
		}
		if ev.Ev == "reply" {
			var r control.Reply
			if err := json.Unmarshal(line, &r); err != nil {
				panic(err)
			}
			out = append(out, r)
		}
	}
	return out
}

// Settle services within eight ticks. Synthetic seeks land exactly on the
// target, track requests select the track and fullscreen settles after the
// documented beam-off wait. No wall-clock sleeps or graphics calls.
func (p *controlSequenceProbe) settle() []control.Reply {
	var out []control.Reply
	for n := 0; n < 8; n++ {
		if q := p.l.pending; q != nil {
			p.loader.events <- LoadEvent{Seq: q.seq, Phase: LoadOpened}
		}
		for _, c := range p.l.committed {
			p.loader.events <- LoadEvent{Seq: c.seq, Phase: LoadSwapped, File: "/fake/film.mkv", Duration: 120}
		}
		if look := p.l.look; look != nil {
			req := p.looker.reqs[len(p.looker.reqs)-1]
			p.looker.events <- LookEvent{Seq: look.seq, Set: &lookSet{path: req.path, cfgs: []config.Config{req.cfg}}}
		}
		p.now = p.now.Add(300 * time.Millisecond)
		if p.m.screen.mode == screenReturning {
			p.screen.settled.Store(true)
		}
		out = append(out, p.tick()...)
		p.m.MediaPTS = p.m.SeekSeconds
		p.m.mediaGeneration = p.m.SeekGeneration
		if len(p.tracks.request) > 0 {
			p.tracks.shown = p.tracks.request[len(p.tracks.request)-1]
		}
		if len(p.audio.switched) > 0 {
			p.audio.track = p.audio.switched[len(p.audio.switched)-1]
		}
		if p.l.pending == nil && len(p.l.committed) == 0 && p.l.look == nil && p.l.queued == nil && p.m.screen.mode != screenLeaving && p.m.screen.mode != screenReturning && !(p.m.screen.mode == screenFull && p.m.screen.restoreBeam) {
			break
		}
	}
	return out
}

// This reference records only public effects. It does not call the
// model's action methods to compute expected values. Settling each action
// isolates its public effect from subsequent service completion events.
func TestControlSequencesRandomSettled(t *testing.T) {
	steps := 2000
	paths := []string{writePreset(t, "a.toml", "white_nits = 140\n"), writePreset(t, "b.toml", "white_nits = 160\n")}
	for _, seed := range []int64{0x5eed, 0x20261114, 73, 1729} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			p := newControlSequenceProbe()
			pos, vol := 30.0, p.m.Volume
			paused, muted, beam, full, restore := false, false, false, true, false
			audioTrack, subTrack := 0, -1
			lookPath := ""
			white := p.m.Config.WhiteNits
			baseWhite := white
			for step := 0; step < steps; step++ {
				req := control.Request{ID: control.Line(step)}
				wantOK := true
				switch rng.Intn(24) {
				case 0:
					req.Cmd = "seek"
					v := float64(rng.Intn(200) - 40)
					req.To = &v
					pos = math.Max(0, math.Min(119.5, v))
				case 1:
					req.Cmd = "seek"
					v := float64(rng.Intn(81) - 40)
					req.By = &v
					pos = math.Max(0, math.Min(119.5, pos+v))
				case 2:
					req.Cmd = "pause"
					paused = !paused
				case 3:
					req.Cmd = "pause"
					v := rng.Intn(2) == 0
					req.Paused = &v
					paused = v
				case 4:
					req.Cmd = "volume"
					v := float64(rng.Intn(151)-25) / 100
					req.Level = &v
					vol = math.Max(0, math.Min(1, v))
				case 5:
					req.Cmd = "mute"
					muted = !muted
				case 6:
					req.Cmd = "audio_track"
					v := rng.Intn(4)
					req.Index = control.Line(v)
					wantOK = v < 2
					if wantOK {
						audioTrack = v
					}
				case 7:
					req.Cmd = "sub_track"
					v := rng.Intn(3) - 1
					if v < 0 {
						req.Index = control.Line(nil)
					} else {
						req.Index = control.Line(v)
					}
					subTrack = v
				case 8:
					req.Cmd = "beam"
					v := rng.Intn(2) == 0
					req.On = &v
					restore = false
					wantOK = !v || full
					if wantOK {
						beam = v
					}
				case 9:
					req.Cmd = "fullscreen"
					v := rng.Intn(2) == 0
					req.On = &v
					if !v {
						paused = true
						if beam {
							restore = true
						}
						beam = false
					} else if !full && restore {
						beam = true
						restore = false
					}
					full = v
				case 10:
					req.Cmd = "load"
					req.Path = "/fake/next.mkv"
					v := float64(rng.Intn(110))
					req.Start = &v
					pos = v
					paused = false
				case 11:
					req.Cmd = "look"
					i := rng.Intn(2)
					req.Path = paths[i]
					lookPath = req.Path
					white = float64(140 + i*20)
					baseWhite = white
				case 12:
					req.Cmd = "tune"
					req.Code = f(15)
					white = math.Min(400, white+10)
				case 13:
					req.Cmd = "tune"
					req.Code = f(16)
					white = math.Max(20, white-10)
				case 14:
					req.Cmd = "tune"
					req.Action = "reset"
					white = baseWhite
				case 15:
					req.Cmd = "seek"
					wantOK = false
				case 16:
					req.Cmd = "seek"
					req.To = f(4)
					req.By = f(1)
					wantOK = false
				case 17:
					req.Cmd = "tune"
					req.Code = f(21)
					wantOK = false
				case 18:
					req.Cmd = "load"
					req.Path = "relative.mkv"
					wantOK = false
				case 19:
					req.Cmd = "look"
					req.Path = "relative.toml"
					wantOK = false
				case 20:
					req.Cmd = "audio_track"
					req.Index = control.Line(.5)
					wantOK = false
				case 21:
					req.Cmd = "stop"
					wantOK = false // Session.stop sends quit; stop is not a wire command
				case 22:
					req.Cmd = "status"
				case 23:
					req.Cmd = "volume"
					wantOK = false
				}
				replies := p.tick(req)
				replies = append(replies, p.settle()...)
				if len(replies) != 1 || string(replies[0].ID) != string(bytes.TrimSpace(req.ID)) || replies[0].OK != wantOK {
					t.Fatalf("seed=%d step=%d request=%s replies=%+v wantOK=%v", seed, step, control.Line(req), replies, wantOK)
				}
				s := p.m.state()
				env := controlEnv{}
				p.l.fill(&env)
				st := p.m.controlStatus(&s, &env, p.now)
				if st.Position != pos || st.Paused != paused || st.Volume != vol || st.Muted != muted || st.Beam != beam || st.Fullscreen != full || int(st.AudioTrack) != audioTrack || int(st.SubTrack) != subTrack || st.Look != lookPath || st.WhiteNits != white {
					t.Fatalf("seed=%d step=%d request=%s\ngot pos=%g paused=%v volume=%g muted=%v beam=%v full=%v tracks=%d/%d look=%q white=%g\nwant pos=%g paused=%v volume=%g muted=%v beam=%v full=%v tracks=%d/%d look=%q white=%g", seed, step, control.Line(req), st.Position, st.Paused, st.Volume, st.Muted, st.Beam, st.Fullscreen, st.AudioTrack, st.SubTrack, st.Look, st.WhiteNits, pos, paused, vol, muted, beam, full, audioTrack, subTrack, lookPath, white)
				}
			}
			replies := p.tick(control.Request{Cmd: "quit", ID: control.Line("quit")})
			if len(replies) != 1 || !replies[0].OK || !p.m.Safety.Quit {
				t.Fatal("quit failed")
			}
		})
	}
}

type controlSequenceOp struct {
	kind  int
	value int
}

func (o controlSequenceOp) String() string { return fmt.Sprintf("%d:%d", o.kind, o.value) }

type controlSequenceLoad struct {
	seq   uint64
	id    int
	start float64
}
type controlSequenceLook struct {
	seq   uint64
	id    int
	path  string
	white float64
}

// Async reference: requests are ordered; load open selects its start and
// resumes, load swap only announces completion, look preparation preserves
// the pending seek target. Last decoded position stays unchanged until a
// landing event. No reference transition calls player model methods.
func controlSequenceReplay(ops []controlSequenceOp, paths []string) (failure string) {
	defer func() {
		if e := recover(); e != nil {
			failure = fmt.Sprintf("panic: %v", e)
		}
	}()
	p := newControlSequenceProbe()
	pos, target, white, baseWhite := 30.0, 30.0, 120.0, 120.0
	paused, muted, beam, full, restore := false, false, false, true, false
	vol := p.m.Volume
	audioTrack, subTrack := 0, -1
	lookPath := ""
	loadSeq, lookSeq := uint64(0), uint64(0)
	var load *controlSequenceLoad
	var look *controlSequenceLook
	commits := map[uint64]controlSequenceLoad{}
	check := func(step int, op controlSequenceOp) string {
		s := p.m.state()
		env := controlEnv{}
		p.l.fill(&env)
		st := p.m.controlStatus(&s, &env, p.now)
		if st.Position != pos || p.m.SeekSeconds != target || st.Paused != paused || st.Muted != muted || st.Volume != vol || st.Beam != beam || st.Fullscreen != full || st.WhiteNits != white || st.Look != lookPath || int(st.AudioTrack) != audioTrack || int(st.SubTrack) != subTrack {
			return fmt.Sprintf("step=%d op=%s got pos=%g seek=%g paused=%v muted=%v volume=%g beam=%v full=%v white=%g look=%q tracks=%d/%d; want pos=%g seek=%g paused=%v muted=%v volume=%g beam=%v full=%v white=%g look=%q tracks=%d/%d", step, op, st.Position, p.m.SeekSeconds, st.Paused, st.Muted, st.Volume, st.Beam, st.Fullscreen, st.WhiteNits, st.Look, st.AudioTrack, st.SubTrack, pos, target, paused, muted, vol, beam, full, white, lookPath, audioTrack, subTrack)
		}
		return ""
	}
	for step, op := range ops {
		expected := map[int]bool{}
		req := control.Request{ID: control.Line(step)}
		hasReq := true
		switch op.kind {
		case 0: // absolute seek
			req.Cmd = "seek"
			v := float64(op.value)
			req.To = &v
			target = math.Max(0, math.Min(119.5, v))
		case 1: // relative seek only after a landing; pending targets are checked separately
			req.Cmd = "seek"
			v := float64(op.value%41 - 20)
			if pos != target {
				req.To = &v
				target = math.Max(0, math.Min(119.5, v))
			} else {
				req.By = &v
				target = math.Max(0, math.Min(119.5, pos+v))
			}
		case 2:
			req.Cmd = "pause"
			paused = !paused
		case 3:
			req.Cmd = "pause"
			v := op.value%2 == 0
			req.Paused = &v
			paused = v
		case 4:
			req.Cmd = "load"
			req.Path = "/fake/next.mkv"
			v := float64(op.value % 110)
			req.Start = &v
			if look != nil {
				expected[step] = false
			} else {
				if load != nil {
					expected[load.id] = false
				}
				loadSeq++
				load = &controlSequenceLoad{loadSeq, step, v}
			}
		case 5, 6, 7: // current or intentionally stale load completion
			hasReq = false
			seq := loadSeq
			if op.value%4 == 0 && seq > 0 {
				seq--
			}
			ev := LoadEvent{Seq: seq}
			switch op.kind {
			case 5:
				if len(commits) > 0 {
					break
				} // picture owner swaps its committed staged file before opening the next
				ev.Phase = LoadOpened
				if load != nil && load.seq == seq {
					expected[load.id] = true
					pos, target, paused = load.start, load.start, false
					commits[seq] = *load
					load = nil
				}
			case 6:
				ev.Phase = LoadFailed
				ev.Err = errors.New("fake load failed")
				if load != nil && load.seq == seq {
					expected[load.id] = false
					load = nil
				}
			case 7:
				ev.Phase = LoadSwapped
				ev.File = "/fake/next.mkv"
				ev.Duration = 120
				delete(commits, seq)
			}
			p.loader.events <- ev
		case 8:
			req.Cmd = "look"
			i := op.value % len(paths)
			req.Path = paths[i]
			v := float64(120 + i*20)
			if load != nil || len(commits) > 0 || look != nil {
				expected[step] = false
			} else if v == baseWhite {
				white = v
				lookPath = req.Path
				expected[step] = true
			} else {
				lookSeq++
				look = &controlSequenceLook{lookSeq, step, req.Path, v}
			}
		case 9, 10: // look success or failure
			hasReq = false
			seq := lookSeq
			if op.value%4 == 0 && seq > 0 {
				seq--
			}
			ev := LookEvent{Seq: seq}
			if op.kind == 10 {
				ev.Err = errors.New("fake look failed")
			} else if len(p.looker.reqs) > 0 {
				rq := p.looker.reqs[len(p.looker.reqs)-1]
				ev.Set = &lookSet{path: rq.path, cfgs: []config.Config{rq.cfg}}
			}
			p.looker.events <- ev
			if look != nil && look.seq == seq {
				expected[look.id] = op.kind == 9
				if op.kind == 9 {
					white, baseWhite, lookPath = look.white, look.white, look.path
				}
				look = nil
			}
		case 11:
			hasReq = false
			p.m.MediaPTS = p.m.SeekSeconds
			p.m.mediaGeneration = p.m.SeekGeneration
			pos = target
		case 12:
			req.Cmd = "beam"
			v := op.value%2 == 0
			req.On = &v
			restore = false
			expected[step] = !v || full
			if !v || full {
				beam = v
			}
		case 13:
			req.Cmd = "fullscreen"
			v := op.value%2 == 0
			req.On = &v
			if !v {
				paused = true
				if beam {
					restore = true
				}
				beam = false
			} else if !full && restore {
				beam = true
				restore = false
			}
			full = v
		case 14:
			req.Cmd = "tune"
			req.Code = f(15)
			white = math.Min(400, white+10)
		case 15:
			req.Cmd = "tune"
			req.Code = f(16)
			white = math.Max(20, white-10)
		case 16:
			req.Cmd = "tune"
			req.Action = "reset"
			white = baseWhite
		case 17:
			req.Cmd = "volume"
			v := float64(op.value%151-25) / 100
			req.Level = &v
			vol = math.Max(0, math.Min(1, v))
		case 18:
			req.Cmd = "mute"
			muted = !muted
		case 19:
			req.Cmd = "audio_track"
			i := op.value % 4
			req.Index = control.Line(i)
			expected[step] = i < 2
			if i < 2 {
				audioTrack = i
			}
		case 20:
			req.Cmd = "sub_track"
			i := op.value%3 - 1
			if i < 0 {
				req.Index = control.Line(nil)
			} else {
				req.Index = control.Line(i)
			}
			subTrack = i
		case 21:
			req.Cmd = "seek"
			req.To = f(1)
			req.By = f(1)
			expected[step] = false
		case 22:
			req.Cmd = "load"
			req.Path = "relative.mkv"
			expected[step] = false
		case 23:
			req.Cmd = "look"
			req.Path = "relative.toml"
			expected[step] = false
		case 24:
			req.Cmd = "tune"
			req.Code = f(.5)
			expected[step] = false
		case 25:
			req.Cmd = "status"
		case 26:
			req.Cmd = "stop"
			expected[step] = false
		}
		if hasReq {
			if _, ok := expected[step]; !ok && req.Cmd != "load" && req.Cmd != "look" {
				expected[step] = true
			}
		}
		var replies []control.Reply
		if hasReq {
			replies = p.tick(req)
		} else {
			replies = p.tick()
		}
		// Fullscreen's fake completes independently of load/look/seek. Do not
		// call settle(), which would complete those unrelated requests too.
		for n := 0; n < 3 && (p.m.screen.mode != screenFull && p.m.screen.mode != screenWindowed || p.m.screen.restoreBeam && p.m.screen.mode == screenFull); n++ {
			p.now = p.now.Add(300 * time.Millisecond)
			if p.m.screen.mode == screenReturning {
				p.screen.settled.Store(true)
			}
			replies = append(replies, p.tick()...)
		}
		if len(p.tracks.request) > 0 {
			p.tracks.shown = p.tracks.request[len(p.tracks.request)-1]
		}
		if len(p.audio.switched) > 0 {
			p.audio.track = p.audio.switched[len(p.audio.switched)-1]
		}
		for _, r := range replies {
			var id int
			if _, err := fmt.Sscanf(string(bytes.TrimSpace(r.ID)), "%d", &id); err != nil {
				return fmt.Sprintf("step %d invalid reply ID %q", step, r.ID)
			}
			want, ok := expected[id]
			if !ok || r.OK != want {
				return fmt.Sprintf("step=%d op=%s unexpected reply id=%d ok=%v error=%q expected=%v", step, op, id, r.OK, r.Error, expected)
			}
			delete(expected, id)
		}
		if len(expected) > 0 {
			return fmt.Sprintf("step=%d op=%s missing replies %v", step, op, expected)
		}
		if failure := check(step, op); failure != "" {
			return failure
		}
	}
	// Finish pending actions and insist on one reply per pending request.
	expected := map[string]bool{}
	if load != nil {
		expected[fmt.Sprint(load.id)] = true
	}
	if look != nil {
		expected[fmt.Sprint(look.id)] = true
	}
	for _, r := range p.settle() {
		id := string(bytes.TrimSpace(r.ID))
		if !expected[id] || !r.OK {
			return fmt.Sprintf("final unexpected reply %+v", r)
		}
		delete(expected, id)
	}
	if len(expected) > 0 {
		return fmt.Sprintf("final requests unanswered %v", expected)
	}
	replies := p.tick(control.Request{Cmd: "quit", ID: control.Line("quit")})
	if len(replies) != 1 || !replies[0].OK || !p.m.Safety.Quit {
		return "quit not acknowledged"
	}
	return ""
}

// Remove contiguous chunks, then individual steps; replay retains the
// same deterministic event choices. Preserve the kind of failure while
// shrinking so a different discrepancy cannot replace the original one.
func controlSequenceShrink(ops []controlSequenceOp, paths []string, signature string) []controlSequenceOp {
	for size := len(ops) / 2; size >= 1; size /= 2 {
		for i := 0; i+size <= len(ops); {
			candidate := append(append([]controlSequenceOp{}, ops[:i]...), ops[i+size:]...)
			if got := controlSequenceReplay(candidate, paths); got != "" && strings.Contains(got, signature) {
				ops = candidate
			} else {
				i++
			}
		}
	}
	return ops
}

// Interleaved load/look completions must preserve pending seeks and answer every request exactly once.
func TestControlSequencesRandomAsync(t *testing.T) {
	paths := []string{writePreset(t, "base.toml", "white_nits = 120\n"), writePreset(t, "middle.toml", "white_nits = 140\n"), writePreset(t, "bright.toml", "white_nits = 160\n")}
	for _, seed := range []int64{0x5eed, 0x20261114, 73, 1729, 987654321} {
		r := rand.New(rand.NewSource(seed))
		ops := make([]controlSequenceOp, 2000)
		for i := range ops {
			ops[i] = controlSequenceOp{r.Intn(27), r.Intn(200)}
		}
		if failure := controlSequenceReplay(ops, paths); failure != "" {
			// Start with the failing prefix, since the suffix cannot cause it.
			var step int
			if _, err := fmt.Sscanf(failure, "step=%d", &step); err == nil {
				ops = ops[:step+1]
			}
			signature := "got pos="
			switch {
			case strings.HasPrefix(failure, "panic:"):
				signature = "panic:"
			case strings.Contains(failure, "unexpected reply"):
				signature = "unexpected reply"
			case strings.Contains(failure, "missing replies"):
				signature = "missing replies"
			case strings.Contains(failure, "unanswered"):
				signature = "unanswered"
			}
			shrunk := controlSequenceShrink(ops, paths, signature)
			t.Fatalf("seed=%d: %s\nshrunk (%d steps): %v\nreplay: %s", seed, failure, len(shrunk), shrunk, controlSequenceReplay(shrunk, paths))
		}
	}
}

type controlSequenceSourceLayer struct {
	dbSet, db, dfSet bool
	df               float64
}
type controlSequenceSourcePatch struct {
	dbSet, dbDrop, db, dfSet, dfDrop bool
	df                               float64
}

func (l controlSequenceSourceLayer) with(p controlSequenceSourcePatch) controlSequenceSourceLayer {
	if p.dbSet {
		l.dbSet = !p.dbDrop
		l.db = p.db
	}
	if p.dfSet {
		l.dfSet = !p.dfDrop
		l.df = p.df
	}
	return l
}
func (p controlSequenceSourcePatch) merge(n controlSequenceSourcePatch) controlSequenceSourcePatch {
	if n.dbSet {
		p.dbSet, p.dbDrop, p.db = n.dbSet, n.dbDrop, n.db
	}
	if n.dfSet {
		p.dfSet, p.dfDrop, p.df = n.dfSet, n.dfDrop, n.df
	}
	return p
}

type controlSequenceSourceBase struct {
	path  string
	white float64
	db    bool
	df    float64
}

func (b controlSequenceSourceBase) effective(l controlSequenceSourceLayer) (bool, float64) {
	db, df := b.db, b.df
	if l.dbSet {
		db = l.db
	}
	if l.dfSet {
		df = l.df
	}
	return db, df
}

type controlSequenceSourcePending struct {
	seq    uint64
	ids    []int
	source bool
	base   controlSequenceSourceBase
	layer  controlSequenceSourceLayer
}

// Queued source patches must compose in order, adopt only successful work and answer all waiters.
func TestControlSequencesRandomSourceQueue(t *testing.T) {
	steps := 2000
	paths := []string{
		writePreset(t, "plain.toml", "white_nits = 120\ndeband = false\ndeflicker = 0\n"),
		writePreset(t, "fixed.toml", "white_nits = 140\ndeband = true\ndeflicker = 0.2\n"),
		writePreset(t, "other.toml", "white_nits = 120\ndeband = true\ndeflicker = 0.5\n"),
	}
	for _, seed := range []int64{0x5eed, 0x20261114, 73, 1729, 987654321} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed))
			p := newControlSequenceProbe()
			base := controlSequenceSourceBase{white: 120}
			layer := controlSequenceSourceLayer{}
			white := 120.0
			var pending *controlSequenceSourcePending
			var queued *controlSequenceSourcePatch
			var waiters []int
			seq := uint64(0)
			for step := 0; step < steps; step++ {
				req := control.Request{ID: control.Line(step)}
				send := true
				expected := map[string]bool{}
				answer := func(ids []int, ok bool) {
					for _, id := range ids {
						expected[fmt.Sprint(id)] = ok
					}
				}
				startSource := func(patch controlSequenceSourcePatch, ids []int) {
					next := layer.with(patch)
					db, df := base.effective(next)
					oldDB, oldDF := base.effective(layer)
					if db == oldDB && df == oldDF {
						layer = next
						answer(ids, true)
						return
					}
					seq++
					pending = &controlSequenceSourcePending{seq: seq, ids: ids, source: true, base: base, layer: next}
				}
				kind := r.Intn(10)
				switch kind {
				case 0, 1, 2, 3:
					req.Cmd = "source"
					patch := controlSequenceSourcePatch{}
					if r.Intn(2) == 0 || kind == 0 {
						patch.dbSet = true
						v := r.Intn(3)
						patch.dbDrop = v == 0
						patch.db = v == 2
						if patch.dbDrop {
							req.Deband = control.Line(nil)
						} else {
							req.Deband = control.Line(patch.db)
						}
					}
					if !patch.dbSet || r.Intn(2) == 0 {
						patch.dfSet = true
						v := r.Intn(5)
						patch.dfDrop = v == 0
						patch.df = []float64{0, 0, .2, .5, 1}[v]
						if patch.dfDrop {
							req.Deflicker = control.Line(nil)
						} else {
							req.Deflicker = control.Line(patch.df)
						}
					}
					if pending != nil || queued != nil {
						if queued == nil {
							queued = &controlSequenceSourcePatch{}
						}
						*queued = queued.merge(patch)
						waiters = append(waiters, step)
					} else {
						startSource(patch, []int{step})
					}
				case 4:
					req.Cmd = "look"
					i := r.Intn(3)
					req.Path = paths[i]
					next := controlSequenceSourceBase{path: req.Path, white: []float64{120, 140, 120}[i], db: i != 0, df: []float64{0, .2, .5}[i]}
					if pending != nil {
						expected[fmt.Sprint(step)] = false
					} else {
						db, df := next.effective(layer)
						oldDB, oldDF := base.effective(layer)
						if next.white == base.white && db == oldDB && df == oldDF {
							base = next
							white = next.white
							expected[fmt.Sprint(step)] = true
						} else {
							seq++
							pending = &controlSequenceSourcePending{seq: seq, ids: []int{step}, base: next, layer: layer}
						}
					}
				case 5, 6:
					send = false
					if pending != nil {
						ok := kind == 5
						ev := LookEvent{Seq: pending.seq}
						if ok {
							rq := p.looker.reqs[len(p.looker.reqs)-1]
							ev.Set = &lookSet{path: rq.path, cfgs: []config.Config{rq.cfg}}
						} else {
							ev.Err = errString("fake preparation failed")
						}
						p.looker.events <- ev
						answer(pending.ids, ok)
						if ok {
							if pending.source {
								layer = pending.layer
							} else {
								base = pending.base
								white = base.white
							}
						}
						pending = nil
						if queued != nil {
							patch, ids := *queued, waiters
							queued = nil
							waiters = nil
							startSource(patch, ids)
						}
					}
				case 7:
					req.Cmd = "tune"
					req.Code = f(15)
					white = math.Min(400, white+10)
					expected[fmt.Sprint(step)] = true
				case 8:
					req.Cmd = "source"
					req.Deflicker = control.Line(2)
					expected[fmt.Sprint(step)] = false
				case 9:
					req.Cmd = "tune"
					req.Action = "reset"
					white = base.white
					expected[fmt.Sprint(step)] = true
				}
				var replies []control.Reply
				if send {
					replies = p.tick(req)
				} else {
					replies = p.tick()
				}
				for _, reply := range replies {
					id := string(bytes.TrimSpace(reply.ID))
					want, ok := expected[id]
					if !ok || want != reply.OK {
						t.Fatalf("seed=%d step=%d kind=%d unexpected reply %+v; want %v", seed, step, kind, reply, expected)
					}
					delete(expected, id)
				}
				if len(expected) > 0 {
					t.Fatalf("seed=%d step=%d kind=%d missing replies %v", seed, step, kind, expected)
				}
				s := p.m.state()
				st := p.m.controlStatus(&s, &controlEnv{}, p.now)
				db, df := base.effective(layer)
				if st.Source.Deband != db || st.Source.Deflicker != df || st.WhiteNits != white || st.Look != base.path || ((st.Source.Set&1) != 0) != layer.dbSet || ((st.Source.Set&(1<<5)) != 0) != layer.dfSet {
					t.Fatalf("seed=%d step=%d kind=%d got source=%+v white=%g look=%q; want deband=%v deflicker=%g dbSet=%v dfSet=%v white=%g look=%q", seed, step, kind, st.Source, st.WhiteNits, st.Look, db, df, layer.dbSet, layer.dfSet, white, base.path)
				}
				if uint64(len(p.looker.reqs)) != seq {
					t.Fatalf("seed=%d step=%d prepared count %d want %d", seed, step, len(p.looker.reqs), seq)
				}
				if pending != nil {
					rq := p.looker.reqs[len(p.looker.reqs)-1]
					db, df := pending.base.effective(pending.layer)
					if rq.cfg.WhiteNits != pending.base.white || rq.cfg.Deband != db || rq.cfg.Deflicker != df {
						t.Fatalf("seed=%d step=%d preparation disagrees with reference: %+v", seed, step, rq.cfg)
					}
				}
			}
			// Each queued request gets an answer when its preparation finishes.
			expectedCount := 0
			if pending != nil {
				expectedCount += len(pending.ids)
			}
			expectedCount += len(waiters)
			if got := p.settle(); len(got) != expectedCount {
				t.Fatalf("final completion replies=%d want %d", len(got), expectedCount)
			}
		})
	}
}

// A numerical reference for all nine knobs. The public ranges/steps are
// written here rather than obtained from tuneKnobs, so an incorrect knob
// mapping or clamp in production does not become its own oracle.
func TestTuneKnobSequences(t *testing.T) {
	steps := 2000
	bounds := [][3]float64{{.02, .1, .5}, {.02, 0, .45}, {.05, 0, 2}, {1, 1, 8}, {.05, 0, 1}, {.05, 0, .5}, {.1, 0, 5}, {10, 20, 400}, {.5, 0, 1}}
	original := [9]float64{.32, 0, -1, 2, .7, 0, 0, 120, 0}
	for _, seed := range []int64{0x5eed, 0x20261114, 73, 1729} {
		r := rand.New(rand.NewSource(seed))
		p := newControlSequenceProbe()
		want := original
		for step := 0; step < steps; step++ {
			code := r.Intn(19) + 1
			if code == 19 {
				code = 20
			} // no writes to the working directory
			if code == 20 {
				want = original
			} else {
				k := (code - 1) / 2
				dir := 1.0
				if code%2 == 0 {
					dir = -1
				}
				if k == 2 && want[k] < 0 {
					if dir > 0 {
						want[k] = 0
					}
				} else if k == 2 && want[k] == 0 && dir < 0 {
					want[k] = -1
				} else {
					unit, lo, hi := bounds[k][0], bounds[k][1], bounds[k][2]
					n := math.Round(want[k]/unit + dir)
					want[k] = math.Max(lo, math.Min(hi, n*unit))
				}
				// Bloom stays on its 0.02 grid strictly below width - 0.05.
				maxBloom := 0.0
				for n := 1; float64(n)*.02 < want[0]-.05-1e-12; n++ {
					maxBloom = float64(n) * .02
				}
				want[1] = math.Min(want[1], maxBloom)
			}
			reply := p.tick(control.Request{Cmd: "tune", Code: f(float64(code)), ID: control.Line(step)})
			if len(reply) != 1 || !reply[0].OK {
				t.Fatalf("seed=%d step=%d code=%d replies=%+v", seed, step, code, reply)
			}
			st, _ := p.m.tuneStatus()
			got := [9]float64{st.BeamSigma, st.BeamBloom, st.BeamHSigma, st.MaskSize, st.MaskStrength, st.PhosphorDecay, st.BlackLift, st.WhiteNits, st.FlashBalance}
			for i, v := range got {
				if math.Abs(v-want[i]) > 1e-12 {
					t.Fatalf("seed=%d step=%d code=%d knob=%d value=%g want=%g", seed, step, code, i, v, want[i])
				}
			}
			c := p.m.Config
			p.m.tune.vals[0].Apply(&c)
			if err := c.Validate(); err != nil {
				t.Fatalf("seed=%d step=%d code=%d invalid tuning: %v", seed, step, code, err)
			}
		}
	}
}

// Exercise arbitrary JSON request IDs and the 32-message input-poll
// boundary. Immediate commands must preserve every reply ID and apply their
// pause, mute, volume and absolute-seek effects in order.
func TestRequestIDBurstSequences(t *testing.T) {
	decodeID := func(raw []byte) any {
		t.Helper()
		if len(raw) == 0 {
			return "absent ID"
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, seed := range []int64{0x5eed, 0x20261114, 73} {
		r := rand.New(rand.NewSource(seed))
		p := newControlSequenceProbe()
		paused, muted := false, false
		volume, target := p.m.Volume, p.m.SeekSeconds
		for batch := 0; batch < 128; batch++ {
			n := r.Intn(64) + 1
			reqs := make([]control.Request, n)
			oks := make([]bool, n)
			for i := range reqs {
				req := control.Request{}
				switch r.Intn(7) {
				case 0:
					req.Cmd = "pause"
					oks[i] = true
				case 1:
					req.Cmd = "mute"
					oks[i] = true
				case 2:
					req.Cmd = "volume"
					req.Level = f(float64(r.Intn(151)-25) / 100)
					oks[i] = true
				case 3:
					req.Cmd = "seek"
					req.To = f(float64(r.Intn(200) - 40))
					oks[i] = true
				case 4:
					req.Cmd = "status"
					oks[i] = true
				case 5:
					req.Cmd = "seek"
					req.To = f(3)
					req.By = f(1)
				case 6:
					req.Cmd = "tune"
					req.Code = f(21)
				}
				switch r.Intn(8) {
				case 0:
					req.ID = control.Line(nil)
				case 1:
					req.ID = control.Line(r.Intn(2) == 0)
				case 2:
					req.ID = control.Line(r.Int63())
				case 3:
					req.ID = control.Line("quotes: \" \\ \n <>& é 🐈")
				case 4:
					req.ID = control.Line([]any{batch, i, nil, []any{true, "x"}})
				case 5:
					req.ID = control.Line(map[string]any{"request": i, "batch": batch, "nested": map[string]any{"bool": false}})
				case 6:
					req.ID = json.RawMessage(` { "n": 1.2300e+12, "array": [ null, 0 ] } `)
				case 7: // omitted
				}
				// Also round-trip the complete request through the real decoder.
				wire := control.Line(req)
				decoded, err := control.DecodeRequest(wire)
				if err != nil {
					t.Fatal(err)
				}
				reqs[i] = decoded
			}
			consumed := 0
			replies := p.tick(reqs...)
			for consumed < n {
				wantCount := min(controlMaxPerTick, n-consumed)
				if len(replies) != wantCount {
					t.Fatalf("seed=%d batch=%d replies=%d want %d", seed, batch, len(replies), wantCount)
				}
				for i, reply := range replies {
					req := reqs[consumed+i]
					if reply.OK != oks[consumed+i] || !reflect.DeepEqual(decodeID(reply.ID), decodeID(req.ID)) {
						t.Fatalf("seed=%d batch=%d request=%d reply did not match: %+v", seed, batch, consumed+i, reply)
					}
					if !reply.OK {
						continue
					}
					switch req.Cmd {
					case "pause":
						paused = !paused
					case "mute":
						muted = !muted
					case "volume":
						volume = math.Max(0, math.Min(1, *req.Level))
					case "seek":
						target = math.Max(0, math.Min(119.5, *req.To))
					}
				}
				consumed += wantCount
				if p.m.Safety.Paused != paused || p.m.Muted != muted || p.m.Volume != volume || p.m.SeekSeconds != target {
					t.Fatalf("seed=%d batch=%d state disagrees after message %d", seed, batch, consumed)
				}
				if consumed < n {
					replies = p.tick()
				}
			}
		}
	}
}
