package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/player/control"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"beamplay/internal/testenv"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLoader is a ControlLoader the test drives; called on the input
// thread (the test goroutine) only.
type fakeLoader struct {
	reqs    []LoadRequest
	events  chan LoadEvent
	commits []loadCommit
	seq     uint64
}

func (f *fakeLoader) Load(r LoadRequest) (uint64, error) {
	f.seq++
	f.reqs = append(f.reqs, r)
	return f.seq, nil
}
func (f *fakeLoader) LoadEvents() <-chan LoadEvent { return f.events }
func (f *fakeLoader) CommitLoad(seq, generation uint64) {
	f.commits = append(f.commits, loadCommit{seq, generation})
}

func TestParseLoad(t *testing.T) {
	parse := func(line string) (LoadRequest, error) {
		var req control.Request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		return parseLoad(&req)
	}
	lr, err := parse(`{"cmd":"load","path":"/m/a/../b.mkv"}`)
	if err != nil || lr.Path != "/m/b.mkv" || lr.Start != 0 || lr.AudioTrack != -1 || lr.SubSet {
		t.Fatalf("defaults: %+v %v", lr, err)
	}
	lr, err = parse(`{"cmd":"load","path":"/b.mkv","start":12.5,"audio_track":1,"sub_track":null,"audio_offset":-0.1}`)
	if err != nil || lr.Start != 12.5 || lr.AudioTrack != 1 || !lr.SubSet || lr.SubTrack != -1 {
		t.Fatalf("fields: %+v %v", lr, err)
	}
	if lr, err = parse(`{"cmd":"load","path":"/b.mkv","sub_track":2}`); err != nil || !lr.SubSet || lr.SubTrack != 2 {
		t.Fatalf("sub_track 2: %+v %v", lr, err)
	}

	for _, automatic := range []string{`{"cmd":"load","path":"/b.mkv","sub_track":"auto"}`, `{"cmd":"load","path":"/b.mkv","sub_track":"a\u0075to"}`} {
		if lr, err = parse(automatic); err != nil || !lr.SubAuto || lr.SubSet {
			t.Fatalf("auto: %+v %v", lr, err)
		}
	}
	for _, bad := range []string{
		`{"cmd":"load"}`,
		`{"cmd":"load","path":"b.mkv"}`,
		`{"cmd":"load","path":"/b.mkv","start":-1}`,
		`{"cmd":"load","path":"/b.mkv","audio_track":-1}`,
		`{"cmd":"load","path":"/b.mkv","audio_track":0.5}`,
		`{"cmd":"load","path":"/b.mkv","sub_track":"x"}`,
		`{"cmd":"load","path":"/b.mkv","sub_track":-2}`,
	} {
		if _, err := parse(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// The input thread's side: no reply until the file is open; then a new
// seek generation at start, playing, EOF cleared, committed, ok; then
// loaded and the audio offset. A newer load answers the older one ok=false
// and a stale "opened" is not committed; a failed open replies the error.
func TestControlLoadStateMachine(t *testing.T) {
	_, l, _, a, path := newTestControl(t)
	fl := &fakeLoader{events: make(chan LoadEvent, 8)}
	l.loader = fl
	m := NewModel(config.Default())
	m.Message, m.Safety.Paused, m.MediaPTS = "END OF FILE - ESC QUITS", true, 99
	c := dialControl(t, path)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")

	c.send(`{"cmd":"load","path":"/media/ep2.mkv","start":12.5,"audio_track":1,"sub_track":null,"audio_offset":0.2,"id":1}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	if r := fl.reqs[0]; r.Path != "/media/ep2.mkv" || r.Start != 12.5 || r.AudioTrack != 1 || !r.SubSet || r.SubTrack != -1 {
		t.Fatalf("request %+v", r)
	}
	c.send(`{"cmd":"status","id":"s"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "s" {
		t.Fatalf("load answered before the file opened: %v", r)
	}
	if m.SeekGeneration != 0 || len(fl.commits) != 0 {
		t.Fatal("committed before open")
	}

	fl.events <- LoadEvent{Seq: 1, Phase: LoadOpened, File: "/media/ep2.mkv"}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != 1.0 || r["ok"] != true {
		t.Fatalf("reply %v", r)
	}
	if m.SeekGeneration != 1 || m.SeekSeconds != 12.5 || m.MediaPTS != 12.5 || m.Safety.Paused {
		t.Fatalf("model: gen %d seek %g pts %g paused %t", m.SeekGeneration, m.SeekSeconds, m.MediaPTS, m.Safety.Paused)
	}
	if len(fl.commits) != 1 || fl.commits[0] != (loadCommit{1, 1}) {
		t.Fatalf("commits %v", fl.commits)
	}
	env := controlEnv{duration: 300}
	s := m.Snapshot()
	if m.controlStatus(&s, &env, time.Now()).EOF {
		t.Fatal("EOF not cleared by the load")
	}

	fl.events <- LoadEvent{Seq: 1, Phase: LoadSwapped, File: "/media/ep2.mkv", Duration: 300, Chapters: testChapters[:2]}
	ev := stepRead(t, l, &m, c, "loaded")
	chapters, _ := ev["chapters"].([]any)
	if ev["file"] != "/media/ep2.mkv" || ev["duration"] != 300.0 || ev["position"] != 12.5 || len(chapters) != 2 {
		t.Fatalf("loaded %v", ev)
	}
	if ch := chapters[1].(map[string]any); ch["start"] != 60.0 || ch["title"] != "A" {
		t.Fatalf("chapter %v", ch)
	}
	if math.Abs(a.offset-.2) > 1e-9 {
		t.Fatalf("audio_offset %g", a.offset)
	}
	if len(l.committed) != 0 {
		t.Fatal("swapped load still waiting")
	}

	// A newer load cancels the older one; the older one's "opened" is stale.
	c.send(`{"cmd":"load","path":"/media/ep3.mkv","id":2}`)
	c.send(`{"cmd":"load","path":"/media/ep4.mkv","start":3,"id":3}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != 2.0 || r["ok"] != false || !strings.Contains(r["error"].(string), "cancelled by a newer load") {
		t.Fatalf("older load: %v", r)
	}
	fl.events <- LoadEvent{Seq: 2, Phase: LoadOpened}
	fl.events <- LoadEvent{Seq: 3, Phase: LoadOpened}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != 3.0 || r["ok"] != true {
		t.Fatalf("newer load: %v", r)
	}
	if len(fl.commits) != 2 || fl.commits[1] != (loadCommit{3, 2}) || m.SeekSeconds != 3 {
		t.Fatalf("commits %v seek %g", fl.commits, m.SeekSeconds)
	}

	// A failed open: ok=false with the error, nothing committed.
	c.send(`{"cmd":"load","path":"/media/missing.mkv","id":4}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 4 })
	fl.events <- LoadEvent{Seq: 4, Phase: LoadFailed, Err: errors.New("load: open: no such file")}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != 4.0 || r["ok"] != false || r["error"] != "load: open: no such file" {
		t.Fatalf("failed load: %v", r)
	}
	if len(fl.commits) != 2 || m.SeekGeneration != 2 {
		t.Fatal("a failed load committed")
	}

	// Refusals answered at once.
	for _, tc := range []struct{ line, err string }{
		{`{"cmd":"load","path":"rel.mkv","id":5}`, "load: path must be absolute"},
		{`{"cmd":"load","id":6}`, "load needs path"},
	} {
		c.send(tc.line)
		if r := stepRead(t, l, &m, c, "reply"); r["ok"] != false || r["error"] != tc.err {
			t.Errorf("%s: %v", tc.line, r)
		}
	}
	m.ab = &ABSession{}
	c.send(`{"cmd":"load","path":"/x.mkv","id":7}`)
	if r := stepRead(t, l, &m, c, "reply"); r["ok"] != false || r["error"] != "the A/B test owns the file" {
		t.Fatalf("A/B: %v", r)
	}
}

// The picture owner's loadSwitch: a newer request cancels the loader in
// flight; an uncommitted staged load is dropped by a newer request, a
// committed one is kept and swaps first; take waits for the generation.
func TestLoadSwitchStateMachine(t *testing.T) {
	gate := make(chan struct{})
	var mu sync.Mutex
	var cancelled []string
	open := func(ctx context.Context, req LoadRequest, _ loadEnv) (*loadedMedia, error) {
		switch req.Path {
		case "/slow":
			select {
			case <-gate:
			case <-ctx.Done():
				mu.Lock()
				cancelled = append(cancelled, req.Path)
				mu.Unlock()
				return nil, ctx.Err()
			}
		case "/bad":
			return nil, errors.New("load: open: boom")
		}
		return &loadedMedia{seq: req.seq, path: req.Path, tracks: &MediaTracks{}}, nil
	}
	s := newLoadSwitch(context.Background(), open, nil)
	defer s.close()
	env := loadEnv{log: io.Discard}
	var events []LoadEvent
	emit := func(e LoadEvent) { events = append(events, e) }
	waitEvents := func(n int, commit *loadCommit) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(events) < n {
			if time.Now().After(deadline) {
				t.Fatalf("events %+v, want %d", events, n)
			}
			time.Sleep(time.Millisecond)
			s.step(nil, commit, env, emit)
		}
	}
	s.step(&LoadRequest{Path: "/slow", seq: 1}, nil, env, emit)
	s.step(&LoadRequest{Path: "/fast", seq: 2}, nil, env, emit)
	waitEvents(1, nil)
	close(gate)
	time.Sleep(20 * time.Millisecond)
	s.step(nil, nil, env, emit)
	mu.Lock()
	if len(events) != 1 || events[0].Seq != 2 || events[0].Phase != LoadOpened || events[0].File != "/fast" || len(cancelled) != 1 {
		t.Fatalf("supersede: events %+v cancelled %v", events, cancelled)
	}
	mu.Unlock()
	if s.take(nil, 9) != nil || s.take(&loadCommit{2, 3}, 2) != nil {
		t.Fatal("taken before commit/generation")
	}
	if m := s.take(&loadCommit{2, 3}, 3); m == nil || m.path != "/fast" || s.staged != nil {
		t.Fatal("committed load not taken at its generation")
	}

	// Uncommitted staged load dropped by a newer request (which fails).
	s.step(&LoadRequest{Path: "/fast", seq: 3}, nil, env, emit)
	waitEvents(2, nil)
	s.step(&LoadRequest{Path: "/bad", seq: 4}, nil, env, emit)
	waitEvents(3, nil)
	if s.staged != nil || events[2].Seq != 4 || events[2].Phase != LoadFailed || events[2].Err == nil {
		t.Fatalf("drop + fail: staged %v events %+v", s.staged, events)
	}

	// A committed staged load survives a newer request and goes first.
	s.step(&LoadRequest{Path: "/fast", seq: 5}, nil, env, emit)
	waitEvents(4, nil)
	commit := &loadCommit{5, 7}
	s.step(&LoadRequest{Path: "/fast", seq: 6}, commit, env, emit)
	time.Sleep(20 * time.Millisecond)
	s.step(nil, commit, env, emit)
	if len(events) != 4 || s.staged == nil || s.staged.seq != 5 {
		t.Fatalf("committed load dropped: %+v", events)
	}
	if m := s.take(commit, 7); m == nil || m.seq != 5 {
		t.Fatal("committed load not taken")
	}
	waitEvents(5, commit)
	if events[4].Seq != 6 || events[4].Phase != LoadOpened {
		t.Fatalf("after the swap: %+v", events[4])
	}
}

// fakeFileAudio is an audio owner that records file switches.
type fakeFileAudio struct {
	fakeControlAudio
	mu       sync.Mutex
	opened   []LoadRequest
	switched []loadCommit
	paths    []string
	failOpen bool
}

type nopPCM struct{ closed bool }

func (*nopPCM) Next() (*audio.Block, error) { return nil, io.EOF }
func (*nopPCM) Seek(float64) error          { return nil }
func (d *nopPCM) Close()                    { d.closed = true }

func (a *fakeFileAudio) Status() audio.PlaybackStatus {
	s := a.fakeControlAudio.Status()
	// nopPCM has no samples to play. Opening is complete, with no audio
	// tail to wait for; the embedded control fake otherwise stays unready.
	s.Ready = true
	return s
}

func (a *fakeFileAudio) OpenFile(path string, track int) (audio.PCMDecoder, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opened = append(a.opened, LoadRequest{Path: path, AudioTrack: track})
	if a.failOpen && track >= 0 {
		return nil, -1, errors.New("no such track")
	}
	return &nopPCM{}, max(track, 0), nil
}
func (a *fakeFileAudio) SwitchFile(path string, d audio.PCMDecoder, track int, generation uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.switched = append(a.switched, loadCommit{uint64(track), generation})
	a.paths = append(a.paths, path)
	return nil
}

func loadTestConfig() config.Config {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	return c
}

// The loader against real fixtures: subtitles chosen exactly as at startup
// (default ASS track, sidecar script first, sub_track override, SRT through
// its own demuxer, off), fonts from the new file, audio opened with the
// requested track (default on failure), plan errors refuse.
func TestOpenLoad(t *testing.T) {
	tracks := subtest.TracksFixture(t)
	env := loadEnv{cfgs: []config.Config{loadTestConfig()}, w: 640, h: 480, log: io.Discard}
	open := func(req LoadRequest) *loadedMedia {
		t.Helper()
		l, err := openLoad(context.Background(), req, env)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.close)
		return l
	}
	l := open(LoadRequest{Path: tracks, AudioTrack: -1})
	if l.subs == nil || l.subs.track != 0 || l.subs.renderer.Fonts() == 0 || len(l.tracks.Subtitles) != 3 {
		t.Fatalf("default subtitles: %+v", l.subs)
	}
	if math.Abs(l.meta.Duration.Seconds()-3) > .1 || l.meta.FrameRate != (media.Rate{Num: 24, Den: 1}) || len(l.variants) != 1 {
		t.Fatalf("meta %v %v", l.meta.Duration, l.meta.FrameRate)
	}
	if w, h := subtitleSize(l.variants[0].setup); l.subW != w || l.subH != h {
		t.Fatalf("subtitle size %dx%d, want %dx%d", l.subW, l.subH, w, h)
	}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1, SubSet: true, SubTrack: 1}); l.subs == nil || l.subs.track != 1 || l.subs.renderer.Events() != 1 {
		t.Fatalf("sub_track 1 (SRT): %+v", l.subs)
	}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1, SubSet: true, SubTrack: -1}); l.subs != nil {
		t.Fatal("sub_track null still shows subtitles")
	}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1, SubSet: true, SubTrack: 9}); l.subs == nil || l.subs.track != 0 {
		t.Fatal("a missing sub_track does not fall back to the default")
	}
	// --sub names the launch file's script only; --no-subs carries over.
	env.subs = subs.Options{File: "/launch.ass"}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1}); l.subs == nil || l.subs.track != 0 {
		t.Fatal("--sub applied to a loaded file")
	}
	env.subs = subs.Options{Disabled: true}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1}); l.subs != nil {
		t.Fatal("--no-subs ignored")
	}
	if l := open(LoadRequest{Path: tracks, AudioTrack: -1, SubSet: true, SubTrack: 0}); l.subs == nil || l.subs.track != 0 {
		t.Fatal("sub_track does not override --no-subs")
	}
	env.subs = subs.Options{}
	// A sidecar script next to the new file wins over its embedded track.
	mkv, _ := subtest.Fixture(t)
	if l := open(LoadRequest{Path: mkv, AudioTrack: -1}); l.subs == nil || l.subs.track != subs.SidecarTrack || l.subs.renderer.Events() == 0 {
		t.Fatalf("sidecar not chosen: %+v", l.subs)
	}

	// Audio: the requested track, the default when it cannot open.
	fa := &fakeFileAudio{}
	env.audio = fa
	if l := open(LoadRequest{Path: tracks, AudioTrack: 1}); !l.useAudio || l.audio == nil || l.audioTrack != 1 {
		t.Fatalf("audio %v track %d", l.audio, l.audioTrack)
	}
	fa.failOpen = true
	if l := open(LoadRequest{Path: tracks, AudioTrack: 1}); l.audio == nil || l.audioTrack != 0 || len(fa.opened) != 3 || fa.opened[2].AudioTrack != -1 {
		t.Fatalf("fallback: %+v", fa.opened)
	}
	env.audio = nil

	// Refusals: missing file, a directory, a plan the panel cannot meet.
	if _, err := openLoad(context.Background(), LoadRequest{Path: "/nonexistent/x.mkv"}, env); err == nil || !strings.HasPrefix(err.Error(), "load: ") {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := openLoad(context.Background(), LoadRequest{Path: t.TempDir()}, env); err == nil {
		t.Fatal("directory accepted")
	}
	// More tube lines than the file has: resampled up, not refused.
	tall := loadTestConfig()
	tall.TubeLines = 480
	env.cfgs = []config.Config{tall}
	if l := open(LoadRequest{Path: tracks}); l.variants[0].setup.Lines != 480 || l.meta.Height >= 480 {
		t.Fatalf("tube_lines above the new file's height: %d lines for a %d-line file", l.variants[0].setup.Lines, l.meta.Height)
	}
	// More scanlines than the 480-row panel has rows cannot be drawn.
	tall.TubeLines = 576
	env.cfgs = []config.Config{tall}
	if _, err := openLoad(context.Background(), LoadRequest{Path: tracks}, env); err == nil || err.Error() != "load: surface cannot fit one panel row per source line" {
		t.Fatalf("576 scanlines on 480 rows: %v", err)
	}
	env.cfgs = []config.Config{loadTestConfig()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if l, err := openLoad(ctx, LoadRequest{Path: tracks}, env); err == nil || l != nil {
		t.Fatal("cancelled load returned media")
	}
}

// Headless, end to end through the real picture worker on a GPU device,
// this test standing in for the render thread (takes and retires slots,
// answers a re-plan) and the input thread (commits): a same-rate file
// swaps with black first and no re-plan; a different-rate file and a
// different-size file re-plan through the metadata channel while black is
// up (textures reallocated); a failed open keeps the file. File, duration,
// tracks, subtitles, audio and EOF follow the swap.
func TestPictureWorkerLoad(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	a := mediatest.Clip(t, "a", 320, 240, "24", 2, "gray", 0)
	b := subtest.TracksFixture(t) // 320x240 24 fps, 3 s, three subtitle tracks
	c := mediatest.Clip(t, "c", 320, 240, "25", 2, "gray", 0)
	big := mediatest.Clip(t, "big", 640, 480, "25", 2, "gray", 0)
	const w, h = 640, 480
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
		p.slots[i].texture.Clear(.5, .5, .5, 1) // stale content a black frame must replace
	}
	defer func() {
		d.Finish()
		for i := range p.slots {
			p.slots[i].texture.Close()
		}
	}()
	p.wanted.Store(1 << 62) // file a plays straight to its end
	cfg := loadTestConfig()
	fa := &fakeFileAudio{}
	r := &NativeRenderer{Config: cfg, Path: a, AudioFactory: func(string) (Audio, error) { return fa, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	v, err := planVariant(cfg, (<-metadata).meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}

	// The render thread's stand-in, on this (locked) thread.
	type taken struct {
		generation uint64
		pts        int64
		peak       float32
	}
	var got []taken
	var replans []media.Metadata
	var eofSeen bool
	tick := func() {
		if i := p.pending.Swap(-1); i >= 0 {
			px, err := p.slots[i].texture.Readback()
			if err != nil {
				t.Fatal(err)
			}
			var peak float32
			for k, v := range px {
				if k%4 != 3 {
					peak = max(peak, v)
				}
			}
			got = append(got, taken{p.slots[i].generation, p.slots[i].pts, peak})
			p.slots[i].state.Store(0)
		}
		select {
		case m := <-metadata: // adopt the loader's plans, as the render thread does
			want, err := planVariants([]config.Config{cfg}, m.meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m.variants, want) || len(m.setups) != len(want) || !reflect.DeepEqual(m.setups[0], want[0].setup) {
				t.Fatal("load did not carry its prepared plans and setups")
			}
			replans = append(replans, m.meta)
			setup <- m.setups
		default:
		}
		select {
		case s := <-status:
			if s.Fatal || strings.HasPrefix(s.Message, "MEDIA ERROR") {
				t.Fatalf("worker failed: %q", s.Message)
			}
			eofSeen = eofSeen || strings.HasPrefix(s.Message, "END OF FILE")
		default:
		}
		p.nudge()
		time.Sleep(time.Millisecond)
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("no %s (taken %d, replans %d)", what, len(got), len(replans))
			}
			tick()
		}
	}
	event := func(phase LoadPhase) LoadEvent {
		t.Helper()
		var ev LoadEvent
		until("load event", func() bool {
			select {
			case ev = <-r.LoadEvents():
				return true
			default:
				return false
			}
		})
		if ev.Phase != phase {
			t.Fatalf("load event %+v, want phase %d", ev, phase)
		}
		return ev
	}
	until("file a at its end", func() bool { return eofSeen && r.media.Load() != nil })
	if got[0].peak <= 0 {
		t.Fatal("file a's picture is black")
	}
	var generation uint64
	load := func(path string, start float64) LoadEvent {
		t.Helper()
		seq, err := r.Load(LoadRequest{Path: path, Start: start, AudioTrack: -1})
		if err != nil {
			t.Fatal(err)
		}
		ev := event(LoadOpened)
		if ev.Seq != seq || ev.File != path {
			t.Fatalf("opened %+v", ev)
		}
		before := r.MediaFile()
		if before == path {
			t.Fatal("swapped before the commit")
		}
		generation++
		// Input thread: commit, then the generation; render thread: the seek.
		r.CommitLoad(seq, generation)
		p.wanted.Store(int64(start * float64(time.Second)))
		p.seekNS.Store(int64(start * float64(time.Second)))
		p.seekGeneration.Store(generation)
		return event(LoadSwapped)
	}
	firstOf := func(gen uint64) []taken {
		var out []taken
		for _, x := range got {
			if x.generation == gen {
				out = append(out, x)
			}
		}
		return out
	}

	// Same rate and size: black at start, then file b; no re-plan.
	ev := load(b, 1.01)
	if ev.File != b || math.Abs(ev.Duration-3) > .1 || r.MediaFile() != b || math.Abs(r.MediaDuration()-3) > .1 {
		t.Fatalf("swapped %+v; MediaFile %q duration %g", ev, r.MediaFile(), r.MediaDuration())
	}
	if mt := r.MediaTracks(); mt == nil || len(mt.Subtitles) != 3 || r.SubtitleTrack() != 0 {
		t.Fatalf("tracks after load: %+v sub %d", mt, r.SubtitleTrack())
	}
	until("file b's first picture", func() bool { return len(firstOf(1)) >= 2 })
	if g := firstOf(1); g[0].pts != 1010*int64(time.Millisecond) || g[0].peak != 0 || g[1].peak <= 0 {
		t.Fatalf("generation 1 pictures %+v: want black at the start, then file b", g)
	}
	if len(replans) != 0 {
		t.Fatalf("same-rate load re-planned: %+v", replans)
	}
	if r.media.Load() != nil {
		t.Fatal("EOF state not cleared by the load")
	}
	fa.mu.Lock()
	if len(fa.switched) != 1 || fa.switched[0].generation != 1 || fa.paths[0] != b {
		t.Fatalf("audio switches %+v %v", fa.switched, fa.paths)
	}
	fa.mu.Unlock()

	// A different rate: black first, then the render thread re-plans.
	load(c, 0)
	until("file c's first picture", func() bool { return len(firstOf(2)) >= 2 })
	if len(replans) != 1 || replans[0].FrameRate != (media.Rate{Num: 25, Den: 1}) {
		t.Fatalf("re-plans %+v", replans)
	}
	if g := firstOf(2); g[0].peak != 0 || g[1].peak <= 0 {
		t.Fatalf("generation 2 pictures %+v", g)
	}
	if mt := r.MediaTracks(); len(mt.Subtitles) != 0 || r.SubtitleTrack() != -1 {
		t.Fatal("file b's subtitles survived")
	}

	// A different size (same rate as c): re-planned, textures reallocated.
	load(big, .5)
	until("the big file's first picture", func() bool { return len(firstOf(3)) >= 2 })
	if len(replans) != 2 || replans[1].Width != 640 {
		t.Fatalf("re-plans %+v", replans)
	}
	if g := firstOf(3); g[0].peak != 0 || g[1].peak <= 0 {
		t.Fatalf("generation 3 pictures %+v", g)
	}

	// A failed open: reported, the file keeps playing.
	seq, err := r.Load(LoadRequest{Path: "/nonexistent/x.mkv", AudioTrack: -1})
	if err != nil {
		t.Fatal(err)
	}
	if ev := event(LoadFailed); ev.Seq != seq || ev.Err == nil {
		t.Fatalf("failed load %+v", ev)
	}
	if r.MediaFile() != big {
		t.Fatalf("file %q after a failed load", r.MediaFile())
	}
}
