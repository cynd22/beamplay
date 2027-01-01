// Render the playback bar on the CPU without opening a window.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"

	"beamplay/internal/panel"
	xdraw "golang.org/x/image/draw"

	"golang.org/x/image/vector"
)

var readout = panel.BarReadout{
	Title: "The Last Ferry", Playlist: "3/12", Chapter: "The crossing", Elapsed: "11:41", Total: "24:07",
	Timing: "23.976 fps → 96 Hz · 480p", Audio: "Japanese 1/2", Subtitles: "English · Dialogue 2/3",
	AudioDetail: "Japanese · Stereo · 1/2", SubtitleDetail: "English · Dialogue · 2/3",
	Shader: "SD 480", VolumePercent: 75, Position: 701.0 / 1447, Chapters: []float64{90.0 / 1447, 630.0 / 1447, 1325.0 / 1447},
}

// The same silhouette at dusk and in daylight keeps the light around the
// controls comparable across designs. All scenery is synthetic.
func frame(day bool) *image.RGBA {
	const w, h = 960, 540
	top, haze, far, near, water, shore, light := 0x13233d, 0xcb98a1, 0x716884, 0x444c67, 0x243d56, 0x1a2637, 0xf3d8ba
	if day {
		top, haze, far, near, water, shore, light = 0x83bdcf, 0xfce1ba, 0xb8b5ac, 0x7b9c9b, 0xc0ddd3, 0x3f6269, 0xfff2ce
	}
	rgb := func(n int) color.RGBA { return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255} }
	blend := func(a, b int, t float64) color.RGBA {
		p, q := rgb(a), rgb(b)
		mix := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + .5) }
		return color.RGBA{mix(p.R, q.R), mix(p.G, q.G), mix(p.B, q.B), 255}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		xf := float64(x)
		farY := 179 + 33*math.Sin(xf/120) + 16*math.Cos(xf/48) + 6*math.Sin(xf/19) + 2*math.Sin(xf/7)
		nearY := 218 + 30*math.Sin(xf/150) - 21*math.Cos(xf/95) + 9*math.Sin(xf/33)
		for y := 0; y < h; y++ {
			var c color.RGBA
			switch {
			case y >= 287:
				t := float64(y-287) / (h - 287)
				c = blend(haze, water, .48+.52*t)
				wave := math.Sin(float64(y)*.87 + math.Sin(xf/58)*2.2)
				if wave > .87 && math.Cos(xf/25+float64(y)*.3) > .16 {
					c = blend(haze, water, .40+.40*t)
				}
			case float64(y) > nearY:
				c = rgb(near)
			case float64(y) > farY:
				c = rgb(far)
			case (x-690)*(x-690)+(y-108)*(y-108) < 30*30:
				c = rgb(light)
			default:
				c = blend(top, haze, float64(y)/286)
			}
			img.SetRGBA(x, y, c)
		}
	}
	// The ferry and its reflection give the still a subject and a sense of scale.
	poly := func(fill color.RGBA, pts ...image.Point) {
		z := vector.NewRasterizer(w, h)
		z.MoveTo(float32(pts[0].X), float32(pts[0].Y))
		for _, p := range pts[1:] {
			z.LineTo(float32(p.X), float32(p.Y))
		}
		z.ClosePath()
		z.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{})
	}
	p := image.Pt
	poly(blend(water, shore, .18), p(437, 345), p(578, 345), p(567, 349), p(486, 350))
	poly(rgb(shore), p(433, 331), p(584, 331), p(567, 343), p(455, 343))
	poly(rgb(shore), p(458, 332), p(462, 318), p(550, 318), p(562, 332))
	poly(rgb(shore), p(483, 319), p(488, 309), p(526, 309), p(535, 319))
	for x := 468; x < 547; x += 11 {
		draw.Draw(img, image.Rect(x, 322, x+7, 326), image.NewUniform(rgb(light)), image.Point{}, draw.Src)
	}
	draw.Draw(img, image.Rect(506, 301, 508, 311), image.NewUniform(rgb(shore)), image.Point{}, draw.Src)
	out := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	xdraw.BiLinear.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err = encoder.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func render(dir string) error {
	b, err := panel.NewPlaybackBar()
	if err != nil {
		return err
	}
	defer b.Close()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	size := image.Pt(3840, 2160)
	rect := panel.BarRect(size)
	for _, day := range []bool{false, true} {
		img := frame(day)
		bar := b.Image(size, readout, panel.BarState{})
		draw.Draw(img, rect, bar, image.Point{}, draw.Over)
		name := "dark"
		if day {
			name = "bright"
		}
		if err := writePNG(filepath.Join(dir, "final-"+name+".png"), img); err != nil {
			return err
		}
		if !day {
			if err := writePNG(filepath.Join(dir, "final-crop.png"), img.SubImage(rect)); err != nil {
				return err
			}
		}
	}
	v := readout
	v.Tune = true
	v.Offset = "+40 ms"
	v.OffsetChanged = true
	v.Misses = 3
	v.BeamOff = "Missed presents"
	bar := b.Image(size, v, panel.BarState{Focus: "subtitles", Hover: "seek", SeekFraction: .65, SeekTip: "15:40 · The crossing"})
	img := frame(false)
	rect.Min.Y = rect.Max.Y - bar.Rect.Dy()
	draw.Draw(img, rect, bar, image.Point{}, draw.Over)
	if err := writePNG(filepath.Join(dir, "final-states-crop.png"), img.SubImage(rect)); err != nil {
		return err
	}

	img = frame(false)
	r, toast := b.ToastImage(size, panel.Toast{Text: "beam off · missed present burst", Alarm: true})
	draw.Draw(img, r, toast, image.Point{}, draw.Over)
	if err := writePNG(filepath.Join(dir, "toast.png"), img); err != nil {
		return err
	}

	img = frame(false)
	bar = b.Image(size, readout, panel.BarState{})
	draw.Draw(img, panel.BarRect(size), bar, image.Point{}, draw.Over)
	r, menu := b.MenuImage(size, image.Pt(2490, 1120), []panel.MenuRow{
		{Label: "audio track", Submenu: true}, {Label: "subtitle track", Submenu: true},
		{Label: "look", Submenu: true}, {Label: "source fixes", Submenu: true},
		{Label: "turn beam off"}, {Label: "previous"}, {Label: "next"}, {Label: "close"},
	}, 0, 1)
	draw.Draw(img, r, menu, image.Point{}, draw.Over)
	return writePNG(filepath.Join(dir, "menu.png"), img)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: bar-preview OUTPUT_DIRECTORY")
		os.Exit(2)
	}
	if err := render(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
