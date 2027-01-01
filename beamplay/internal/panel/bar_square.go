// Primitives for the player interface, in the fullscreen bar palette.
package panel

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/font"

	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// MediumFont is the weight the Qt bar uses for its small rows: thin, dim
// strokes lose contrast on the QD-OLED (BarStyle.qml, weightSmall).
const MediumFont = "MonaspaceArgon-Medium.otf"

// Colours from the fullscreen bar.
var (
	sqPanel     = color.RGBA{0x0D, 0x0B, 0x08, 255} // BarStyle.panel, before its alpha
	sqPrimary   = color.RGBA{0xF2, 0xE6, 0xD2, 255} // BarStyle.primary
	sqSecondary = color.RGBA{0xB8, 0xAC, 0x9A, 255} // BarStyle.secondary
	sqDim       = color.RGBA{0x74, 0x69, 0x5A, 255} // BarStyle.dim
	sqFaint     = color.RGBA{0x4D, 0x46, 0x3C, 255} // BarStyle.faint
	sqLine      = color.RGBA{0x2B, 0x26, 0x1F, 255} // BarStyle.line
	sqRule      = color.RGBA{0x36, 0x30, 0x28, 255} // between line and faint: cell rules
	sqAlarm     = color.RGBA{0xFF, 0x5A, 0x3C, 255} // BarStyle.alarm
)

// Over-composite a colour onto dst (dst keeps its own alpha where the colour
// is translucent).
func sqFill(dst *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Over)
}

func sqFrame(dst *image.RGBA, r image.Rectangle, w int, c color.Color) {
	sqFill(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w), c)
	sqFill(dst, image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y), c)
	sqFill(dst, image.Rect(r.Min.X, r.Min.Y+w, r.Min.X+w, r.Max.Y-w), c)
	sqFill(dst, image.Rect(r.Max.X-w, r.Min.Y+w, r.Max.X, r.Max.Y-w), c)
}

func whiteA(a float64) color.Color { return color.NRGBA{255, 255, 255, uint8(math.Round(a * 255))} }

// sqText draws s with its baseline at y, clipped at right; it returns the pen
// position after the text.
func sqText(dst *image.RGBA, x, y, right int, face font.Face, s string, c color.RGBA) int {
	if right <= x {
		return x
	}
	d := font.Drawer{Dst: dst.SubImage(image.Rect(x, 0, right, dst.Bounds().Max.Y)).(*image.RGBA), Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
	return d.Dot.X.Ceil()
}

func sqWidthOf(face font.Face, s string) int { return font.MeasureString(face, s).Ceil() }

func sqPoly(dst *image.RGBA, c color.RGBA, pts ...[2]float32) {
	minX, minY, maxX, maxY := float32(math.MaxFloat32), float32(math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, p := range pts {
		minX, minY, maxX, maxY = min(minX, p[0]), min(minY, p[1]), max(maxX, p[0]), max(maxY, p[1])
	}
	r := image.Rect(int(math.Floor(float64(minX))), int(math.Floor(float64(minY))), int(math.Ceil(float64(maxX))), int(math.Ceil(float64(maxY))))
	z := vector.NewRasterizer(r.Dx(), r.Dy())
	z.MoveTo(pts[0][0]-float32(r.Min.X), pts[0][1]-float32(r.Min.Y))
	for _, p := range pts[1:] {
		z.LineTo(p[0]-float32(r.Min.X), p[1]-float32(r.Min.Y))
	}
	z.ClosePath()
	z.Draw(dst, r, image.NewUniform(c), image.Point{})
}

// A transport button uses a square outline and square-ended glyphs. The glyph shows
// what a click does (the Qt bar's rule): pause while playing.
func sqButton(dst *image.RGBA, b image.Rectangle, kind string, focus, hover bool) {
	switch {
	case hover:
		sqFill(dst, b, whiteA(.08)) // BarStyle.plate
		sqFrame(dst, b, sqStroke, whiteA(.22))
	default:
		sqFrame(dst, b, sqStroke, whiteA(.14))
	}
	if focus {
		sqFrame(dst, b.Inset(-6), sqStroke, sqSecondary)
	}
	ink := sqSecondary
	if hover || focus {
		ink = sqPrimary
	}
	cx, cy := float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2
	h := float32(b.Dy()) * .19 // half the glyph height
	switch kind {
	case "resume":
		sqPoly(dst, ink, [2]float32{cx - h*.6, cy - h}, [2]float32{cx + h, cy}, [2]float32{cx - h*.6, cy + h})
	case "play":
		for _, dx := range []float32{-h * .62, h * .28} {
			sqFill(dst, image.Rect(int(cx+dx), int(cy-h), int(cx+dx+h*.36), int(cy+h)), ink)
		}
	case "prev", "next":
		dir := float32(1)
		if kind == "prev" {
			dir = -1
		}
		tip := cx + dir*h*.55
		back := cx - dir*h*.75
		sqPoly(dst, ink, [2]float32{back, cy - h}, [2]float32{tip, cy}, [2]float32{back, cy + h})
		stop := tip
		if dir < 0 {
			stop -= h * .3
		}
		sqFill(dst, image.Rect(int(stop), int(cy-h), int(stop+h*.3), int(cy+h)), ink)
	}
}

// The seek strip: the bar's top edge is the timeline. Played part a brighter,
// thicker rule; the playhead a square-ended bar; chapters short ticks.
func sqSeek(dst *image.RGBA, left, right, y int, v BarReadout) {
	at := func(f float64) int { return left + int(math.Round(max(0, min(f, 1))*float64(right-left))) }
	x := at(v.Position)
	sqFill(dst, image.Rect(left, y-1, right, y+1), sqFaint)
	played := color.NRGBA{sqPrimary.R, sqPrimary.G, sqPrimary.B, 140} // 0.55 × 255: BarStyle.playedOpacity
	sqFill(dst, image.Rect(left, y-2, x, y+2), played)
	for _, f := range v.Chapters {
		if f > 0 && f < 1 {
			c := sqDim
			if f < v.Position {
				c = sqSecondary
			}
			sqFill(dst, image.Rect(at(f)-1, y-9, at(f)+1, y+9), c)
		}
	}
	sqFill(dst, image.Rect(x-6, y-6, x+6, y+6), sqPrimary)
}

const sqMeterWidth = 10*(10+5) - 5

// Ten square segments: the volume as a stepped meter.
func sqMeter(dst *image.RGBA, x, base, h, percent int) int {
	const n, w, gap = 10, 10, 5
	lit := int(math.Round(float64(percent) / 10))
	for i := 0; i < n; i++ {
		c := sqLine
		if i < lit {
			c = sqSecondary
		}
		sqFill(dst, image.Rect(x+i*(w+gap), base-h, x+i*(w+gap)+w, base), c)
	}
	return x + n*(w+gap) - gap
}
