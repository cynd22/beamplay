package player

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"reflect"
	"strings"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/panel"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
)

// Owned by the input thread. No playback bar code runs on the refresh thread.
type playbackUI struct {
	hint                                  string
	hintSince                             time.Time
	canvas, atlas                         *image.RGBA
	menu                                  *playbackMenu
	toast                                 panel.Toast
	toastUntil                            time.Time
	observed                              playbackNoticeState
	deflickerLevel                        float64
	playlistStarted                       bool
	beamInput                             bool
	shaders                               []barShader
	shaderPath, shaderName                string
	tuning                                bool
	owner                                 *nativePanel
	playlist                              *Playlist
	kit                                   *panel.PlaybackBar
	size                                  image.Point
	state                                 panel.BarState
	until, nextPaint, offsetUntil         time.Time
	visible, dirty, wasPaused, forwarding bool
	lastOffset                            float64
	lastView                              panel.BarReadout
	clockMode, first, selected            int
	page                                  string
	lastSheet                             panel.Sheet
	lastMenuRows                          []panel.MenuRow
	lastAt                                image.Point
	cursorLocated                         bool
}

func (b *playbackUI) wake(now time.Time) {
	b.until = now.Add(3 * time.Second)
	if !b.visible {
		b.visible, b.dirty = true, true
		if b.owner.direct && !b.cursorLocated && b.size.X > 0 {
			b.lastAt, b.cursorLocated = b.size.Div(2), true
		}
		if p := b.owner.pointer; p != nil {
			p.SetCursorVisible(true)
		}
	}
}
func (b *playbackUI) hide() {
	if b.visible || b.dirty || b.toast.Text != "" {
		_ = b.owner.output.SetPanel(nil)
		b.visible, b.dirty = false, false
		if p := b.owner.pointer; p != nil {
			p.SetCursorVisible(p.DefaultCursorVisible())
		}
	}
	b.resetBar()
	b.toast = panel.Toast{}
	b.observed = playbackNoticeState{}
}

func (b *playbackUI) resetBar() {
	b.state = panel.BarState{}
	b.hint = ""
	b.page = ""
	b.lastView = panel.BarReadout{}
	b.lastSheet = panel.Sheet{}
	b.lastMenuRows = nil
	b.menu = nil
	b.canvas, b.atlas = nil, nil
}

func (b *playbackUI) toggle(page string, m *Model) {
	if b.page == page {
		b.page = ""
	} else {
		b.page = page
		if page == "shaders" {
			b.shaders = shaderChoices(m.lookPath)
		}
		b.first, b.selected = 0, 0
		if page == "list" {
			_, b.selected = b.entries(m)
		}
	}
	b.dirty = true
}
func (b *playbackUI) cmd(m *Model, req control.Request, now time.Time) {
	env := controlEnv{now: now, started: true}
	b.owner.looks.fill(&env)
	_, err := m.controlCommand(&req, &env)
	b.beamInput = b.beamInput || env.beam
	if l := b.owner.looks; env.beam && l.connected() {
		// Before the next status, which alone would look like a drop.
		l.cur.send(control.Line(control.BeamChoice{Ev: "beam_choice", On: m.Safety.Beam}))
	}
	if err != nil {
		m.Message = err.Error()
		b.notice(err.Error(), true, now)
	}
	b.dirty = true
}

func (b *playbackUI) seek(m *Model, f float64, now time.Time) {
	if s := b.owner.looks.src; s != nil && s.MediaDuration() > 0 {
		to := f * s.MediaDuration()
		b.cmd(m, control.Request{Cmd: "seek", To: &to}, now)
	}
}
func (b *playbackUI) openSettings(m *Model, now time.Time) {
	if err := b.owner.open(); err != nil {
		m.Message = err.Error()
		b.notice(err.Error(), true, now)
		return
	}
	b.visible, b.dirty = false, true
	b.resetBar()
}

func (b *playbackUI) jump(m *Model, index int, now time.Time) {
	if b.playlist == nil {
		if index != 0 {
			return
		}
		b.seek(m, 0, now)
	} else if !b.playlist.Jump(index) {
		m.Message = "Playlist change is already pending"
		return
	}
	b.page = ""
	b.dirty = true
}
func (b *playbackUI) activate(m *Model, id string, now time.Time) {
	switch id {
	case "prev", "next":
		if b.playlist != nil {
			i, count := b.playlist.indexAndCount()
			dir := 1
			if id == "prev" {
				dir = -1
			}
			if target := i + dir; target >= 0 && target < count && b.playlist.queueJump(target, dir) {
				b.page = ""
			}
		} else if id == "prev" {
			b.seek(m, 0, now)
		}
	case "list":
		b.toggle("list", m)
	case "clock":
		b.clockMode = (b.clockMode + 1) % 3
	case "play":
		if strings.HasPrefix(m.Message, "END OF FILE") {
			b.seek(m, 0, now)
			m.Safety.Paused = false
		} else {
			b.cmd(m, control.Request{Cmd: "pause"}, now)
		}
	case "volume":
		b.cmd(m, control.Request{Cmd: "mute"}, now)
	case "shader":
		b.toggle("shaders", m)
	case "settings":
		b.openSettings(m, now)
	case "audio", "subtitles":
		l := b.owner.looks
		if l.tracks == nil {
			return
		}
		a, s := availableTracks(l.tracks.MediaTracks())
		list := a
		cur := -1
		if id == "audio" {
			if l.src != nil && l.src.ControlAudio() != nil {
				cur = l.src.ControlAudio().Status().Track
			}
		} else {
			list = append(s, barTrack{index: -1})
			cur = l.tracks.SubtitleTrack()
		}
		if len(list) == 0 {
			return
		}
		idx := 0
		for i, t := range list {
			if t.index == cur {
				idx = (i + 1) % len(list)
				break
			}
		}
		b.selectTrack(m, id, list[idx].index, now)
	}
	b.dirty = true
}
func (b *playbackUI) key(m *Model, key present.KeyEvent, now time.Time) bool {
	if b.menuKey(m, key, now) {
		return true
	}
	b.wake(now)
	if key.Key == ';' && key.Mods == 0 && b.playlist == nil {
		if !key.Repeat {
			b.tuning = !b.tuning
			b.dirty = true
		}
		return true
	}
	if key.Mods != 0 && key.Mods != present.ModShift {
		return false
	}
	if key.Key == 'v' && key.Mods == 0 {
		if !key.Repeat {
			b.openSettings(m, now)
		}
		return true
	}
	if key.Key == '/' || key.Key == present.KeyF1 || key.Key == 'c' || (key.Key == '.' && !b.owner.looks.connected()) {
		if !key.Repeat {
			if key.Key == 'c' {
				b.toggle("list", m)
			} else if key.Key == '.' {
				b.toggle("shaders", m)
			} else {
				b.toggle("info", m)
			}
		}
		return true
	}
	if b.page != "" {
		switch key.Key {
		case present.KeyEscape:
			b.page = ""
			b.dirty = true
			return true
		case present.KeyUp, present.KeyDown:
			d := 1
			if key.Key == present.KeyUp {
				d = -1
			}
			if b.page == "shaders" {
				b.selected = min(max(0, b.selected+d), max(0, len(b.shaders)-1))
			} else if b.page == "list" {
				list, _ := b.entries(m)
				b.selected = min(max(0, b.selected+d), max(0, len(list)-1))
			} else {
				b.first = max(0, b.first+d)
			}
			b.dirty = true
			return true
		case '\r':
			if b.page == "shaders" && !key.Repeat {
				b.selectShader(m, b.selected)
			} else if b.page == "list" && !key.Repeat {
				b.jump(m, b.selected, now)
			}
			return true
		}
	}
	switch key.Key {
	case '\t':
		d := 1
		if key.Mods == present.ModShift {
			d = -1
		}
		b.state.Focus = panel.NextBarFocus(b.state.Focus, d, b.size.X)
		b.state.Hover = ""
		b.dirty = true
		return true
	case '\r':
		if b.state.Focus != "" && b.state.Focus != "seek" {
			if !key.Repeat {
				b.activate(m, b.state.Focus, now)
			}
			return true
		}
	case 'n':
		if b.playlist != nil || b.owner.looks.connected() {
			return false
		}
		if !key.Repeat {
			if key.Mods == present.ModShift {
				b.activate(m, "prev", now)
			} else {
				b.activate(m, "next", now)
			}
		}
		return true
	case 'm':
		if !key.Repeat {
			b.activate(m, "volume", now)
		}
		return true
	case present.KeyUp, present.KeyDown:
		delta := .05
		if key.Key == present.KeyDown {
			delta = -delta
		}
		m.Volume = config.ClampVolume(m.Volume + delta)
		b.dirty = true
		return true
	}
	return false
}

func (b *playbackUI) pointer(m *Model, ev present.InputEvent, now time.Time) {
	if ev.Kind == present.InputKey {
		return
	}
	logical := b.owner.pointer.LogicalSize()
	if logical.X <= 0 || logical.Y <= 0 {
		return
	}
	at := image.Pt(int(float64(ev.X)*float64(b.size.X)/float64(logical.X)), int(float64(ev.Y)*float64(b.size.Y)/float64(logical.Y)))
	b.lastAt, b.cursorLocated = at, true
	if ev.Kind == present.InputLeave {
		b.state.Hover = ""
		b.lastAt = image.Pt(-1, -1)
		b.dirty = true
		return
	}
	if b.menuPointer(m, ev, at, now) {
		return
	}
	b.wake(now)
	if b.page != "" {
		r, row, _ := panel.SheetRect(b.size, len(b.lastSheet.Rows))
		if at.In(r) {
			if ev.Kind == present.InputWheel {
				step := 0
				if ev.DY > 0 {
					step = -1
				} else if ev.DY < 0 {
					step = 1
				}
				if b.page == "list" || b.page == "shaders" {
					b.selected = max(0, min(len(b.lastSheet.Rows)-1, b.selected+step))
				} else {
					b.first = max(0, b.first+step)
				}
			}
			if ev.Kind == present.InputDown && ev.Button == 1 && (b.page == "list" || b.page == "shaders") && at.Y >= r.Min.Y+row {
				index := b.first + (at.Y-r.Min.Y)/row - 1
				if b.page == "shaders" {
					b.selectShader(m, index)
				} else {
					b.jump(m, index, now)
				}
			}
			b.dirty = b.dirty || b.state.Hover != "" || ev.Kind != present.InputMove
			b.state.Hover = ""
			return
		}
	}
	id, f := panel.BarHit(b.size, at)
	oldState := b.state
	b.state.Hover = id
	if id == "seek" && b.owner.looks.src != nil {
		b.state.SeekFraction = f
		pos := b.owner.looks.src.MediaDuration() * f
		b.state.SeekTip = barTime(pos)
		if tracks := b.owner.looks.tracks; tracks != nil {
			if mt := tracks.MediaTracks(); mt != nil {
				if name := chapterAt(mt.Chapters, pos); name != "" {
					b.state.SeekTip += " · " + name
				}
			}
		}
	}
	b.dirty = b.dirty || oldState != b.state
	switch ev.Kind {
	case present.InputDown:
		if ev.Button == 1 {
			if id == "seek" {
				b.seek(m, f, now)
			} else {
				b.activate(m, id, now)
			}
		}
	case present.InputWheel:
		if id == "volume" && ev.DY != 0 {
			m.Volume = config.ClampVolume(m.Volume + .05*math.Copysign(1, float64(ev.DY)))
		}
	}
}

func (b *playbackUI) sheet(m *Model, d []control.Detail) panel.Sheet {
	s := panel.Sheet{First: b.first, Selected: -1, Current: -1}
	switch b.page {
	case "shaders":
		s.Title = "Shader"
		s.Selected = b.selected
		for i, sh := range b.shaders {
			if sh.path == m.lookPath {
				s.Current = i
			}
			s.Rows = append(s.Rows, sh.title)
		}
		if len(s.Rows) == 0 {
			s.Rows = []string{"No installed shader files found"}
		}
	case "info":
		s.Title = "Details"
		section := ""
		for _, item := range d {
			if item.Section != section {
				if section != "" {
					s.Rows = append(s.Rows, "")
				}
				section = item.Section
				s.Rows = append(s.Rows, section)
			}
			s.Rows = append(s.Rows, b.kit.DetailLines(b.size, item.Name, item.Value)...)
		}
	case "list":
		s.Title = "Playlist"
		list, current := b.entries(m)
		s.Current = current
		b.selected = max(0, min(b.selected, len(list)-1))
		s.Selected = b.selected
		for i, e := range list {
			mark := " "
			if e.Watched {
				mark = "✓"
			}
			active := " "
			if i == current {
				active = "›"
			}
			dur := "—"
			if e.Duration > 0 {
				dur = barTime(e.Duration)
			}
			s.Rows = append(s.Rows, fmt.Sprintf("%s %s %d   %s / %s   %s", active, mark, i+1, barTime(e.Position), dur, fileTitle(e.Path)))
		}
	}
	_, _, count := panel.SheetRect(b.size, len(s.Rows))
	if b.page == "list" || b.page == "shaders" {
		b.first = min(b.first, b.selected)
		b.first = max(b.first, b.selected-count+1)
	}
	b.first = min(max(0, b.first), max(0, len(s.Rows)-count))
	s.First = b.first
	if b.page == "info" && len(s.Rows) > count {
		s.Title += "   ↑ ↓ for more"
	}
	return s
}

func (b *playbackUI) paint(m *Model, now time.Time) {
	if now.Before(b.nextPaint) {
		return
	}
	b.nextPaint = now.Add(100 * time.Millisecond)
	if !b.visible {
		if b.dirty {
			b.publish(m, nil, nil, image.Rectangle{})
		}
		return
	}
	if !b.ensureKit(m) {
		return
	}
	v, details := b.readout(m, now, b.page == "info")
	hint, overflow := b.kit.FocusHint(b.state, v)
	if hint != b.hint {
		b.hint, b.hintSince = hint, now
	}
	// Leave time to read the start of long names, then reveal the rest.
	offset := min(overflow, max(0, int((now.Sub(b.hintSince)-time.Second).Seconds()*90)))
	if b.state.HintOffset != offset {
		b.state.HintOffset, b.dirty = offset, true
	}
	var sheet panel.Sheet
	if b.page != "" {
		sheet = b.sheet(m, details)
	}
	var menuRect image.Rectangle
	var menu *image.RGBA
	var menuRows []panel.MenuRow
	if b.menu != nil {
		rows := b.menuRows(m)
		b.menu.layout(b.size, len(rows))
		for _, row := range rows {
			menuRows = append(menuRows, row.MenuRow)
		}
	}
	if !b.dirty && reflect.DeepEqual(v, b.lastView) && reflect.DeepEqual(sheet, b.lastSheet) &&
		reflect.DeepEqual(menuRows, b.lastMenuRows) {
		return
	}
	b.lastView, b.lastSheet, b.lastMenuRows = v, sheet, menuRows
	if b.menu != nil {
		menuRect, menu = b.kit.MenuImage(b.size, b.menu.anchor, menuRows, b.menu.first, b.menu.selected)
	}
	bar := b.kit.Image(b.size, v, b.state)
	rect := panel.BarRect(b.size)
	rect.Min.Y = rect.Max.Y - bar.Rect.Dy()
	top := rect.Min
	var sr image.Rectangle
	var popup *image.RGBA
	if b.page != "" {
		popup = b.kit.SheetImage(b.size, sheet)
		sr, _, _ = panel.SheetRect(b.size, len(sheet.Rows))
		top.Y = min(top.Y, sr.Min.Y)
		top.X = min(top.X, sr.Min.X)
	}
	// The texture's lower right coincides with the output's lower right.
	// Only the necessary transparent right and bottom margins are uploaded.
	bounds := image.Rectangle{Max: b.size.Sub(top)}
	if b.canvas == nil || b.canvas.Rect != bounds {
		b.canvas = image.NewRGBA(bounds)
	} else {
		clear(b.canvas.Pix)
	}
	out := b.canvas
	draw.Draw(out, rect.Sub(top), bar, image.Point{}, draw.Src)
	if popup != nil {
		draw.Draw(out, sr.Sub(top), popup, image.Point{}, draw.Over)
	}
	b.publish(m, out, menu, menuRect)
}

func (b *playbackUI) ensureKit(m *Model) bool {
	if b.kit != nil {
		return true
	}
	var err error
	b.kit, err = panel.NewPlaybackBar()
	if err != nil {
		m.Message = err.Error()
		b.hide()
	}
	return err == nil
}

func (b *playbackUI) publish(m *Model, main, menu *image.RGBA, menuRect image.Rectangle) {
	b.dirty = false
	if b.toast.Text != "" && !b.ensureKit(m) {
		return
	}
	if err := b.upload(main, menu, menuRect); err != nil {
		m.Message = err.Error()
		b.hide()
	}
}

func (b *playbackUI) tick(m *Model, now time.Time) {
	b.expireToast(now)
	paused := m.Safety.Paused
	if paused && !b.wasPaused {
		b.wake(now)
	}
	b.wasPaused = paused
	if b.visible && !paused && !b.tuning && b.page == "" && b.menu == nil && !now.Before(b.until) {
		b.visible, b.dirty = false, true
		b.resetBar()
		if p := b.owner.pointer; p != nil {
			p.SetCursorVisible(p.DefaultCursorVisible())
		}
		b.owner.output.SetPanelCursor(b.lastAt, 0)
	}
	if !b.visible && !b.dirty {
		return
	}
	if !now.Before(b.nextPaint) {
		b.size = b.owner.output.PanelSize()
	}
	if b.size.X > 0 && b.size.Y > 0 {
		b.paint(m, now)
	}
}

func (b *playbackUI) selectShader(m *Model, index int) {
	if index >= 0 && index < len(b.shaders) && b.applyShader(m, b.shaders[index].path, time.Now()) {
		b.page = ""
		b.dirty = true
	}
}

func (b *playbackUI) applyShader(m *Model, path string, now time.Time) bool {
	l := b.owner.looks
	onDone := func(err error) {
		if err != nil {
			m.Message = err.Error()
			b.notice("look · "+err.Error(), true, time.Now())
		} else if b.observed.look == path {
			// A refreshed file can apply new values at the same path.
			b.shaderPath = ""
			b.notice("look · "+b.lookTitle(path), false, time.Now())
		}
		b.dirty = true
	}
	if err := l.requestLook(m, &control.Request{Path: path}, true, nil); err != nil {
		m.Message = err.Error()
		b.notice("look · "+err.Error(), true, now)
		return false
	}
	if pending := l.look; pending != nil {
		pending.onDone = onDone
	} else {
		onDone(nil)
	}
	return true
}
