// Package panel lays out and draws the player's settings form on input changes.
package panel

import (
	"image"
	"math"
	"os"
	"strings"

	"beamplay/internal/config"
	"beamplay/internal/fontfile"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

// DefaultFont is looked up by file name (package fontfile); Go Regular, built
// in, stands in where it is not installed.
const DefaultFont = "MonaspaceArgon-Regular.otf"

// Row is a feature heading when Key is nil. Both headings and settings can
// receive focus, including features with no configurable settings.
type Row struct {
	Title, Help, Value, Reason string
	Key                        *config.Key
	Fraction                   float64 // numeric scale position, or -1 for an unbounded number
	Low, High                  float64
}

type Form struct {
	ExternalCursor                              bool // the display draws the cursor across the whole picture
	Notice                                      string
	Rows                                        []Row
	Selected, first                             int
	width, height, unit, rowH, listTop, visible int
	face                                        font.Face
	pointer                                     image.Point
	canvas                                      *image.RGBA
}

func New(rows []Row, width, height int, path string) (*Form, error) {
	var f *opentype.Font
	if path == "" {
		path = fontfile.Find(DefaultFont)
	}
	if data, err := os.ReadFile(path); err == nil {
		f, _ = opentype.Parse(data)
	}
	if f == nil {
		var err error
		f, err = opentype.Parse(goregular.TTF)
		if err != nil {
			return nil, err
		}
	}
	// Limit the allocation on large outputs and retain usable type in a small window.
	scale := min(2.5, max(.72, float64(height)/1080))
	w := max(1, min(width, int(620*scale)))
	// Leave room above for the existing safety text on smaller outputs.
	h := max(1, min(height-min(104, height/5), int(980*scale)))
	size := max(11, math.Round(16*scale))
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	u := max(1, int(math.Round(size/4)))
	p := &Form{Rows: rows, width: w, height: h, unit: u, rowH: 9 * u, listTop: 15 * u, face: face, pointer: image.Pt(-1, -1)}
	p.visible = max(1, (h-p.listTop-47*u)/p.rowH)
	return p, nil
}

func (p *Form) Close()            { p.face.Close() }
func (p *Form) Size() image.Point { return image.Pt(p.width, p.height) }

func (p *Form) Move(delta int) bool {
	if len(p.Rows) == 0 {
		return false
	}
	return p.selectRow(min(len(p.Rows)-1, max(0, p.Selected+delta)))
}

func (p *Form) selectRow(i int) bool {
	if i == p.Selected {
		return false
	}
	p.Selected = i
	p.revealSelection()
	return true
}

func (p *Form) revealSelection() {
	p.first = min(p.first, max(0, len(p.Rows)-p.visible))
	if p.Selected < p.first {
		p.first = p.Selected
	}
	if p.Selected >= p.first+p.visible {
		p.first = p.Selected - p.visible + 1
	}
}

func (p *Form) SelectedRow() *Row {
	if p.Selected >= len(p.Rows) {
		return nil
	}
	return &p.Rows[p.Selected]
}

func (r Row) limits() string {
	if r.Key == nil {
		return ""
	}
	if len(r.Key.Allowed) > 0 {
		return strings.Join(r.Key.Allowed, " / ")
	}
	if r.Key.Kind == "bool" {
		return "off / on"
	}
	return r.Key.Range
}

type PointerKind int

const (
	Move PointerKind = iota
	Press
	Wheel
	Leave
)

// Pointer coordinates are local to the panel image. An input backend maps
// its own coordinates before delivery. Direct display has no pointer source.
type PointerEvent struct {
	Kind  PointerKind
	Point image.Point
	Wheel int
}

// Edit is one request from a form control. A slider click gives a fraction
// of the displayed scale, which the model rounds to an accepted value.
type Edit struct {
	Step    int
	Default bool
	Slider  *float64
}

func (p *Form) slider(top int) image.Rectangle {
	return image.Rectangle{Min: image.Pt(7*p.unit, top+p.rowH-2*p.unit), Max: image.Pt(p.width/2, top+p.rowH-p.unit)}
}

func (p *Form) Pointer(e PointerEvent) (bool, Edit) {
	at := e.Point
	if e.Kind == Leave || !at.In(image.Rectangle{Max: p.Size()}) {
		at = image.Pt(-1, -1)
	}
	moved := !p.ExternalCursor && at != p.pointer
	p.pointer = at
	if at.X < 0 {
		return moved, Edit{}
	}
	if e.Kind == Wheel {
		return p.Move(-e.Wheel) || moved, Edit{}
	}
	if e.Kind != Press || at.Y < p.listTop {
		return moved, Edit{}
	}
	line := (at.Y - p.listTop) / p.rowH
	i := p.first + line
	if line >= p.visible || i >= len(p.Rows) {
		return moved, Edit{}
	}
	changed := p.selectRow(i)
	r := p.Rows[i]
	if r.Key != nil && r.Reason == "" {
		switch {
		case at.X >= p.width-10*p.unit:
			return changed || moved, Edit{Step: 1}
		case at.X >= p.width-20*p.unit:
			return changed || moved, Edit{Step: -1}
		case r.Key.Kind == "bool" && at.X >= p.width/2:
			if r.Value == "true" {
				return changed || moved, Edit{Step: -1}
			}
			return changed || moved, Edit{Step: 1}
		case r.Fraction >= 0:
			track := p.slider(p.listTop + line*p.rowH)
			hit := track.Inset(-p.unit)
			if track.Dx() > 1 && at.In(hit) {
				fraction := min(1, max(0, float64(at.X-track.Min.X)/float64(track.Dx()-1)))
				return changed || moved, Edit{Slider: &fraction}
			}
		}
	}
	return changed || moved, Edit{}
}
