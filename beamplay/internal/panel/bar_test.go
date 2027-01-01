package panel

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestPlaybackBarGeometryAndAlarmInk(t *testing.T) {
	b, err := NewPlaybackBar()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	size := image.Pt(3840, 2160)
	r := BarRect(size)
	if r != image.Rect(192, 1928, 3648, 2112) {
		t.Fatal(r)
	}
	for _, x := range []int{r.Min.X, r.Max.X - 1} {
		for _, y := range []int{r.Min.Y, r.Min.Y + 41} {
			id, f := BarHit(size, image.Pt(x, y))
			if id != "seek" || x == r.Min.X && f != 0 || x == r.Max.X-1 && f != 1 {
				t.Fatal(x, y, id, f)
			}
		}
	}
	has := func(img *image.RGBA, r image.Rectangle, c color.RGBA) bool {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if img.RGBAAt(x, y) == c {
					return true
				}
			}
		}
		return false
	}
	v := BarReadout{Title: "The Last Ferry", Timing: "23.976 fps → 96 Hz · 480p", Audio: "Japanese 1/2", Subtitles: "English · Dialogue 2/3", Shader: "SD 480", Position: .5, VolumePercent: 75}
	img := b.Image(size, v, BarState{})
	rest := slices.Clone(img.Pix)
	if has(img, img.Bounds(), sqAlarm) {
		t.Fatal("resting alarm")
	}
	v.Offset = "+40 ms"
	v.Tune = true
	v.Speed = "1.01×"
	v.Decoder = "vulkan"
	v.Fraction = "47/2"
	v.Sweeps = "8/3 fph"
	v.Fixes = "db df"
	img = b.Image(size, v, BarState{})
	if has(img, img.Bounds(), sqAlarm) {
		t.Fatal("ordinary change used alarm")
	}
	for y := 116; y < 182; y++ {
		start := img.PixOffset(grid(11), y)
		end := img.PixOffset(barWidth-1, y)
		if !slices.Equal(img.Pix[start:end], rest[start:end]) {
			t.Fatal("reserved flags shifted tracks, shader or volume")
		}
	}
	v.Misses = 2
	v.BeamOff = "missed presents"
	v.Fixes = "db! df"
	v.FixProblem = true
	img = b.Image(size, v, BarState{Focus: "audio"})
	for _, r := range []image.Rectangle{image.Rect(grid(4), 116, grid(5), 182), image.Rect(grid(2), 42, grid(10), 112), image.Rect(grid(5)+185, 116, grid(5)+244, 182)} {
		if !has(img, r, sqAlarm) {
			t.Fatal("missing alarm", r)
		}
	}
	if id, _ := BarHit(image.Pt(960, 540), image.Pt(690, 523)); id == "shader" {
		t.Fatal("hidden shader hit")
	}
}
