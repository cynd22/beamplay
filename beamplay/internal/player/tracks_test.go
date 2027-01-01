package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"beamplay/internal/testenv"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var testChapters = []media.Chapter{{Start: 0, End: 60, Title: "Intro"}, {Start: 60, End: 300, Title: "A"}, {Start: 300, End: 600, Title: "B"}}

func TestChapterTarget(t *testing.T) {
	for _, tc := range []struct {
		pos  float64
		by   int
		want float64
		ok   bool
	}{
		{0, 1, 60, true},
		{30, 1, 60, true},
		{59.8, 1, 300, true}, // a landed seek sits just before the start
		{60, 1, 300, true},
		{310, 1, 0, false},   // no next chapter
		{100, -1, 60, true},  // > 3 s in: start of the current chapter
		{62, -1, 0, true},    // <= 3 s in: the one before
		{63.5, -1, 60, true}, // 3.5 s in: restart
		{301, -1, 60, true},
		{299.7, -1, 60, true}, // just before B's start counts as in B
		{10, -1, 0, true},     // first chapter: its start
		{1, -1, 0, true},
	} {
		got, ok := chapterTarget(testChapters, tc.pos, tc.by)
		if got != tc.want || ok != tc.ok {
			t.Errorf("chapterTarget(%g, %+d) = %g %t, want %g %t", tc.pos, tc.by, got, ok, tc.want, tc.ok)
		}
	}
	// Before the first chapter: previous goes to the file start.
	if got, ok := chapterTarget([]media.Chapter{{Start: 30, End: 60}}, 10, -1); got != 0 || !ok {
		t.Errorf("before first chapter: %g %t", got, ok)
	}
}

type fakeTracks struct {
	tracks  *MediaTracks
	shown   int
	request []int
}

func (f *fakeTracks) MediaTracks() *MediaTracks { return f.tracks }
func (f *fakeTracks) SubtitleTrack() int        { return f.shown }
func (f *fakeTracks) SwitchSubtitle(track int) error {
	if f.tracks == nil {
		return errors.New("media not open yet")
	}
	f.request = append(f.request, track)
	return nil
}

type switchAudio struct {
	fakeControlAudio
	track    int
	switched []int
}

func (a *switchAudio) Status() audio.PlaybackStatus {
	return audio.PlaybackStatus{DeviceOffset: a.offset, Track: a.track}
}
func (a *switchAudio) SwitchTrack(i int) error { a.switched = append(a.switched, i); return nil }

func TestControlChapterCommand(t *testing.T) {
	m := NewModel(config.Default())
	tr := &fakeTracks{tracks: &MediaTracks{Chapters: testChapters}}
	env := controlEnv{tracks: tr, duration: 600}
	m.MediaPTS = 100
	if _, err := m.controlCommand(&control.Request{Cmd: "chapter", By: f(1)}, &env); err != nil || m.SeekSeconds != 300 || m.SeekGeneration != 1 {
		t.Fatalf("next: err %v seek %g gen %d", err, m.SeekSeconds, m.SeekGeneration)
	}
	// The seek has not landed: a second "previous" counts from 300, so
	// it goes to A's start rather than restarting from the stale 100.
	if _, err := m.controlCommand(&control.Request{Cmd: "chapter", By: f(-1)}, &env); err != nil || m.SeekSeconds != 60 {
		t.Fatalf("prev during seek: err %v seek %g", err, m.SeekSeconds)
	}
	m.mediaGeneration, m.MediaPTS = m.SeekGeneration, 450
	if _, err := m.controlCommand(&control.Request{Cmd: "chapter", By: f(1)}, &env); err == nil || err.Error() != "no next chapter" {
		t.Fatalf("past last: %v", err)
	}
	for _, by := range []*float64{nil, f(2), f(.5)} {
		if _, err := m.controlCommand(&control.Request{Cmd: "chapter", By: by}, &env); err == nil {
			t.Fatalf("by %v accepted", by)
		}
	}
	m.ab = &ABSession{}
	if _, err := m.controlCommand(&control.Request{Cmd: "chapter", By: f(1)}, &env); err == nil {
		t.Fatal("chapter seek during the A/B test")
	}
}

func TestControlTrackCommandsAndStatus(t *testing.T) {
	m := NewModel(config.Default())
	tr := &fakeTracks{tracks: &MediaTracks{Audio: make([]media.AudioStream, 2)}, shown: -1}
	a := &switchAudio{track: 1}
	env := controlEnv{tracks: tr, audio: a}
	if _, err := m.controlCommand(&control.Request{Cmd: "sub_track", Index: control.Line(2)}, &env); err != nil {
		t.Fatal(err)
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "sub_track"}, &env); err != nil { // index null: off
		t.Fatal(err)
	}
	if len(tr.request) != 2 || tr.request[0] != 2 || tr.request[1] != -1 {
		t.Fatalf("sub requests %v", tr.request)
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "sub_track", Index: control.Line(-1)}, &env); err == nil {
		t.Fatal("negative sub index accepted")
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "audio_track", Index: control.Line(1)}, &env); err != nil || len(a.switched) != 1 || a.switched[0] != 1 {
		t.Fatalf("audio_track: %v %v", err, a.switched)
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "audio_track", Index: control.Line(2)}, &env); err == nil {
		t.Fatal("audio track out of range accepted")
	}
	if _, err := m.controlCommand(&control.Request{Cmd: "audio_track"}, &env); err == nil {
		t.Fatal("audio_track without index accepted")
	}
	s := m.Snapshot()
	raw, _ := json.Marshal(m.controlStatus(&s, &env, time.Now()))
	var got map[string]any
	json.Unmarshal(raw, &got)
	if got["sub_track"] != nil || got["audio_track"] != 1.0 {
		t.Fatalf("status tracks %v %v", got["sub_track"], got["audio_track"])
	}
	tr.shown = 0
	st := m.controlStatus(&s, &env, time.Now())
	raw, _ = json.Marshal(st)
	json.Unmarshal(raw, &got)
	if got["sub_track"] != 0.0 {
		t.Fatalf("sub_track %v", got["sub_track"])
	}
	// A track change is a status edge.
	tr.shown = 1
	if m.controlStatus(&s, &env, time.Now()).Edge() == st.Edge() {
		t.Fatal("sub_track change not an edge")
	}
	// No audio owner: null.
	env.audio = nil
	raw, _ = json.Marshal(m.controlStatus(&s, &env, time.Now()))
	json.Unmarshal(raw, &got)
	if got["audio_track"] != nil {
		t.Fatalf("audio_track without audio %v", got["audio_track"])
	}
}

// NativeRenderer.SwitchSubtitle validates on the input thread and leaves
// one request for the picture owner.
func TestNativeSwitchSubtitleValidates(t *testing.T) {
	r := &NativeRenderer{}
	if r.SubtitleTrack() != -1 {
		t.Fatalf("initial sub track %d", r.SubtitleTrack())
	}
	if err := r.SwitchSubtitle(0); err == nil {
		t.Fatal("switch before open accepted")
	}
	r.tracks.Store(&MediaTracks{Subtitles: []media.SubtitleStream{
		{Index: 0, Codec: "ass", ASS: true, Text: true},
		{Index: 1, Codec: "hdmv_pgs_subtitle", Bitmap: true},
		{Index: 2, Codec: "subrip", Text: true},
	}})
	if err := r.SwitchSubtitle(1); err == nil || err.Error() != "bitmap subtitles not supported" {
		t.Fatalf("bitmap: %v", err)
	}
	if err := r.SwitchSubtitle(3); err == nil {
		t.Fatal("out of range accepted")
	}
	if r.subRequest.Load() != nil {
		t.Fatal("a refused switch left a request")
	}
	for _, track := range []int{2, -1} {
		if err := r.SwitchSubtitle(track); err != nil {
			t.Fatal(err)
		}
		if req := r.subRequest.Swap(nil); req == nil || req.track != track {
			t.Fatalf("request %+v, want %d", req, track)
		}
	}
}

func TestHelloChapters(t *testing.T) {
	src := struct {
		fakeControlSource
		*fakeTracks
	}{fakeControlSource{}, &fakeTracks{tracks: &MediaTracks{Chapters: testChapters[:2]}}}
	l := newControlLoop(nil, Capabilities{Control: src, Tracks: src})
	m := NewModel(config.Default())
	raw, _ := json.Marshal(l.hello(&m))
	var got struct {
		Chapters []map[string]any `json:"chapters"`
	}
	json.Unmarshal(raw, &got)
	if len(got.Chapters) != 2 || got.Chapters[1]["start"] != 60.0 || got.Chapters[1]["end"] != 300.0 || got.Chapters[1]["title"] != "A" {
		t.Fatalf("hello chapters %s", raw)
	}
}

type cursorWindow struct {
	fakeControlWindow
	fullscreen bool
}

func (w *cursorWindow) DefaultCursorVisible() bool { return !w.fullscreen }

// A client that showed the cursor leaves: fullscreen hides it again (as at
// startup); a windowed player shows it.
func TestCursorRestoredOnDisconnect(t *testing.T) {
	for _, fullscreen := range []bool{true, false} {
		_, l, _, _, path := newTestControl(t)
		w := &cursorWindow{fullscreen: fullscreen}
		l.win = w
		l.defaultCursorVisible = w.DefaultCursorVisible
		m := NewModel(config.Default())
		c := dialControl(t, path)
		stepUntil(t, l, &m, l.connected)
		c.next("hello")
		c.send(`{"cmd":"cursor","visible":` + map[bool]string{true: "true", false: "false"}[fullscreen] + `}`)
		stepRead(t, l, &m, c, "reply")
		c.conn.Close()
		stepUntil(t, l, &m, func() bool { return !l.connected() })
		w.mu.Lock()
		cursor := append([]bool(nil), w.cursor...)
		w.mu.Unlock()
		if len(cursor) != 2 || cursor[1] != !fullscreen {
			t.Fatalf("fullscreen %t: cursor calls %v, want the last to be %t", fullscreen, cursor, !fullscreen)
		}
	}
}

// subSwitch state machine against real fixtures: load off the owner,
// install at a later step, live sink attached, off, supersede, failure.
func TestSubSwitchStateMachine(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	decoder, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	streams, err := decoder.SubtitleStreams()
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var mu sync.Mutex
	loads := map[int]int{}
	load := func(ctx context.Context, s media.SubtitleStream, cfg subs.Config) (*subs.Renderer, error) {
		mu.Lock()
		loads[s.Index]++
		mu.Unlock()
		if s.Index == 0 {
			select { // track 0 loads slowly: superseded below
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if s.Index == 2 && cfg.FrameWidth == 99 {
			return nil, errors.New("boom")
		}
		return subs.LoadTrack(ctx, mkv, s, nil, cfg)
	}
	sw := newSubSwitch(context.Background(), load, streams, subs.Config{StorageWidth: 320, StorageHeight: 240})
	defer sw.close()
	shown := []int{}
	var failures []string
	overlays := 0
	env := subEnv{log: io.Discard, decoder: decoder, w: 320, h: 240,
		overlay: func() (*gpu.Overlay, error) { overlays++; return nil, nil },
		shown:   func(t int) { shown = append(shown, t) },
		failed:  func(m string) { failures = append(failures, m) }}
	wait := func(cur *pictureSubs, until func(*pictureSubs) bool) *pictureSubs {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !until(cur) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out; shown %v failures %v", shown, failures)
			}
			time.Sleep(2 * time.Millisecond)
			cur = sw.step(cur, nil, env)
		}
		return cur
	}

	// No subtitles at launch; choose track 1 (SRT): an overlay is made at
	// install, not before.
	var cur *pictureSubs
	cur = sw.step(cur, &subRequest{track: 1}, env)
	if cur != nil || overlays != 0 {
		t.Fatal("installed synchronously")
	}
	cur = wait(cur, func(p *pictureSubs) bool { return p.shownTrack() == 1 })
	if overlays != 1 || cur.renderer.Events() != 1 || !sw.switched || shown[len(shown)-1] != 1 {
		t.Fatalf("after install: overlays %d events %d shown %v", overlays, cur.renderer.Events(), shown)
	}
	if !hasParts(cur.renderer, 1500*time.Millisecond) {
		t.Fatal("SRT track draws nothing inside its event")
	}
	// The live decoder now feeds this renderer (same events, deduplicated).
	for range 30 {
		frame, err := decoder.Next()
		if err != nil {
			t.Fatal(err)
		}
		frame.Close()
	}
	if cur.renderer.Events() != 1 {
		t.Fatalf("live feed duplicated: %d events", cur.renderer.Events())
	}

	// Track 0 (slow) then track 2 before it lands: only track 2 installs.
	cur = sw.step(cur, &subRequest{track: 0}, env)
	cur = sw.step(cur, &subRequest{track: 2}, env)
	cur = wait(cur, func(p *pictureSubs) bool { return p.shownTrack() == 2 })
	close(gate)
	time.Sleep(50 * time.Millisecond)
	cur = sw.step(cur, nil, env)
	if cur.shownTrack() != 2 || !hasParts(cur.renderer, 250*time.Millisecond) || hasParts(cur.renderer, 1500*time.Millisecond) {
		t.Fatalf("after supersede: track %d", cur.shownTrack())
	}
	for _, s := range shown {
		if s == 0 {
			t.Fatalf("superseded track 0 was shown: %v", shown)
		}
	}

	// Off: nothing drawn, overlay kept for the next switch.
	cur = sw.step(cur, &subRequest{track: -1}, env)
	if cur.shownTrack() != -1 || cur.renderer != nil || shown[len(shown)-1] != -1 {
		t.Fatalf("off: %d %v", cur.shownTrack(), shown)
	}
	if o, err := cur.prepare(io.Discard, time.Second); o != nil || err != nil {
		t.Fatal("subtitles drawn while off")
	}

	// A failed load keeps the current state and reports it.
	env.w = 99
	cur = sw.step(cur, &subRequest{track: 2}, env)
	wait(cur, func(*pictureSubs) bool { return len(failures) > 0 })
	if cur.shownTrack() != -1 || failures[0] != "SUBTITLES: boom" {
		t.Fatalf("failure: track %d failures %v", cur.shownTrack(), failures)
	}

	// The size changing while a track loads: it is resized on install.
	env.w = 320
	cur = sw.step(cur, &subRequest{track: 2}, env)
	env.w, env.h = 640, 480
	cur = wait(cur, func(p *pictureSubs) bool { return p.shownTrack() == 2 })
	if w, h := cur.renderer.FrameSize(); w != 640 || h != 480 {
		t.Fatalf("installed at %dx%d, want 640x480", w, h)
	}
	cur.renderer.Close()
}

func hasParts(r *subs.Renderer, at time.Duration) bool {
	r.Render(at)
	_, _, _, _, p := r.Overlay()
	return len(p) > 0
}

// only a paused model re-seeks for a redraw, only to the still it was
// told about, and not once a newer seek is asked for (or under A/B).
func TestRedrawStillOnlyWhilePaused(t *testing.T) {
	m := NewModel(config.Default())
	m.SeekGeneration = 3
	m.redrawStill(3, 1.5)
	if m.SeekGeneration != 3 {
		t.Fatal("playing: re-seeked for a redraw")
	}
	m.Safety.Paused = true
	m.redrawStill(2, 1.5) // drawn before the seek to generation 3
	if m.SeekGeneration != 3 {
		t.Fatal("paused: a stale redraw overrode a newer seek")
	}
	m.redrawStill(3, 1.5)
	if m.SeekGeneration != 4 || m.SeekSeconds != 1.5-redrawSlack {
		t.Fatalf("paused redraw: generation %d seconds %g", m.SeekGeneration, m.SeekSeconds)
	}
	m.redrawStill(3, 0)
	if m.SeekGeneration != 4 {
		t.Fatal("redraw of an old generation re-seeked")
	}
	m.redrawStill(4, 0)
	if m.SeekSeconds != 0 {
		t.Fatalf("redraw at 0 seeked to %g", m.SeekSeconds)
	}
}

// Track switching end to end on the real picture worker (headless): a sub_track switch
// while paused reports the still drawn with the old track, and the paused
// model's re-seek to it draws the same frame again (not the next one).
func TestPausedSubtitleSwitchRedrawsStill(t *testing.T) {
	testenv.RequireGPU(t)
	mkv := subtest.TracksFixture(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 1280, 720
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		d.Finish()
		for i := range p.slots {
			p.slots[i].texture.Close()
		}
	}()
	p.paused.Store(true)
	p.wanted.Store(int64(1500 * time.Millisecond))
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	r := &NativeRenderer{Config: c, Path: mkv}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	v, err := planVariant(c, (<-metadata).meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}
	// await stands in for the render thread: it takes and retires slots and
	// nudges, until cond holds.
	var gen uint64
	pts := int64(-1)
	await := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if i := p.pending.Swap(-1); i >= 0 {
				if p.slots[i].generation == p.seekGeneration.Load() {
					gen, pts = p.slots[i].generation, p.slots[i].pts
				}
				p.slots[i].state.Store(0)
			}
			p.nudge()
			select {
			case s := <-status:
				if s.Fatal || strings.HasPrefix(s.Message, "MEDIA") {
					t.Fatalf("%s: worker failed: %q", what, s.Message)
				}
			case <-done:
				t.Fatalf("%s: picture worker returned", what)
			case <-time.After(time.Millisecond):
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s", what)
			}
		}
	}
	await("paused first picture", func() bool { return pts >= 0 })
	still := pts
	m := NewModel(config.Default())
	m.Safety.Paused = true
	for _, track := range []int{1, -1} { // a loaded track, then off
		if err := r.SwitchSubtitle(track); err != nil {
			t.Fatal(err)
		}
		var rgen uint64
		var seconds float64
		await(fmt.Sprintf("redraw note for track %d", track), func() bool {
			var ok bool
			rgen, seconds, ok = r.TakeRedraw()
			return ok
		})
		if rgen != gen || time.Duration(seconds*float64(time.Second)) != time.Duration(still) {
			t.Fatalf("redraw note generation %d at %gs, want %d at %v", rgen, seconds, gen, time.Duration(still))
		}
		m.SeekGeneration = gen
		m.redrawStill(rgen, seconds)
		if m.SeekGeneration != gen+1 {
			t.Fatal("paused model did not re-seek")
		}
		pts = -1
		p.seekNS.Store(int64(m.SeekSeconds * float64(time.Second)))
		p.seekGeneration.Store(m.SeekGeneration) // what the render thread does
		await("redrawn still", func() bool { return pts >= 0 && gen == m.SeekGeneration })
		if pts != still {
			t.Fatalf("redraw drew pts %v, want the still at %v", time.Duration(pts), time.Duration(still))
		}
	}
}
