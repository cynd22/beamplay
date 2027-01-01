package panel

import (
	"fmt"
	"image"
	"image/draw"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	xdraw "golang.org/x/image/draw"
)

// Sheet lists detailed information or playlist entries above the bar. First
// is the index of the first visible row. Selected and Current are independent.
type Sheet struct {
	Title                    string
	Rows                     []string
	First, Selected, Current int
}

func SheetRect(size image.Point, n int) (image.Rectangle, int, int) {
	bar := BarRect(size)
	row := max(15, bar.Dx()*55/barWidth)
	count := max(1, min(n, (bar.Min.Y-row*2)/row))
	w := min(size.X, max(300, bar.Dx()*2/3))
	bottom := bar.Min.Y - max(1, row/4)
	return image.Rect(bar.Max.X-w, bottom-(count+1)*row, bar.Max.X, bottom), row, count
}

func (b *PlaybackBar) SheetImage(size image.Point, s Sheet) *image.RGBA {
	rect, _, count := SheetRect(size, len(s.Rows))
	const row = 55
	w := max(1, rect.Dx()*barWidth/BarRect(size).Dx())
	img := image.NewRGBA(image.Rect(0, 0, w, (count+1)*row))
	box(img, img.Bounds(), sqPanel)
	sqFrame(img, img.Bounds(), 2, sqFaint)
	sqText(img, 22, 38, w-20, b.value, s.Title, sqPrimary)
	first := min(max(0, s.First), max(0, len(s.Rows)-count))
	for i := 0; i < count && first+i < len(s.Rows); i++ {
		index := first + i
		r := image.Rect(10, (i+1)*row, w-10, (i+2)*row)
		if index == s.Current {
			sqFill(img, r, sqLine)
		}
		if index == s.Selected {
			sqFrame(img, r, 2, sqPrimary)
		}
		sqText(img, 24, r.Min.Y+38, w-24, b.value, s.Rows[index], sqSecondary)
	}
	out := image.NewRGBA(image.Rectangle{Max: rect.Size()})
	xdraw.BiLinear.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}

// detailIndent is the width of the details page's name column, in characters
// of the bar's monospaced face.
const detailIndent = 28

// DetailLines lays out one name and value in two columns and wraps long
// values (paths, track names) under themselves without dropping their end.
func (b *PlaybackBar) DetailLines(size image.Point, name, value string) []string {
	rect, _, _ := SheetRect(size, 1)
	room := fixed.I(max(1, rect.Dx()*barWidth/BarRect(size).Dx()-56))
	pad := strings.Repeat(" ", detailIndent)
	var out []string
	line := []rune(fmt.Sprintf("  %-*s", detailIndent-2, name))
	width, space := font.MeasureString(b.value, string(line)), -1
	for _, r := range value {
		advance, _ := b.value.GlyphAdvance(r)
		if width+advance > room && len(line) > detailIndent {
			// Break after the last space, or inside a word longer than a line.
			cut := len(line)
			if space > detailIndent {
				cut = space + 1
			}
			rest := string(line[cut:])
			out = append(out, strings.TrimRight(string(line[:cut]), " "))
			line, space = []rune(pad+rest), -1
			width = font.MeasureString(b.value, string(line))
		}
		if r == ' ' {
			space = len(line)
		}
		line = append(line, r)
		width += advance
	}
	return append(out, strings.TrimRight(string(line), " "))
}
