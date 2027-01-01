package gpu

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Opt-in look check (BEAMPLAY_SPOT_PNG=<dir>): renders grey bands at a few
// linear levels through the horizontal spot pre-pass and the scanline pass
// (pitch 4.5, 720 samples into a 4x wider picture) for a fixed beam and the
// two bloom settings, and writes each as a PNG (display gamma 2.2, 3x
// nearest zoom). Bloom should show gaps between dark lines and nearly merged
// bright lines.
func TestOffscreenSpotPNG(t *testing.T) {
	dir := os.Getenv("BEAMPLAY_SPOT_PNG")
	if dir == "" {
		t.Skip("set BEAMPLAY_SPOT_PNG=<dir> to write the scanline look PNGs")
	}
	d := device(t)
	const w, lines, ratio, zoom = 48, 30, 4, 3
	const pitch = 4.5
	levels := []float32{.02, .05, .12, .25, .5, .8, 1}
	pix := make([]float32, w*lines*4)
	for l := 0; l < lines; l++ {
		v := levels[min(l*len(levels)/lines, len(levels)-1)]
		for x := 0; x < w; x++ {
			c := v
			if x >= w*3/4 && x%2 == 1 { // fine vertical detail at the right
				c = 0
			}
			pix[(l*w+x)*4+0], pix[(l*w+x)*4+1], pix[(l*w+x)*4+2], pix[(l*w+x)*4+3] = c, c, c, 1
		}
	}
	src := texture(t, d, w, lines, 32)
	if err := src.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	pw, ph := w*ratio, int(lines*pitch)
	blur, field := texture(t, d, pw, lines, 32), texture(t, d, pw, ph, 32)
	for _, b := range []struct {
		name   string
		sw, sd float32
	}{{"fixed-032", .32, .32}, {"bloom-medium-042-030", .42, .30}, {"bloom-strong-046-028", .46, .28}} {
		// Auto round spot: sigma x pitch panel px in the 4x picture.
		h := b.sw * pitch / ratio
		if err := d.BlurHorizontalSpot(blur, src, h, b.sw, b.sd); err != nil {
			t.Fatal(err)
		}
		if err := d.ScanlineSpot(field, blur, 0, 0, float32(pw), pitch, b.sw, b.sd, 0, [4]float32{}); err != nil {
			t.Fatal(err)
		}
		got, err := field.Readback()
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewGray(image.Rect(0, 0, pw*zoom, ph*zoom))
		for y := 0; y < ph*zoom; y++ {
			for x := 0; x < pw*zoom; x++ {
				v := float64(got[((y/zoom)*pw+x/zoom)*4])
				img.SetGray(x, y, color.Gray{uint8(math.Round(255 * math.Pow(math.Min(math.Max(v, 0), 1), 1/2.2)))})
			}
		}
		path := filepath.Join(dir, fmt.Sprintf("spot-%s.png", b.name))
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(f, img); err == nil {
			err = f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
	}
}
