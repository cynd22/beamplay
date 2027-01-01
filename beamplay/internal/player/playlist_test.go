package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/playlist"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func testPlaylist(t *testing.T, paths ...string) *Playlist {
	t.Helper()
	l := &playlist.List{Path: filepath.Join(t.TempDir(), "list"), Digest: "list"}
	for _, path := range paths {
		l.Entries = append(l.Entries, playlist.Entry{Path: path, Progress: playlist.Progress{Duration: 120}})
	}
	r, err := l.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	p := NewPlaylist(l, r, 0, 0, io.Discard)
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	return p
}
func TestConsolePlaylistInput(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := testPlaylist(t, a, filepath.Join(dir, "gone"), b)
	audio := 1
	p.list.Entries[2].Subtitle = "off"
	p.list.Entries[2].Audio = &audio
	loader := &fakeLoader{events: make(chan LoadEvent, 4)}
	s := p.attach(Capabilities{Loader: loader})
	m := NewModel(config.Default())
	m.MediaReady = true
	m.MediaPTS = 12
	now := time.Now()
	step := func(keys ...int32) {
		t.Helper()
		ev := present.Events{Keys: keyEvents(keys...)}
		if err := s.step(&m, &ev, true, now); err != nil {
			t.Fatal(err)
		}
		if len(ev.Keys) != 0 {
			t.Fatal("list navigation leaked to plain keys")
		}
	}
	step()
	if p.Snapshot().Position != 12 {
		t.Fatal("first checkpoint")
	}
	now = now.Add(4 * time.Second)
	m.MediaPTS = 20
	step()
	if p.Snapshot().Position != 20 {
		t.Fatal("periodic checkpoint")
	}
	step('n')
	if len(loader.reqs) != 1 || loader.reqs[0].Path != b || loader.reqs[0].AudioTrack != 1 || !loader.reqs[0].SubSet || loader.reqs[0].SubTrack != -1 {
		t.Fatalf("request %+v", loader.reqs)
	}
	if p.Snapshot().Current != 0 {
		t.Fatal("cursor moved before swap")
	}
	loader.events <- LoadEvent{Seq: 1, Phase: LoadOpened}
	step()
	if len(loader.commits) != 1 || m.SeekGeneration != 1 {
		t.Fatal(loader.commits)
	}
	loader.events <- LoadEvent{Seq: 1, Phase: LoadSwapped}
	step()
	if p.Snapshot().Current != 2 || p.Snapshot().Entries[0].Position != 20 {
		t.Fatal(p.Snapshot())
	}
	if !p.Jump(0) || p.Jump(7) {
		t.Fatal("drawer jump")
	}
	step()
	loader.events <- LoadEvent{Seq: 2, Phase: LoadOpened}
	loader.events <- LoadEvent{Seq: 2, Phase: LoadSwapped}
	step()
	m.MediaReady = true
	m.mediaGeneration = m.SeekGeneration
	m.MediaPTS = 120
	step(';')
	m.Message = "END OF FILE - ESC QUITS"
	step()
	got := p.Snapshot()
	if !m.Safety.Quit || got.Current != 2 || got.Finished || got.Position != 0 || !got.Entries[0].Watched {
		t.Fatal(got)
	}
}
func TestConsolePlaylistFallbackAndEscape(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	if err := os.WriteFile(a, nil, 0600); err != nil {
		t.Fatal(err)
	}
	p := testPlaylist(t, a, a)
	l := &fakeLoader{events: make(chan LoadEvent, 1)}
	s := p.attach(Capabilities{Loader: l})
	m := NewModel(config.Default())
	m.MediaReady = true
	m.MediaPTS = 42
	ev := present.Events{Keys: keyEvents('n', present.KeyEscape)}
	if err := s.step(&m, &ev, true, time.Now()); err != nil || len(l.reqs) != 0 {
		t.Fatal(err, l.reqs)
	}
	ev.Keys = keyEvents('n')
	if err := s.step(&m, &ev, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	l.events <- LoadEvent{Seq: 1, Phase: LoadFailed, Err: errors.New("cannot replan")}
	var restart *RestartEntry
	if err := s.step(&m, &ev, true, time.Now()); !errors.As(err, &restart) || restart.Reason != "cannot replan" {
		t.Fatalf("%v", err)
	}
	s.checkpoint(&m, time.Now(), false)
	got := p.Snapshot()
	if got.Current != 1 || got.Position != 0 || got.Entries[0].Position != 42 {
		t.Fatal(got)
	}
}

func TestNativeRunConsolePlaylist(t *testing.T) {
	for _, mode := range []struct {
		name string
		kms  bool
	}{{"window", false}, {"direct", true}} {
		t.Run(mode.name, func(t *testing.T) {
			testenv.RequireGPU(t)
			a := mediatest.Clip(t, "first", 160, 120, "24", 1, "white", 0)
			b := mediatest.Clip(t, "second", 160, 120, "30", 45, "gray", 0)
			p := testPlaylist(t, a, b)
			h := startFakeRunWith(t, a, mode.kms, nil, false, fakeRunOptions{list: p, panel: true, bar: true})
			h.until("EOF loads file with new cadence", func() bool { return h.r.MediaFile() == b && h.r.ready(1, .1) && p.Snapshot().Current == 1 })
			if !p.Snapshot().Entries[0].Watched || h.state(func(f *fakeDisplay) bool { return f.hidden || f.snapshot.Beam }) {
				t.Fatal("lost display, beam state or watched mark")
			}
			h.edit(func(f *fakeDisplay) { f.keys = keyEvents('c', present.KeyUp, '\r') })
			h.until("drawer reopens the first entry", func() bool { return h.r.MediaFile() == a && p.Snapshot().Current == 0 })
			h.quit("")
		})
	}
}

type listEOFRenderer struct{}

func (listEOFRenderer) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], status chan<- Status) {
	status <- Status{Message: "END OF FILE - ESC QUITS", Ready: true, MediaPTS: 13}
	<-ctx.Done()
}

type listEOFWindow struct {
	reviewWindow
	snapshots int
}

func (w *listEOFWindow) StateChanged(s Snapshot) { w.snapshots++ }
func (w *listEOFWindow) PollEvents() (present.Events, error) {
	if w.snapshots >= 4 {
		return present.Events{Escape: true}, nil
	}
	return present.Events{Keys: keyEvents('n')}, nil
}

func TestConsolePlaylistDisabledHoldsEOF(t *testing.T) {
	// Observe the normal input loop across multiple polls after EOF with N held.
	// A plain single file should stay open until Esc, without a live load.
	w := &listEOFWindow{}
	l := &fakeLoader{events: make(chan LoadEvent, 1)}
	done, err := Run(context.Background(), w, listEOFRenderer{}, Capabilities{Loader: l, StateObserver: w}, config.Default(), nil)
	<-done
	if err != nil || w.snapshots != 4 || len(l.reqs) != 0 {
		t.Fatalf("snapshots=%d loads=%v err=%v", w.snapshots, l.reqs, err)
	}
}

func TestConsolePlaylistFinalEOF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "only")
	p := testPlaylist(t, path)
	m := NewModel(config.Default())
	m.MediaReady = true
	m.Message = "END OF FILE - ESC QUITS"
	m.MediaPTS = 120
	s := p.attach(Capabilities{})
	if err := s.step(&m, &present.Events{}, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.checkpoint(&m, time.Now(), false)
	state := p.Snapshot()
	if !state.Finished || !m.Safety.Quit || !state.Entries[0].Watched || state.Entries[0].Position != 0 {
		t.Fatal(state)
	}
}

func TestConsolePlaylistPreviousAndRestartLook(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "movie")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	p := testPlaylist(t, path, path)
	p.list.Entries[0].Look = filepath.Join(dir, "new.toml")
	p.cursor(1, 24, false)
	s := p.attach(Capabilities{})
	m := NewModel(config.Default())
	m.MediaReady = true
	m.MediaPTS = 24
	e := present.Events{Keys: keyEvents('p')}
	err := s.step(&m, &e, true, time.Now())
	var restart *RestartEntry
	if !errors.As(err, &restart) || p.Snapshot().Current != 0 || p.Snapshot().Position != 0 || len(e.Keys) != 0 {
		t.Fatalf("%+v %+v %v", p.Snapshot(), e, err)
	}
}

func TestConsolePlaylistLiveShaderThenFile(t *testing.T) {
	file := writePreset(t, "file", "")
	shader := writePreset(t, "new.toml", "white_nits = 150\nmask_strength = 0.5\n")
	p := testPlaylist(t, file, file)
	p.list.Entries[1].Look = shader
	looks := &fakeLooker{events: make(chan LookEvent, 1)}
	loads := &fakeLoader{events: make(chan LoadEvent, 1)}
	s := p.attach(Capabilities{Look: looks, Loader: loads})
	m := NewModel(lookLaunch())
	e := present.Events{Keys: keyEvents('n')}
	if err := s.step(&m, &e, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(looks.reqs) != 1 || len(loads.reqs) != 0 {
		t.Fatalf("look requests %v load requests %v", looks.reqs, loads.reqs)
	}
	req := looks.reqs[0]
	looks.events <- LookEvent{Seq: req.seq, Set: &lookSet{path: shader, cfgs: []config.Config{req.cfg}}}
	if err := s.step(&m, &e, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if m.lookPath != shader || len(loads.reqs) != 1 {
		t.Fatalf("look %q loads %v", m.lookPath, loads.reqs)
	}
}

func TestConsolePlaylistEscBeforeFirstFrameSavesSelectedStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list")
	l := &playlist.List{Path: path, Digest: "fresh", Entries: []playlist.Entry{{Path: "/one"}, {Path: "/two"}}}
	p := NewPlaylist(l, playlist.Record{}, 1, 20, io.Discard)
	done, err := Run(context.Background(), &reviewWindow{}, listEOFRenderer{}, Capabilities{Playlist: p, Start: listStart(20)}, config.Default(), nil)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Close(); err != nil {
		t.Fatal(err)
	}
	record, err := l.ReadRecord()
	if err != nil || record.Path != "/two" || record.Position != 20 {
		t.Fatalf("%+v %v", record, err)
	}
}

type listStart float64

func (s listStart) Start() float64 { return float64(s) }
