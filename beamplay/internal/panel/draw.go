package panel

import (
	"image"
	"image/color"
	"image/draw"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

var (
	background = sqPanel
	lineColor  = sqFaint
	selected   = sqLine
	ink        = sqPrimary
	muted      = sqSecondary
	accent     = sqPrimary
)

func box(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Src)
}
func outline(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	box(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), c)
	box(dst, image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y), c)
	box(dst, image.Rect(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y), c)
	box(dst, image.Rect(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y), c)
}
func (p *Form) label(dst *image.RGBA, x, baseline, right int, s string, c color.RGBA) {
	if right <= x {
		return
	}
	d := font.Drawer{Dst: dst.SubImage(image.Rect(x, 0, right, dst.Bounds().Max.Y)).(*image.RGBA), Src: image.NewUniform(c), Face: p.face, Dot: fixed.P(x, baseline)}
	d.DrawString(s)
}

// Wrap at spaces when possible, breaking a single long path or font list
// at glyph boundaries so the selected setting's complete value is legible.
func (p *Form) wrap(s string) []string {
	width := fixed.I(max(1, p.width-8*p.unit))
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && font.MeasureString(p.face, line+" "+word) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		if font.MeasureString(p.face, word) <= width {
			line += word
			continue
		}
		for _, r := range word {
			next := line + string(r)
			if line != "" && font.MeasureString(p.face, next) > width {
				lines = append(lines, line)
				next = string(r)
			}
			line = next
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

type detailLine struct {
	text  string
	color color.RGBA
}

func (p *Form) details() []detailLine {
	r := p.SelectedRow()
	if r == nil {
		return nil
	}
	var lines []detailLine
	add := func(s string, c color.RGBA) {
		for _, text := range p.wrap(s) {
			lines = append(lines, detailLine{text, c})
		}
	}
	if r.Key != nil && r.Key.Kind == "string" {
		add(r.Value, ink)
	}
	add(r.Help, ink)
	if limits := r.limits(); limits != "" {
		add("Range  "+limits, muted)
	}
	if p.Notice != "" {
		add(p.Notice, accent)
	} else if r.Reason != "" {
		add(r.Reason, accent)
	}
	return lines
}

// Image returns a packed, premultiplied RGBA bitmap owned by the form. The
// next draw reuses its storage. SetPanel copies it before returning.
func (p *Form) Image() *image.RGBA {
	if p.canvas == nil {
		p.canvas = image.NewRGBA(image.Rectangle{Max: p.Size()})
	}
	dst := p.canvas
	details := p.details()
	u, w := p.unit, p.width
	footerSpace := max(32*u, (len(details)*6+17)*u)
	p.visible = max(1, (p.height-p.listTop-footerSpace)/p.rowH)
	p.revealSelection()
	box(dst, dst.Bounds(), background)
	outline(dst, dst.Bounds(), lineColor)
	p.label(dst, 4*u, 9*u, w-4*u, "Shader settings", ink)
	top := p.listTop
	for i := p.first; i < min(len(p.Rows), p.first+p.visible); i++ {
		row := p.Rows[i]
		r := image.Rect(2*u, top, w-2*u, top+p.rowH-1)
		if i == p.Selected {
			box(dst, r, selected)
			outline(dst, r, accent)
		}
		y := top + 6*u
		if row.Key == nil {
			p.label(dst, 4*u, y, w-3*u, row.Title, accent)
		} else {
			right := w - 20*u
			value := row.Value
			switch row.Key.Kind {
			case "bool":
				if value == "true" {
					value = "[on]"
				} else {
					value = "[off]"
				}
			case "enum":
				value = "‹ " + value + " ›"
			}
			valueX := max(w/2, right-2*u-font.MeasureString(p.face, value).Ceil())
			p.label(dst, 7*u, y, valueX-2*u, row.Title, ink)
			p.label(dst, valueX, y, right, value, muted)
			if row.Reason == "" {
				p.label(dst, right+2*u, y, w-10*u, "−", accent)
				p.label(dst, w-8*u, y, w-2*u, "+", accent)
			} else {
				p.label(dst, right+u, y, w-2*u, "fixed", muted)
			}
			if row.Fraction >= 0 {
				track := p.slider(top)
				if track.Dx() > 0 {
					box(dst, track, lineColor)
					track.Max.X = track.Min.X + int(float64(track.Dx())*row.Fraction)
					box(dst, track, accent)
				}
			}
		}
		top += p.rowH
	}
	footer := p.listTop + p.visible*p.rowH
	box(dst, image.Rect(3*u, footer, w-3*u, footer+1), lineColor)
	for i, line := range details {
		p.label(dst, 4*u, footer+(7+i*6)*u, w-4*u, line.text, line.color)
	}
	p.label(dst, 4*u, p.height-4*u, w-3*u, "↑ ↓ select   ← → change   R default   Esc close", muted)
	if !p.ExternalCursor && p.pointer.X >= 0 {
		DrawCursor(dst, p.pointer, u)
	}
	return dst
}

// DrawCursor places the local pointer on a player-drawn surface. It is
// twelve units tall (48 px on a 2160-line panel) with a dark rim, so it can be
// found from a seat's distance on a 4K screen.
func DrawCursor(dst *image.RGBA, at image.Point, u int) {
	x, y := at.X, at.Y
	n := 12 * u
	rim := max(1, u/2)
	for dy := -rim; dy < n+rim; dy++ {
		d := min(max(dy, 0), n-1)
		end := x + min(d*2/3, n-d) + 1
		box(dst, image.Rect(x-rim, y+dy, end+rim, y+dy+1), background)
	}
	for dy := 0; dy < n; dy++ {
		end := x + min(dy*2/3, n-dy) + 1
		box(dst, image.Rect(x, y+dy, end, y+dy+1), ink)
	}
}
