package player

import (
	"image"
	"strconv"
	"time"

	"beamplay/internal/panel"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"beamplay/internal/subs"
)

const playbackMenuKey = '\x60' // backtick

type playbackMenuRow struct {
	panel.MenuRow
	id    string
	track int
}

type playbackMenu struct {
	anchor          image.Point
	page            string
	first, selected int
}

func (b *playbackUI) openMenu(at image.Point, now time.Time) {
	b.menu = &playbackMenu{anchor: at}
	b.state.Hover = ""
	b.wake(now)
	b.dirty = true
}

func (b *playbackUI) closeMenu(now time.Time) {
	b.menu = nil
	b.wake(now)
	b.dirty = true
}

func (b *playbackUI) menuRows(m *Model) []playbackMenuRow {
	var env controlEnv
	l := b.owner.looks
	l.fill(&env)
	var audio, subtitles []barTrack
	if l.tracks != nil {
		audio, subtitles = availableTracks(l.tracks.MediaTracks())
	}
	page := b.menu.page
	if page == "" {
		beam := "turn beam on"
		if m.Safety.Beam {
			beam = "turn beam off"
		}
		prev, next := true, l.connected()
		prevLabel := "previous"
		if b.playlist == nil && !l.connected() {
			prevLabel = "restart file"
		}
		if b.playlist != nil {
			i, n := b.playlist.indexAndCount()
			prev, next = i > 0, i+1 < n
		}
		return []playbackMenuRow{
			{id: "audio", MenuRow: panel.MenuRow{Label: "audio track", Submenu: true, Disabled: len(audio) == 0 || env.audio == nil}},
			{id: "subtitles", MenuRow: panel.MenuRow{Label: "subtitle track", Submenu: true, Disabled: l.tracks == nil}},
			{id: "look", MenuRow: panel.MenuRow{Label: "look", Submenu: true}},
			{id: "source", MenuRow: panel.MenuRow{Label: "source fixes", Submenu: true}},
			{id: "beam", MenuRow: panel.MenuRow{Label: beam}},
			{id: "prev", MenuRow: panel.MenuRow{Label: prevLabel, Disabled: !prev}},
			{id: "next", MenuRow: panel.MenuRow{Label: "next", Disabled: !next}},
			{MenuRow: panel.MenuRow{Label: "close"}},
		}
	}
	var rows []playbackMenuRow
	switch page {
	case "audio", "subtitles":
		var current int
		tracks := audio
		if page == "audio" {
			current = -1
			if env.audio != nil {
				current = env.audio.Status().Track
			}
		} else {
			tracks = subtitles
			current = l.tracks.SubtitleTrack()
			rows = append(rows, playbackMenuRow{
				MenuRow: panel.MenuRow{Label: "off", Active: current == -1},
				track:   -1,
			})
		}
		for _, t := range tracks {
			_, label := trackText(tracks, t.index)
			rows = append(rows, playbackMenuRow{
				MenuRow: panel.MenuRow{Label: label, Active: current == t.index},
				track:   t.index,
			})
		}
	case "look":
		for _, sh := range b.shaders {
			rows = append(rows, playbackMenuRow{
				MenuRow: panel.MenuRow{Label: sh.title, Active: m.lookPath == sh.path},
				id:      sh.path,
			})
		}
	case "source":
		cfg := m.lookConfig()
		rows = append(rows,
			playbackMenuRow{id: "deband", MenuRow: panel.MenuRow{Label: "deband", Active: cfg.Deband}},
			playbackMenuRow{id: "deflicker", MenuRow: panel.MenuRow{Label: "deflicker", Active: cfg.Deflicker > 0}})
	}
	return append(rows, playbackMenuRow{id: "back", MenuRow: panel.MenuRow{Label: "back"}})
}

func (b *playbackUI) setSource(m *Model, key, value string, now time.Time) {
	l := b.owner.looks
	if l.look != nil {
		b.notice("source fixes · waiting for the current change", true, now)
		return
	}
	req := control.Request{Cmd: "source"}
	switch key {
	case "deband":
		req.Deband = []byte(value)
	case "deflicker":
		req.Deflicker = []byte(value)
	}
	if err := l.sourceCommand(m, &req, m.MediaReady); err != nil {
		b.notice("source fixes · "+err.Error(), true, now)
	} else if pending := l.look; pending != nil {
		pending.onDone = func(err error) {
			if err != nil {
				b.notice("source fixes · "+err.Error(), true, time.Now())
			}
		}
	}
}

func (b *playbackUI) selectTrack(m *Model, kind string, index int, now time.Time) {
	raw := strconv.Itoa(index)
	switch index {
	case -1:
		raw = "null"
	case subs.SidecarTrack:
		raw = `"sidecar"`
	}
	cmd := "audio_track"
	if kind == "subtitles" {
		cmd = "sub_track"
	}
	b.cmd(m, control.Request{Cmd: cmd, Index: []byte(raw)}, now)
}

func (b *playbackUI) menuActivate(rows []playbackMenuRow, index int, m *Model, now time.Time) {
	if index < 0 || index >= len(rows) || rows[index].Disabled {
		return
	}
	r := rows[index]
	switch {
	case r.Submenu || r.id == "back":
		b.menu.page = r.id
		if r.id == "back" {
			b.menu.page = ""
		}
		if r.id == "look" {
			b.shaders = shaderChoices(m.lookPath)
		}
		b.menu.first, b.menu.selected = 0, 0
		b.menu.move(b.menuRows(m), 1, -1)
	case b.menu.page == "source":
		if r.id == "deband" {
			b.setSource(m, r.id, strconv.FormatBool(!r.Active), now)
		} else {
			level := 0.
			if !r.Active {
				level = b.deflickerLevel
				if level == 0 {
					level = .8 // the desktop Source menu’s Normal strength
				}
			}
			b.setSource(m, r.id, strconv.FormatFloat(level, 'g', -1, 64), now)
		}
	default:
		page := b.menu.page
		b.closeMenu(now)
		switch {
		case page == "audio" || page == "subtitles":
			b.selectTrack(m, page, r.track, now)
		case page == "look":
			b.applyShader(m, r.id, now)
		case r.id == "beam":
			b.cmd(m, control.Request{Cmd: "beam"}, now)
		case r.id == "prev" || r.id == "next":
			if l := b.owner.looks; b.playlist == nil && l.connected() {
				direction := 1
				if r.id == "prev" {
					direction = -1
				}
				l.cur.send(control.Line(control.PlaylistStep{Ev: "playlist_step", Direction: direction}))
			} else {
				b.activate(m, r.id, now)
			}
		}
	}
	b.dirty = true
}

func (s *playbackMenu) move(rows []playbackMenuRow, step, from int) {
	for range rows {
		from = (from + step + len(rows)) % len(rows)
		if !rows[from].Disabled {
			s.selected = from
			return
		}
	}
}

func (s *playbackMenu) layout(size image.Point, count int) (image.Rectangle, int) {
	rect, row, visible := panel.MenuRect(size, s.anchor, count)
	s.first = min(s.first, s.selected)
	s.first = max(0, min(max(s.first, s.selected-visible+1), count-visible))
	return rect, row
}

func (b *playbackUI) menuKey(m *Model, key present.KeyEvent, now time.Time) bool {
	if key.Key == playbackMenuKey && key.Mods == 0 {
		if !key.Repeat {
			if b.menu != nil {
				b.closeMenu(now)
			} else {
				at := b.lastAt
				if !at.In(image.Rectangle{Max: b.size}) {
					at = b.size.Div(2)
				}
				b.openMenu(at, now)
				b.menu.move(b.menuRows(m), 1, -1)
			}
		}
		return true
	}
	if b.menu == nil {
		return false
	}
	if key.Mods != 0 {
		return true
	}
	rows := b.menuRows(m)
	b.menu.selected = min(b.menu.selected, len(rows)-1)
	switch key.Key {
	case present.KeyEscape:
		if !key.Repeat {
			b.closeMenu(now)
		}
	case present.KeyLeft:
		if b.menu.page != "" {
			b.menuActivate(rows, len(rows)-1, m, now)
		}
	case present.KeyUp:
		b.menu.move(rows, -1, b.menu.selected)
	case present.KeyDown:
		b.menu.move(rows, 1, b.menu.selected)
	case '\r', present.KeyRight:
		if !key.Repeat && (key.Key == '\r' || rows[b.menu.selected].Submenu) {
			b.menuActivate(rows, b.menu.selected, m, now)
		}
	}
	b.dirty = true
	return true
}

func (b *playbackUI) menuPointer(m *Model, ev present.InputEvent, at image.Point, now time.Time) bool {
	if ev.Kind == present.InputDown && ev.Button == 3 {
		b.openMenu(at, now)
		b.menu.move(b.menuRows(m), 1, -1)
		return true
	}
	if b.menu == nil {
		return false
	}
	rows := b.menuRows(m)
	rect, row := b.menu.layout(b.size, len(rows))
	if !at.In(rect) {
		if ev.Kind == present.InputDown {
			b.closeMenu(now)
		}
		return true
	}
	index := b.menu.first + (at.Y-rect.Min.Y)/row
	switch {
	case ev.Kind == present.InputDown && ev.Button == 1:
		b.menuActivate(rows, index, m, now)
	case ev.Kind == present.InputMove && !rows[index].Disabled && b.menu.selected != index:
		b.menu.selected = index
		b.dirty = true
	case ev.Kind == present.InputWheel && ev.DY != 0:
		step := 1
		if ev.DY > 0 {
			step = -1
		}
		b.menu.move(rows, step, b.menu.selected)
		b.dirty = true
	}
	return true
}
