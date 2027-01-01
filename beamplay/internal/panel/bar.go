// The playback bar is rasterised on input or visible state changes.
package panel

import (
	"beamplay/internal/fontfile"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"sort"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

const (
	barWidth  = 3456
	barHeight = 184
	sqStroke  = 2
)

// Positions and chapter marks are fractions of the full-width seek strip.
type BarReadout struct {
	Title, Chapter, Elapsed, Total, Timing, Shader                     string
	Audio, Subtitles, AudioDetail, SubtitleDetail                      string
	Playlist, BeamOff, Offset, Fixes, Speed, Decoder, Fraction, Sweeps string
	Tune, FixProblem, OffsetChanged, Muted, Paused                     bool
	Misses                                                             uint64
	VolumePercent                                                      int
	Position                                                           float64
	Chapters                                                           []float64
}

type BarState struct {
	Focus, Hover, SeekTip string
	SeekFraction          float64
	HintOffset            int
}

// A target uses design coordinates shared by the rasteriser and input owner.
type barTarget struct {
	id   string
	rect image.Rectangle
}

// Both rows share 24 equal columns. Exceptional readings have columns 5–11
// to themselves even when none are visible.
func grid(column int) int { return barWidth * column / 24 }
func rowCell(first, last, y, h int) image.Rectangle {
	return image.Rect(grid(first)+4, y, grid(last)-4, y+h)
}

var barTargets = []barTarget{
	{"seek", image.Rect(0, 0, barWidth, 42)}, {"list", rowCell(0, 2, 42, 70)},
	{"clock", rowCell(16, 18, 42, 70)}, {"prev", rowCell(18, 19, 42, 70)},
	{"play", rowCell(19, 20, 42, 70)}, {"next", rowCell(20, 21, 42, 70)},
	{"settings", rowCell(21, 24, 42, 70)}, {"audio", rowCell(11, 14, 116, 66)},
	{"subtitles", rowCell(14, 18, 116, 66)}, {"shader", rowCell(18, 21, 116, 66)},
	{"volume", rowCell(21, 24, 116, 66)},
}

type PlaybackBar struct {
	label, value, title, clock font.Face
	canvas, scaled             *image.RGBA
}

func NewPlaybackBar() (*PlaybackBar, error) {
	load := func(name string) (*opentype.Font, error) {
		b, err := os.ReadFile(fontfile.Find(name))
		if err != nil {
			b = goregular.TTF
		}
		return opentype.Parse(b)
	}
	reg, err := load(DefaultFont)
	if err != nil {
		return nil, err
	}
	med, err := load(MediumFont)
	if err != nil {
		return nil, err
	}
	b := &PlaybackBar{}
	for _, f := range []struct {
		dst  *font.Face
		typ  *opentype.Font
		size int
	}{
		{&b.label, med, 22}, {&b.value, med, 29}, {&b.title, reg, 43}, {&b.clock, reg, 38},
	} {
		*f.dst, err = opentype.NewFace(f.typ, &opentype.FaceOptions{Size: float64(f.size), DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			b.Close()
			return nil, err
		}
	}
	return b, nil
}
func (b *PlaybackBar) Close() {
	for _, f := range []font.Face{b.label, b.value, b.title, b.clock} {
		if f != nil {
			f.Close()
		}
	}
}

// BarRect is in output pixels. Both input backends use this same transform.
func BarRect(size image.Point) image.Rectangle {
	w := max(1, size.X*9/10)
	h := max(1, w*barHeight/barWidth)
	x := (size.X - w) / 2
	y := size.Y - max(1, size.Y*48/2160) - h
	return image.Rect(x, y, x+w, y+h)
}
func BarHit(size, at image.Point) (string, float64) {
	r := BarRect(size)
	if !at.In(r) {
		return "", 0
	}
	point := image.Pt((at.X-r.Min.X)*barWidth/r.Dx(), (at.Y-r.Min.Y)*barHeight/r.Dy())
	for _, t := range barTargets {
		if point.In(t.rect) && !(t.id == "shader" && size.X < 1280) {
			return t.id, float64(at.X-r.Min.X) / float64(max(1, r.Dx()-1))
		}
	}
	return "", 0
}
func NextBarFocus(current string, step, width int) string {
	i := -1
	for j, t := range barTargets {
		if t.id == current {
			i = j
			break
		}
	}
	if i < 0 && step < 0 {
		i = 0
	}
	for {
		i = (i + step + len(barTargets)) % len(barTargets)
		id := barTargets[i].id
		if id != "shader" || width >= 1280 {
			return id
		}
	}
}

func barHint(id string, v BarReadout) string {
	switch id {
	case "audio":
		return "Audio track · " + v.AudioDetail
	case "subtitles":
		return "Subtitle track · " + v.SubtitleDetail
	case "shader":
		return "Choose shader · " + v.Shader
	case "volume":
		return "Volume · click to mute, scroll to adjust"
	case "clock":
		return "Total / remaining / ends at"
	case "prev":
		return "Previous playlist item or restart standalone file"
	case "play":
		if v.Paused {
			return "Play"
		}
		return "Pause"
	case "next":
		return "Next playlist item"
	case "list":
		return "Open playlist"
	case "settings":
		return "Open shader settings"
	case "seek":
		return "Seek · left or right arrow"
	}
	return ""
}

// FocusHint returns the full title-slot text and its overflow in design pixels.
func (b *PlaybackBar) FocusHint(st BarState, v BarReadout) (string, int) {
	id := st.Focus
	if st.Hover != "" && st.Hover != "seek" {
		id = st.Hover
	}
	s := barHint(id, v)
	w := grid(10) - 6 - (grid(2) + 12)
	return s, max(0, sqWidthOf(b.value, s)-w)
}

type readoutRun struct {
	start, end int // reserved pixels in the six-column exceptions area
	text       string
	ink        color.RGBA
}

func exceptions(v BarReadout) []readoutRun {
	tune := ""
	if v.Tune {
		tune = "tune"
	}
	offsetInk := sqSecondary
	if v.OffsetChanged {
		offsetInk = sqPrimary
	}
	fixInk := sqPrimary
	fixes, df, _ := strings.Cut(v.Fixes, " ")
	if v.FixProblem {
		fixInk = sqAlarm
	}
	return []readoutRun{
		{0, 65, tune, sqPrimary}, {65, 185, v.Offset, offsetInk}, {185, 233, fixes, fixInk}, {233, 278, df, sqPrimary},
		{278, 391, v.Speed, sqPrimary}, {391, 505, v.Decoder, sqPrimary}, {505, 676, v.Fraction, sqPrimary}, {676, 850, v.Sweeps, sqPrimary},
	}
}

// Image draws the bar at its final physical size. The optional seek tip sits
// above the timeline; its extra height never moves the two rows.
func (b *PlaybackBar) Image(size image.Point, v BarReadout, st BarState) *image.RGBA {
	tipH := 0
	if st.Hover == "seek" && st.SeekTip != "" {
		tipH = 52
	}
	bounds := image.Rect(0, 0, barWidth, barHeight+tipH)
	if b.canvas == nil || b.canvas.Bounds() != bounds {
		b.canvas = image.NewRGBA(bounds)
	} else {
		clear(b.canvas.Pix)
	}
	canvas := b.canvas
	dst := &image.RGBA{Pix: canvas.Pix[tipH*canvas.Stride:], Stride: canvas.Stride, Rect: image.Rect(0, 0, barWidth, barHeight)}
	fill := color.NRGBA{sqPanel.R, sqPanel.G, sqPanel.B, 245}
	sqFill(dst, dst.Bounds(), fill)
	sqFrame(dst, dst.Bounds(), 2, whiteA(.08))
	sqSeek(dst, 0, barWidth, 14, v)
	sqFill(dst, image.Rect(24, 114, barWidth-24, 116), sqLine)
	for _, t := range barTargets {
		if t.id == "shader" && size.X < 1280 {
			continue
		}
		if st.Hover == t.id {
			sqFill(dst, t.rect, whiteA(.08))
		}
		if st.Focus == t.id {
			sqFrame(dst, t.rect, 2, sqPrimary)
		}
		switch t.id {
		case "prev", "play", "next":
			glyph := t.id
			if glyph == "play" && v.Paused {
				glyph = "resume"
			}
			sqButton(dst, t.rect.Inset(6), glyph, false, false)
		}
	}
	text := func(x, y, end int, f font.Face, s string, c color.RGBA) int { return sqText(dst, x, y, end, f, s, c) }
	list := "list"
	if v.Playlist != "" {
		list = v.Playlist
	}
	text(32, 92, grid(2)-10, b.value, list, sqSecondary)
	x := grid(2) + 12
	hint, overflow := b.FocusHint(st, v)
	baseline := 92
	if v.BeamOff != "" {
		text(x, 65, grid(10)-6, b.label, "beam off · "+v.BeamOff, sqAlarm)
		baseline = 104
	}
	if hint == "" {
		text(x, baseline, grid(10)-6, b.title, v.Title, sqPrimary)
	} else {
		area := dst.SubImage(image.Rect(x, 42, grid(10)-6, 112)).(*image.RGBA)
		sqText(area, x-min(st.HintOffset, overflow), baseline, grid(10)-6, b.value, hint, sqPrimary)
	}
	text(grid(10)+12, 92, grid(14)-8, b.value, v.Chapter, sqSecondary)
	text(grid(14)+12, 92, grid(16)-8, b.clock, v.Elapsed, sqPrimary)
	text(grid(16)+12, 92, grid(18)-8, b.clock, v.Total, sqSecondary)
	text(grid(21)+20, 91, barWidth-24, b.value, "settings", sqSecondary)
	base := 161
	text(32, base, grid(4)-8, b.value, v.Timing, sqSecondary)
	x = text(grid(4)+4, base, grid(5)-6, b.label, "miss ", sqDim)
	c := sqDim
	if v.Misses > 0 {
		c = sqAlarm
	}
	text(x, base, grid(5)-2, b.value, fmt.Sprint(v.Misses), c)
	for _, run := range exceptions(v) {
		if run.text == "" {
			continue
		}
		f := b.value
		if sqWidthOf(f, run.text) > run.end-run.start-4 {
			f = b.label
		}
		left := grid(5) + 8
		text(left+run.start, base, left+run.end-2, f, run.text, run.ink)
	}
	field := func(x, end int, label, s string) {
		x = text(x, base, end, b.label, label+" ", sqDim)
		text(x, base, end, b.value, fitTrack(b.value, s, end-x), sqSecondary)
	}
	field(grid(11)+12, grid(14)-8, "a", v.Audio)
	field(grid(14)+12, grid(18)-8, "s", v.Subtitles)
	if size.X >= 1280 {
		text(grid(18)+12, base, grid(21)-8, b.value, v.Shader, sqSecondary)
	}
	x = text(grid(21)+20, base, barWidth-32, b.label, "vol ", sqDim)
	if v.Muted {
		text(x, base, 3420, b.value, "muted", sqPrimary)
	} else {
		text(x, base, 3266, b.value, fmt.Sprint(v.VolumePercent), sqSecondary)
		sqMeter(dst, 3276, base, 20, v.VolumePercent)
	}
	if tipH != 0 {
		w := min(barWidth, sqWidthOf(b.value, st.SeekTip)+32)
		x := min(barWidth-w, max(0, int(st.SeekFraction*barWidth)-w/2))
		r := image.Rect(x, 0, x+w, tipH)
		sqFill(canvas, r, fill)
		sqFrame(canvas, r, 2, sqSecondary)
		sqText(canvas, x+16, 36, r.Max.X-8, b.value, st.SeekTip, sqPrimary)
	}
	r := BarRect(size)
	h := r.Dy() + int(math.Round(float64(tipH*r.Dx())/barWidth))
	if r.Dx() == barWidth && h == canvas.Rect.Dy() {
		return canvas
	}
	bounds = image.Rect(0, 0, r.Dx(), h)
	if b.scaled == nil || b.scaled.Bounds() != bounds {
		b.scaled = image.NewRGBA(bounds)
	}
	out := b.scaled
	xdraw.BiLinear.Scale(out, out.Bounds(), canvas, canvas.Bounds(), draw.Src, nil)
	return out
}

// Keep the trailing track index legible even if the name must be shortened.
func fitTrack(face font.Face, s string, width int) string {
	if sqWidthOf(face, s) <= width {
		return s
	}
	tail := "…"
	name := s
	if i := strings.LastIndex(s, " "); i >= 0 && strings.Contains(s[i:], "/") {
		name = s[:i]
		tail += s[i:]
	}
	r := []rune(name)
	end := sort.Search(len(r)+1, func(i int) bool { return sqWidthOf(face, string(r[:i])+tail) > width })
	return string(r[:max(0, end-1)]) + tail
}
