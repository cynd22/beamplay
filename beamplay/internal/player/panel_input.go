package player

import (
	"fmt"
	"image"
	"os"
	"time"

	"beamplay/internal/panel"
	"beamplay/internal/present"
)

// PanelPointer supplies logical coordinates on the input thread, from a
// window or the optional direct-display mouse.
type PanelPointer interface {
	ControlWindow
	LogicalSize() image.Point
	DefaultCursorVisible() bool
}

type nativePanel struct {
	bar                 *playbackUI
	direct              bool
	output              PanelOutput
	pointer             PanelPointer
	looks               *controlLoop
	form                *panel.Form
	size                image.Point
	events              [present.InputCapacity]present.InputEvent
	dirty, cursorHidden bool
	// Repaint when a remote command also changes the look on screen.
	lastLook  *lookSet
	lastTune  TuneValues
	lastBeam  bool
	lastPaint time.Time
}

func (p *nativePanel) open() error {
	size := p.output.PanelSize()
	if size.X <= 0 || size.Y <= 0 {
		return fmt.Errorf("settings output is unavailable")
	}
	f, err := panel.New(settingsRows(), size.X, size.Y, os.Getenv("BEAMPLAY_PANEL_FONT"))
	if err != nil {
		return err
	}
	p.form, p.size, p.dirty = f, size, true
	if p.direct {
		p.form.ExternalCursor = true
		if !p.bar.cursorLocated {
			p.bar.lastAt, p.bar.cursorLocated = size.Div(2), true
		}
	}
	p.lastPaint = time.Time{}
	if p.pointer != nil {
		if p.bar == nil {
			p.pointer.SetInputForward(true)
		}
		p.pointer.SetCursorVisible(true)
	}
	return nil
}

func (p *nativePanel) close(forward bool) error {
	if p.form == nil {
		return nil
	}
	p.form.Close()
	p.form = nil
	if p.pointer != nil {
		if p.bar == nil {
			p.pointer.SetInputForward(forward)
		}
		p.pointer.SetCursorVisible(p.pointer.DefaultCursorVisible())
		p.cursorHidden = false
	}
	if p.bar != nil {
		p.bar.wasPaused = false
		if p.bar.toast.Text != "" {
			p.bar.dirty = true
			p.bar.nextPaint = time.Time{}
		}
	}
	return p.output.SetPanel(nil)
}

func (p *nativePanel) notice(err error) {
	text := ""
	if err != nil {
		text = err.Error()
	}
	if text != p.form.Notice {
		p.form.Notice = text
		p.dirty = true
	}
}

func (p *nativePanel) key(m *Model, key present.KeyEvent, now time.Time) bool {
	if key.Mods != 0 {
		return false
	}
	if p.form == nil {
		if key.Key != 'v' || key.Repeat {
			return false
		}
		if err := p.open(); err != nil {
			m.Message = err.Error()
		}
		return true
	}
	switch key.Key {
	case present.KeyEscape, 'v':
		if !key.Repeat {
			if err := p.close(p.looks.connected()); err != nil {
				m.Message = err.Error()
			}
		}
	case present.KeyUp, present.KeyDown:
		step := -1
		if key.Key == present.KeyDown {
			step = 1
		}
		p.notice(nil)
		p.dirty = p.form.Move(step) || p.dirty
	case present.KeyLeft, present.KeyRight, 'r':
		dir := 1
		if key.Key == present.KeyLeft {
			dir = -1
		}
		p.notice(p.change(m, panel.Edit{Step: dir, Default: key.Key == 'r'}, now))
	default:
		return false
	}
	return true
}

func (p *nativePanel) poll(m *Model, e *present.Events, connected bool, now time.Time) {
	if connected && p.pointer != nil && !p.direct {
		if b := p.bar; b != nil {
			if b.forwarding || b.visible || b.dirty || b.toast.Text != "" {
				b.hide()
			}
			b.forwarding = false
		}
		// A desktop library connection owns all its normal keys and mouse.
		if p.form != nil {
			if err := p.close(true); err != nil {
				m.Message = err.Error()
			}
		}
		return
	}
	if b := p.bar; b != nil && !b.forwarding && p.pointer != nil {
		if !connected {
			p.pointer.SetInputForward(true)
		}
		b.forwarding = true
	}
	if !connected {
		out := e.Keys[:0]
		escapeSeen := false
		for _, key := range e.Keys {
			if key.Key == present.KeyEscape {
				escapeSeen = true
			}
			if p.localKey(m, key, now) {
				if key.Key == present.KeyEscape {
					e.Escape = false
				}
				continue
			}
			out = append(out, key)
		}
		e.Keys = out
		if e.Escape && !escapeSeen && !e.WindowClose && (p.form != nil || (p.bar != nil && (p.bar.page != "" || p.bar.menu != nil))) {
			p.localKey(m, present.KeyEvent{Key: present.KeyEscape}, now)
			e.Escape = false
		}
	}
	if !connected && p.pointer != nil && (p.form != nil || p.bar != nil) {
		n := p.pointer.DrainInput(p.events[:])
		if n > 0 {
			p.localPointer(m, p.events[:n], now)
		}
	}
	if p.form == nil {
		if p.bar != nil {
			p.bar.tick(m, now)
			if p.direct && p.bar.visible {
				p.updateCursor(p.bar.size)
			}
		}
		return
	}
	if p.direct {
		p.updateCursor(p.size)
	}
	tuned := m.tune.vals[0]
	if m.look != p.lastLook || tuned != p.lastTune || m.Safety.Beam != p.lastBeam {
		p.dirty = true
		p.lastLook, p.lastTune, p.lastBeam = m.look, tuned, m.Safety.Beam
	}
	// Coalesce motion/key bursts. Idle polls never rasterise or upload.
	b := p.bar
	if b != nil {
		b.expireToast(now)
	}
	if (p.dirty || (b != nil && b.dirty)) && now.Sub(p.lastPaint) >= 33*time.Millisecond {
		panelValues(p.form.Rows, m)
		img := p.form.Image()
		var err error
		if b != nil && (b.toast.Text == "" || b.ensureKit(m)) {
			b.dirty = false
			b.size = p.size
			err = b.upload(img, nil, image.Rectangle{})
		} else {
			err = p.output.SetPanel(img)
		}
		if err != nil {
			m.Message = err.Error()
			_ = p.close(connected)
			return
		}
		p.dirty = false
		p.lastPaint = now
	}
}

func (p *nativePanel) updateCursor(size image.Point) {
	scale := 0
	at := p.bar.lastAt
	if at.In(image.Rectangle{Max: size}) {
		scale = max(1, size.Y/540)
	}
	p.output.SetPanelCursor(at, scale)
}

func (p *nativePanel) localKey(m *Model, key present.KeyEvent, now time.Time) bool {
	if p.form == nil && p.bar != nil {
		p.bar.size = p.output.PanelSize()
		if p.bar.key(m, key, now) {
			return true
		}
	}
	return p.key(m, key, now)
}
func (p *nativePanel) localPointer(m *Model, events []present.InputEvent, now time.Time) {
	for i, ev := range events {
		if ev.Kind == present.InputKey {
			continue
		}
		if p.form != nil {
			p.handlePointer(m, events[i:i+1], now)
		} else if p.bar != nil {
			p.bar.size = p.output.PanelSize()
			p.bar.pointer(m, ev, now)
		}
	}
}

func (p *nativePanel) handlePointer(m *Model, events []present.InputEvent, now time.Time) {
	logical := p.pointer.LogicalSize()
	if logical.X <= 0 || logical.Y <= 0 {
		return
	}
	offset := p.size.Sub(p.form.Size())
	for _, ev := range events {
		at := image.Pt(int(float64(ev.X)*float64(p.size.X)/float64(logical.X)), int(float64(ev.Y)*float64(p.size.Y)/float64(logical.Y))).Sub(offset)
		if p.direct {
			p.bar.lastAt, p.bar.cursorLocated = at.Add(offset), true
			if ev.Kind == present.InputLeave {
				p.bar.lastAt = image.Pt(-1, -1)
			}
		}
		pe := panel.PointerEvent{Point: at}
		switch ev.Kind {
		case present.InputMove:
			pe.Kind = panel.Move
		case present.InputDown:
			if ev.Button != 1 {
				continue
			}
			pe.Kind = panel.Press
		case present.InputWheel:
			pe.Kind = panel.Wheel
			if ev.DY > 0 {
				pe.Wheel = 1
			} else if ev.DY < 0 {
				pe.Wheel = -1
			}
		case present.InputLeave:
			pe.Kind = panel.Leave
		default:
			continue
		}
		inside := pe.Kind != panel.Leave && at.In(image.Rectangle{Max: p.form.Size()})
		if inside != p.cursorHidden {
			p.pointer.SetCursorVisible(!inside)
			p.cursorHidden = inside
		}
		redraw, edit := p.form.Pointer(pe)
		p.dirty = p.dirty || redraw
		if edit.Step != 0 || edit.Slider != nil {
			p.notice(p.change(m, edit, now))
		}
	}
}
