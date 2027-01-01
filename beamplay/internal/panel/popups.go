package panel

import (
	"image"
	"image/draw"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
)

const menuRowHeight = 58

type MenuRow struct {
	Label    string
	Submenu  bool
	Active   bool
	Disabled bool
}

type Toast struct {
	Text  string
	Alarm bool
}

func menuRowPixels(size image.Point) int {
	return max(15, BarRect(size).Dx()*menuRowHeight/barWidth)
}

// MenuRect keeps the pointer anchor inside the screen and leaves the
// playback bar clear. The same rows are used for drawing and hit testing.
func MenuRect(size, anchor image.Point, rows int) (image.Rectangle, int, int) {
	row := menuRowPixels(size)
	bar := BarRect(size)
	margin := min(max(1, row/4), max(0, (size.X-1)/2))
	bottom := max(0, bar.Min.Y-margin)
	top := max(1, size.Y*48/2160) + row + margin
	count := min(rows, (bottom-top)/row)
	if count <= 0 {
		return image.Rectangle{}, row, 0
	}
	w := min(size.X-2*margin, max(210, row*14))
	x := min(max(margin, anchor.X), size.X-w-margin)
	y := min(max(top, anchor.Y), bottom-count*row)
	return image.Rect(x, y, x+w, y+count*row), row, count
}

func (b *PlaybackBar) MenuImage(size, anchor image.Point, rows []MenuRow, first, selected int) (image.Rectangle, *image.RGBA) {
	rect, row, count := MenuRect(size, anchor, len(rows))
	if count == 0 {
		return rect, nil
	}
	const pad = 24
	w := max(1, rect.Dx()*menuRowHeight/row)
	img := image.NewRGBA(image.Rect(0, 0, w, count*menuRowHeight))
	box(img, img.Bounds(), sqPanel)
	sqFrame(img, img.Bounds(), 2, sqDim)
	first = min(max(0, first), len(rows)-count)
	for i, item := range rows[first : first+count] {
		r := image.Rect(4, i*menuRowHeight+4, w-4, (i+1)*menuRowHeight-4)
		ink := sqSecondary
		if item.Disabled {
			ink = sqDim
		} else if first+i == selected {
			ink = sqPrimary
			sqFrame(img, r, 2, sqSecondary)
		}
		if item.Active {
			sqText(img, pad, r.Min.Y+37, pad*3, b.value, "✓", ink)
		}
		right := w - pad
		if item.Submenu {
			right -= 35
			sqText(img, right+6, r.Min.Y+37, w-8, b.value, "›", ink)
		}
		label := fitLine(b.value, item.Label, right-pad*3)
		sqText(img, pad*3, r.Min.Y+37, right, b.value, label, ink)
	}
	return rect, scalePopup(rect.Size(), img)
}

func (b *PlaybackBar) ToastImage(size image.Point, toast Toast) (image.Rectangle, *image.RGBA) {
	row := menuRowPixels(size)
	bar := BarRect(size)
	right := bar.Max.X
	top := max(1, size.Y*48/2160)
	maxW := min(right, size.X/2)
	if toast.Text == "" || maxW < 1 || top+row > bar.Min.Y {
		return image.Rectangle{}, nil
	}
	const pad = 24
	text := fitLine(b.value, toast.Text, maxW*menuRowHeight/row-2*pad)
	if text == "" {
		return image.Rectangle{}, nil
	}
	w := sqWidthOf(b.value, text) + 2*pad
	img := image.NewRGBA(image.Rect(0, 0, w, menuRowHeight))
	box(img, img.Bounds(), sqPanel)
	sqFrame(img, img.Bounds(), 2, sqDim)
	ink := sqPrimary
	if toast.Alarm {
		ink = sqAlarm
	}
	sqText(img, pad, 39, w-pad, b.value, text, ink)
	rect := image.Rect(right-min(maxW, max(1, w*row/menuRowHeight)), top, right, top+row)
	return rect, scalePopup(rect.Size(), img)
}

// Collapse line breaks in names and keep the whole notice on one line.
func fitLine(face font.Face, text string, width int) string {
	line := strings.Join(strings.Fields(text), " ")
	if sqWidthOf(face, line) <= width {
		return line
	}
	const end = "…"
	if sqWidthOf(face, end) > width {
		return ""
	}
	var n int
	for i := range line {
		if sqWidthOf(face, line[:i]+end) > width {
			break
		}
		n = i
	}
	return line[:n] + end
}

func scalePopup(size image.Point, img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: size})
	xdraw.BiLinear.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}
