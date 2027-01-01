package player

import (
	"encoding/json"
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

	"beamplay/internal/panel"
	"beamplay/internal/player/control"
	"beamplay/internal/playlist"
	"beamplay/internal/present"
	"beamplay/internal/signal"
)

func TestPlaybackMenuKeyboardAndPointer(t *testing.T) {
	b, m, sink, audio, tracks, _ := barFixture(t)
	p := b.owner
	w := &panelWindow{}
	p.pointer = w
	now := time.Now()
	poll := func(keys ...int32) present.Events {
		now = now.Add(101 * time.Millisecond)
		e := present.Events{Keys: keyEvents(keys...), Escape: len(keys) == 1 && keys[0] == present.KeyEscape}
		p.poll(m, &e, false, now)
		return e
	}
	click := func(at image.Point, button int) {
		w.push(present.InputEvent{Kind: present.InputDown, Button: button, X: float32(at.X) / 2, Y: float32(at.Y) / 2})
		poll()
	}
	poll(playbackMenuKey, present.KeyRight, present.KeyDown, '\r')
	if !reflect.DeepEqual(audio.switched, []int{1}) || b.menu != nil {
		t.Fatalf("audio row did not take effect: %v menu %v", audio.switched, b.menu)
	}
	if e := poll(playbackMenuKey, ' ', 'b', present.KeyLeft, present.KeyDown); len(e.Keys) != 0 || b.menu.selected != 1 ||
		m.Safety.Paused || !m.Safety.Beam || m.SeekGeneration != 0 {
		t.Fatalf("menu leaked a playback binding: %+v, model %+v", e, m.Safety)
	}
	poll('\r', '\r')
	if !reflect.DeepEqual(tracks.request, []int{-1}) {
		t.Fatal("subtitle off was not selected", tracks.request)
	}
	bar := panel.BarRect(sink.PanelSize())
	at := image.Pt(bar.Max.X-10, bar.Min.Y+2)
	click(at, 3)
	if b.menu == nil || b.menu.anchor != at {
		t.Fatal("right click did not anchor menu")
	}
	seek := m.SeekGeneration
	click(image.Pt(bar.Min.X+10, bar.Min.Y+1), 1)
	if b.menu != nil || m.SeekGeneration != seek {
		t.Fatal("outside click reached the seek strip")
	}
	click(at, 3)
	rect, height, _ := panel.MenuRect(sink.PanelSize(), at, 8)
	click(rect.Min.Add(image.Pt(20, 4*height+height/2)), 1)
	if m.Safety.Beam || !b.beamInput || b.menu != nil {
		t.Fatal("beam row did not use the B gate")
	}
	poll(playbackMenuKey)
	if e := poll(present.KeyEscape); e.Escape || len(e.Keys) != 0 || b.menu != nil {
		t.Fatal("first Esc did not close the menu locally")
	}
	if e := poll(present.KeyEscape); !e.Escape {
		t.Fatal("second Esc did not reach playback")
	}
}

func TestPlaybackMenuSourceAndConnectedTransport(t *testing.T) {
	b, m, sink, _, _, _ := barFixture(t)
	look := b.owner.looks.looker.(*fakeLooker)
	b.size = sink.PanelSize()
	now := time.Now()
	b.openMenu(b.size.Div(2), now)
	b.menuActivate(b.menuRows(m), 3, m, now)
	b.menuActivate(b.menuRows(m), 1, m, now)
	if len(look.reqs) != 1 || look.reqs[0].cfg.Deflicker != .8 || b.menu == nil {
		t.Fatalf("deflicker switch: %+v", look.reqs)
	}
	b.closeMenu(now)
	conn := &controlConn{out: make(chan []byte, 2)}
	b.owner.looks.cur = conn
	b.openMenu(b.size.Div(2), now)
	b.menuActivate(b.menuRows(m), 6, m, now)
	select {
	case line := <-conn.out:
		var step control.PlaylistStep
		if err := json.Unmarshal(line, &step); err != nil || step.Ev != "playlist_step" || step.Direction != 1 {
			t.Fatalf("connected next did not request a playlist move: %s (%v)", line, err)
		}
	default:
		t.Fatal("connected next did not notify the library")
	}
}

func TestPlaybackToastEventsAndExpiry(t *testing.T) {
	b, m, sink, a, tr, _ := barFixture(t)
	now := time.Now()
	b.observe(m, true, false, now)
	b.tick(m, now)
	if len(sink.images) != 0 {
		t.Fatal("initial state drew a notice")
	}
	a.track = 1
	b.observe(m, true, false, now.Add(time.Second))
	if !strings.Contains(b.toast.Text, "audio · English") {
		t.Fatal(b.toast)
	}
	b.tick(m, now.Add(time.Second))
	if len(sink.images) != 1 || b.visible || sink.images[0].Bounds().Dy() >= panel.BarRect(sink.PanelSize()).Dy() ||
		!sink.regions[0][0].Empty() || !sink.regions[0][1].Empty() || sink.regions[0][2].Empty() {
		t.Fatal("a toast woke the bar or uploaded a full-height surface")
	}
	tr.shown = -1
	b.observe(m, true, false, now.Add(2*time.Second))
	if b.toast.Text != "subtitles · off" {
		t.Fatal(b.toast)
	}
	m.lookPath = "/looks/sd480.toml"
	b.observe(m, true, false, now.Add(3*time.Second))
	if b.toast.Text != "look · SD 480" {
		t.Fatal(b.toast)
	}
	m.Config.Deband, m.Config.Deflicker = true, .5
	b.observe(m, true, false, now.Add(4*time.Second))
	if b.toast.Text != "deband on · deflicker on" {
		t.Fatal(b.toast)
	}
	m.tune.say(now.Add(5*time.Second), "SAVED custom.toml")
	b.observe(m, true, false, now.Add(5*time.Second))
	if b.toast.Text != "saved · custom.toml" || b.toast.Alarm {
		t.Fatal(b.toast)
	}
	m.Safety.Reason = "missed present burst: 3"
	b.observe(m, false, false, now.Add(6*time.Second))
	if !b.toast.Alarm || !strings.Contains(b.toast.Text, "missed present burst") {
		t.Fatal(b.toast)
	}
	b.tick(m, now.Add(6*time.Second))
	b.tick(m, now.Add(9*time.Second))
	if b.toast.Text != "" || sink.images[len(sink.images)-1] != nil {
		t.Fatal("expired toast left the interface visible")
	}
	n := len(sink.images)
	b.tick(m, now.Add(10*time.Second))
	if len(sink.images) != n {
		t.Fatal("hidden notice kept uploading")
	}
	m.Safety.Reason = "beam off"
	b.observe(m, true, false, now.Add(10*time.Second))
	b.observe(m, false, true, now.Add(11*time.Second))
	if b.toast.Text != "" {
		t.Fatal("manual beam-off treated as an alarm", b.toast)
	}
}

func TestPlaybackToastPlaylistMoveAndSaveFailure(t *testing.T) {
	b, m, _, _, _, _ := barFixture(t)
	// Consecutive entries can name the same file.
	b.playlist = &Playlist{list: &playlist.List{Entries: make([]playlist.Entry, 2)}}
	now := time.Now()
	b.observe(m, false, false, now)
	if b.toast.Text != "now playing · film" {
		t.Fatal("first playable entry", b.toast)
	}
	b.expireToast(now.Add(toastDuration))
	b.playlist.record.Index++
	b.observe(m, false, false, now.Add(4*time.Second))
	if b.toast.Text != "now playing · film" {
		t.Fatal("next entry with the same path", b.toast)
	}
	m.tune.say(now.Add(5*time.Second), "SAVE FAILED")
	b.observe(m, false, false, now.Add(5*time.Second))
	if b.toast.Text != "save failed" || !b.toast.Alarm {
		t.Fatal(b.toast)
	}
}

func TestPlaybackToastClearsWhenDesktopTakesInputDuringExpiry(t *testing.T) {
	b, m, sink, _, _, _ := barFixture(t)
	b.owner.pointer = &panelWindow{}
	now := time.Now()
	b.notice("saved", false, now)
	b.tick(m, now)
	b.expireToast(now.Add(toastDuration))
	b.owner.poll(m, &present.Events{}, true, now.Add(toastDuration))
	if len(sink.images) != 2 || sink.images[1] != nil || b.dirty {
		t.Fatal("desktop connection left an expired toast on the screen")
	}
}

func TestPlaybackToastSubtitleTop(t *testing.T) {
	parts := make([]float32, 24)
	parts[5], parts[17] = 100, 20
	sp := pictureSetup{Rect: signal.Rect{Top: 12, Pitch: 4}, Window: signal.Window{Top: 30}}
	if top := subtitleTop(sp, parts); top != 59 {
		t.Fatal("plain subtitle top", top)
	}
	sp.Scanlines = true
	if top := subtitleTop(sp, parts); top != 200 {
		t.Fatal("scanline subtitle top", top)
	}
	if top := subtitleTop(sp, nil); top != -1 {
		t.Fatal("empty subtitle top", top)
	}
}
