package player

import (
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

	"beamplay/internal/media"
	"beamplay/internal/panel"
	"beamplay/internal/present"
)

func barFixture(t *testing.T) (*playbackUI, *Model, *panelSink, *switchAudio, *fakeTracks, *PlanInfo) {
	p, m, sink, _ := panelFixture(t)
	m.Config.TubeLines = 480
	m.Config.NominalHz = 240
	m.Config.Deband = false
	m.Config.Deflicker = 0
	m.MediaReady, m.TimingReady, m.BeamAllowed, m.Safety.Beam = true, true, true, true
	m.MediaPTS = 65
	m.Volume = .75
	audio := &switchAudio{}
	tracks := &fakeTracks{shown: 1, tracks: &MediaTracks{
		Video:     media.Metadata{Width: 720, Height: 480, Codec: "mpeg2video", BitDepth: 8, DecodeReason: "Software decoding selected", Color: media.Color{Transfer: "bt709"}},
		Audio:     []media.AudioStream{{Index: 0, Language: "jpn", Title: "Stereo", Layout: "stereo"}, {Index: 1, Language: "eng"}},
		Subtitles: []media.SubtitleStream{{Index: 0, Language: "eng", Title: "Signs", Text: true}, {Index: 1, Language: "eng", Title: "Dialogue", Text: true}, {Index: 2, Language: "fra", Text: true}},
		Chapters:  []media.Chapter{{Start: 0, End: 60, Title: "Harbour"}, {Start: 60, End: 120, Title: "The crossing"}},
	}}
	plan := &PlanInfo{Source: "24000/1001", FPH: "5/2", CRTHz: 96, Flashes: 4, Speed: 1, Decode: "software"}
	p.looks.src = fakeControlSource{audio}
	p.looks.tracks = tracks
	p.looks.plan = func() *PlanInfo { return plan }
	b := &playbackUI{owner: p, lastAt: image.Pt(-1, -1)}
	p.bar = b
	t.Cleanup(func() {
		if b.kit != nil {
			b.kit.Close()
		}
	})
	return b, m, sink, audio, tracks, plan
}

func TestPlaybackBarRestAndInformation(t *testing.T) {
	b, m, _, _, mt, _ := barFixture(t)
	now := time.Date(2026, 11, 25, 21, 12, 45, 0, time.UTC)
	v, info := b.readout(m, now, true)
	if v.Title != "film" || v.Elapsed != "1:05" || v.Total != "2:00" || v.Chapter != "The crossing" || v.Timing != "23.976 fps → 96 Hz · 480p" || v.VolumePercent != 75 || v.Audio != "Japanese 1/2" || v.Subtitles != "English · Dialogue 2/3" || v.Misses != 0 || v.Shader != "My config" {
		t.Fatalf("resting bar %+v", v)
	}
	if v.Tune || v.Muted || v.Paused || v.Offset+v.Playlist+v.BeamOff+v.Fixes+v.Speed+v.Decoder+v.Fraction+v.Sweeps != "" || len(v.Chapters) != 2 {
		t.Fatalf("unexpected resting details %+v", v)
	}
	wants := map[string]string{"File": "/clips/film.mkv", "Pictures": "23.976 per second · played at 1×", "Beam sweeps": "96 per second · 4 for each picture · 5/2 refreshes each", "Panel refresh": "240.000 Hz expected · not measured yet", "Size": "720 × 480 · drawn with 480 tube lines", "Format": "mpeg2video · 8 bits · SDR, bt709", "Decoder": "software · Software decoding selected", "Audio channels": "stereo", "Ends at": "21:13", "Audio track": "Japanese · Stereo 1/2", "Subtitles": "English · Dialogue 2/3", "Missed refreshes": "None", "Audio offset": "+0 ms", "Look": "From config.toml"}
	for _, d := range info {
		if want, ok := wants[d.Name]; ok {
			if d.Value != want {
				t.Errorf("%s = %q, want %q", d.Name, d.Value, want)
			}
			delete(wants, d.Name)
		}
	}
	if len(wants) != 0 {
		t.Fatalf("missing info %v", wants)
	}
	mt.tracks.Audio = mt.tracks.Audio[:1]
	mt.tracks.Subtitles = nil
	mt.tracks.Chapters = nil
	v, _ = b.readout(m, now, false)
	if v.Audio != "Japanese" || v.Subtitles != "Off" || v.Chapter != "" {
		t.Fatal(v)
	}
}

func TestPlaybackBarExceptions(t *testing.T) {
	b, m, _, a, _, plan := barFixture(t)
	now := time.Now()
	b.key(m, present.KeyEvent{Key: ';'}, now)
	a.offset = .04
	m.Config.Deband = true
	m.Config.Deflicker = .3
	b.owner.looks.debandError = func() string { return "could not compile" }
	m.missed = 3
	m.Safety.Beam = false
	m.Safety.Reason = "missed presents"
	m.Muted = true
	plan.Speed = .98
	plan.Decode = "vulkan"
	plan.Source = "47/2"
	plan.FPH = "8/3"
	v, _ := b.readout(m, now, false)
	if !v.Tune || v.Offset != "+40 ms" || !v.OffsetChanged || v.Fixes != "db! df" || !v.FixProblem || v.Speed != "0.98×" || v.Decoder != "vulkan" || v.Fraction != "47/2" || v.Sweeps != "8/3 fph" || v.Misses != 3 || !v.Muted || v.BeamOff != "missed presents" {
		t.Fatalf("exception display %+v", v)
	}
	v, _ = b.readout(m, now.Add(2*time.Second), false)
	if v.OffsetChanged || v.Offset != "+40 ms" {
		t.Fatal("offset linger", v)
	}
	plan.Source = "24000/1001"
	v, _ = b.readout(m, now, false)
	if v.Fraction != "" || v.Sweeps == "" {
		t.Fatal("one unusual ratio", v)
	}
}

func TestPlaybackBarInputAndTimeout(t *testing.T) {
	b, m, sink, a, tr, _ := barFixture(t)
	p := b.owner
	w := &panelWindow{}
	p.pointer = w
	now := time.Now()
	poll := func(d time.Duration, keys ...int32) present.Events {
		now = now.Add(d)
		e := present.Events{Keys: keyEvents(keys...)}
		p.poll(m, &e, false, now)
		return e
	}
	poll(0)
	for range 240 {
		poll(time.Millisecond)
	}
	if len(sink.images) != 0 || b.kit != nil {
		t.Fatal("hidden work")
	}
	w.push(present.InputEvent{Kind: present.InputMove, X: 100, Y: 100})
	poll(0)
	if !b.visible || len(sink.images) != 1 || sink.images[0] == nil {
		t.Fatal("motion failed to show bar")
	}
	poll(3 * time.Second)
	if b.visible || sink.images[len(sink.images)-1] != nil {
		t.Fatal("idle bar remained uploaded")
	}
	m.Safety.Paused = true
	poll(time.Second)
	n := len(sink.images)
	poll(time.Minute)
	if !b.visible || len(sink.images) != n {
		t.Fatal("paused bar disappeared or repeatedly uploaded")
	}
	// The window's logical coordinates are half of the output pixels.
	r := panel.BarRect(sink.PanelSize())
	at := image.Pt(r.Min.X+r.Dx()/4, r.Min.Y+1)
	w.push(present.InputEvent{Kind: present.InputMove, X: float32(at.X) / 2, Y: float32(at.Y) / 2})
	poll(time.Second)
	if !strings.Contains(b.state.SeekTip, "Harbour") {
		t.Fatal(b.state)
	}
	w.push(present.InputEvent{Kind: present.InputDown, Button: 1, X: float32(at.X) / 2, Y: float32(at.Y) / 2})
	poll(time.Second)
	if m.SeekSeconds < 29 || m.SeekSeconds > 31 {
		t.Fatal("seek", m.SeekSeconds)
	}
	b.state.Focus = "audio"
	e := poll(time.Second, '\r')
	if len(e.Keys) != 0 || !reflect.DeepEqual(a.switched, []int{1}) {
		t.Fatal("audio action", e.Keys, a.switched)
	}
	b.state.Focus = "subtitles"
	poll(time.Second, '\r')
	if !reflect.DeepEqual(tr.request, []int{2}) {
		t.Fatal("subtitle action", tr.request)
	}
	b.state.Focus = "clock"
	for i := 1; i <= 3; i++ {
		poll(time.Second, '\r')
		if b.clockMode != i%3 {
			t.Fatal("clock cycle")
		}
	}
	volume := image.Pt(r.Max.X-8, r.Max.Y-5)
	w.push(present.InputEvent{Kind: present.InputWheel, DY: 1, X: float32(volume.X) / 2, Y: float32(volume.Y) / 2})
	poll(time.Second)
	if m.Volume != .8 {
		t.Fatal("wheel", m.Volume)
	}
	e = poll(time.Second, 'b', 'i', ' ')
	if len(e.Keys) != 3 {
		t.Fatal("existing keys swallowed", e.Keys)
	}
	poll(time.Second, '/')
	if b.page != "info" || len(b.lastSheet.Rows) < 18 {
		t.Fatal("missing information")
	}
	poll(time.Second, present.KeyEscape)
	if b.page != "" {
		t.Fatal("escape did not close information")
	}
	b.state.Focus = "settings"
	poll(time.Second, '\r')
	if p.form == nil || b.visible {
		t.Fatal("settings did not take ownership")
	}
	poll(time.Second, present.KeyEscape)
	if p.form != nil {
		t.Fatal("settings did not close")
	}
	e = poll(time.Second, present.KeyEscape)
	if keyBindings(&e).keys&1 == 0 {
		t.Fatal("escape no longer leaves")
	}
}

func TestPlaybackBarPlaylist(t *testing.T) {
	b, m, _, _, _, _ := barFixture(t)
	now := time.Now()
	list := testPlaylist(t, "one.mkv", "two.mkv")
	list.list.Entries[0].Watched = true
	list.list.Entries[1].Duration, list.list.Entries[1].Position = 1447, 701
	list.cursor(1, 701, false)
	b.playlist = list
	v, _ := b.readout(m, now, false)
	if v.Playlist != "2/2" {
		t.Fatal(v.Playlist)
	}
	b.size = image.Pt(3840, 2160)
	b.key(m, present.KeyEvent{Key: 'c'}, now)
	s := b.sheet(m, nil)
	if s.Selected != 1 || s.Current != 1 || !strings.Contains(s.Rows[0], "✓") || !strings.Contains(s.Rows[1], "11:41 / 24:07") {
		t.Fatal(s)
	}
	b.key(m, present.KeyEvent{Key: present.KeyUp}, now)
	b.key(m, present.KeyEvent{Key: '\r'}, now)
	checkJump := func(index, dir int) {
		t.Helper()
		select {
		case j := <-list.jumps:
			if j.index != index || j.direction != dir || b.page != "" {
				t.Fatalf("jump %+v page %q", j, b.page)
			}
		default:
			t.Fatal("no jump")
		}
	}
	checkJump(0, 1)
	// Click the first row, then use both transport buttons with the film well underway.
	b.owner.pointer = &panelWindow{}
	b.size = b.owner.output.PanelSize()
	b.toggle("list", m)
	b.lastSheet = b.sheet(m, nil)
	r, row, _ := panel.SheetRect(b.size, 2)
	b.pointer(m, present.InputEvent{Kind: present.InputDown, Button: 1, X: float32(r.Min.X+4) / 2, Y: float32(r.Min.Y+row+2) / 2}, now)
	checkJump(0, 1)
	b.activate(m, "prev", now)
	checkJump(0, -1)
	list.cursor(0, 0, false)
	b.activate(m, "next", now)
	checkJump(1, 1)
	for _, k := range []int32{'n', 'p', ';'} {
		if b.key(m, present.KeyEvent{Key: k}, now) {
			t.Fatalf("bar consumed playlist key %q", k)
		}
	}
	b.playlist = nil
	b.toggle("list", m)
	b.jump(m, 0, now)
	if m.SeekGeneration != 1 || m.SeekSeconds != 0 {
		t.Fatal("single-file restart")
	}
}

func TestPlaybackBarSheetAndLongNames(t *testing.T) {
	b, m, _, _, mt, _ := barFixture(t)
	mt.tracks.Audio[0].Title = strings.Repeat("Long track name ", 16)
	b.owner.pointer = &panelWindow{}
	now := time.Now()
	m.Safety.Paused = true
	b.state.Focus = "audio"
	b.tick(m, now)
	b.tick(m, now.Add(2*time.Second))
	if b.state.HintOffset == 0 || !strings.Contains(b.hint, mt.tracks.Audio[0].Title) {
		t.Fatal("focused long name did not advance across the title slot")
	}
	b.key(m, present.KeyEvent{Key: '.'}, now)
	if b.page != "shaders" {
		t.Fatal("shader picker unavailable")
	}
	e := present.Events{Escape: true}
	b.owner.poll(m, &e, false, now)
	if e.Escape || b.page != "" {
		t.Fatal("escape did not close picker")
	}
	m.Config.TubeLines = 0
	v, _ := b.readout(m, now, false)
	if !strings.HasSuffix(v.Timing, "480p") {
		t.Fatal("missing source-height tube", v.Timing)
	}
}

func TestDirectPointerMovesWithoutUploadingBar(t *testing.T) {
	b, m, sink, _, _, _ := barFixture(t)
	p := b.owner
	win := &panelWindow{}
	p.direct, p.pointer = true, win
	now := time.Now()
	poll := func(keys ...int32) {
		p.poll(m, &present.Events{Keys: keyEvents(keys...)}, false, now)
		now = now.Add(120 * time.Millisecond)
	}
	move := func(x, y float32) {
		win.push(present.InputEvent{Kind: present.InputMove, X: x, Y: y})
		poll()
		if sink.at != image.Pt(int(x*2), int(y*2)) || sink.scale != 1 {
			t.Fatalf("pointer %v scale %d", sink.at, sink.scale)
		}
	}
	poll() // Enable the console input queue before the first motion.
	move(16, 18)
	if len(sink.images) != 1 || sink.images[0].Bounds().Dy() >= sink.PanelSize().Y/4 {
		t.Fatal("cursor enlarged the bar texture")
	}
	move(600, 23)
	if len(sink.images) != 1 {
		t.Fatal("motion across picture uploaded bar")
	}
	poll('v')
	move(1, 1)
	if p.form == nil || !p.form.ExternalCursor {
		t.Fatal("lost full-screen cursor in settings")
	}
	poll(present.KeyEscape)
	if sink.images[len(sink.images)-1] != nil {
		t.Fatal("settings and cursor remained visible")
	}
	move(0, 0)
	now = now.Add(4 * time.Second)
	poll()
	if b.visible || sink.images[len(sink.images)-1] != nil {
		t.Fatal("bar and cursor remained visible")
	}
}

func TestPlaybackBarYieldsToLibraryWindow(t *testing.T) {
	b, m, sink, _, _, _ := barFixture(t)
	p := b.owner
	p.pointer = &panelWindow{}
	now := time.Now()
	p.poll(m, &present.Events{Keys: keyEvents('c')}, false, now)
	if !b.visible || b.page != "list" {
		t.Fatal("standalone drawer did not open")
	}
	keys := present.Events{Keys: keyEvents('c')}
	p.poll(m, &keys, true, now.Add(time.Second))
	if b.visible || sink.images[len(sink.images)-1] != nil || len(keys.Keys) != 1 {
		t.Fatal("library did not regain its controls")
	}
	count := len(sink.images)
	p.poll(m, &keys, true, now.Add(2*time.Second))
	if count != len(sink.images) {
		t.Fatal("library window received a second overlay")
	}
}
