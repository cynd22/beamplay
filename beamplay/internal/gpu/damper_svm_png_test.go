package gpu

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"beamplay/internal/look"
)

// Opt-in look check (BEAMPLAY_LOOK_PNG=<dir>): a white field through the
// scanline and refresh passes with the RGB grille and two damper wires
// (damper.png, a 4:3 tube 960 px tall, 1:1 panel px), and grey edges
// through the horizontal spot pre-pass and scanlines without and with SVM
// 0.3 (svm-off.png, svm-on.png, 3x nearest zoom). Display gamma 2.2.
func TestOffscreenDamperSVMPNG(t *testing.T) {
	dir := os.Getenv("BEAMPLAY_LOOK_PNG")
	if dir == "" {
		t.Skip("set BEAMPLAY_LOOK_PNG=<dir> to write the damper/SVM PNGs")
	}
	d := device(t)
	write := func(name string, w, h, zoom int, px []float32) {
		img := image.NewRGBA(image.Rect(0, 0, w*zoom, h*zoom))
		for y := range h * zoom {
			for x := range w * zoom {
				i := ((y/zoom)*w + x/zoom) * 4
				g := func(v float32) uint8 {
					return uint8(math.Round(255 * math.Pow(math.Min(math.Max(float64(v), 0), 1), 1/2.2)))
				}
				img.Set(x, y, color.RGBA{g(px[i]), g(px[i+1]), g(px[i+2]), 255})
			}
		}
		path := filepath.Join(dir, name)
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
	// Damper wires: 480 lines at pitch 2 (a 960-row tube), 1280 wide.
	{
		const w, lines, pitch = 1280, 480, 2.0
		h := int(lines * pitch)
		src := texture(t, d, 720, lines, 32)
		pix := make([]float32, 720*lines*4)
		for i := range 720 * lines {
			v := float32(.85)
			if (i / 720) > lines*3/4 { // dark band at the bottom: wires invisible there
				v = .03
			}
			pix[4*i], pix[4*i+1], pix[4*i+2], pix[4*i+3] = v, v, v, 1
		}
		if err := src.UploadRGBA(pix); err != nil {
			t.Fatal(err)
		}
		blur, field, out := texture(t, d, w, lines, 32), texture(t, d, w, h, 32), texture(t, d, w, h, 32)
		if err := d.BlurHorizontalSpot(blur, src, .32*pitch*720/w, .32, .32); err != nil {
			t.Fatal(err)
		}
		if err := d.ScanlineSpot(field, blur, 0, 0, w, pitch, .32, .32, 0, [4]float32{}); err != nil {
			t.Fatal(err)
		}
		rows := look.DamperRows(2, 0, float64(h))
		p := RefreshParameters{Gain: 1, Mask: true, MaskSize: 2, MaskStrength: .5, MaskCut: .5, MaskType: look.MaskRGB, MaskStripe: 2, MaskCell: 4,
			DamperRows: [2]float32{float32(rows[0]), float32(rows[1])}, DamperStrength: look.DamperStrength}
		if err := d.Refresh(out, field, field, field, p); err != nil {
			t.Fatal(err)
		}
		px, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		write("damper.png", w, h, 1, px)
	}
	// SVM: bars of grey levels on dark grounds, 96 samples into 384 px.
	{
		const w, lines, ratio, pitch, zoom = 96, 24, 4, 4.5, 3
		pix := make([]float32, w*lines*4)
		for l := range lines {
			lo, hi := []float32{0, .05, .2}[l*3/lines], []float32{.6, .4, .8}[l*3/lines]
			for x := range w {
				v := lo
				if (x/12)%2 == 1 {
					v = hi
				}
				pix[(l*w+x)*4], pix[(l*w+x)*4+1], pix[(l*w+x)*4+2], pix[(l*w+x)*4+3] = v, v, v, 1
			}
		}
		src := texture(t, d, w, lines, 32)
		if err := src.UploadRGBA(pix); err != nil {
			t.Fatal(err)
		}
		pw, ph := w*ratio, int(lines*pitch)
		blur, field := texture(t, d, pw, lines, 32), texture(t, d, pw, ph, 32)
		for _, s := range []struct {
			name string
			svm  SVM
		}{{"svm-off.png", SVM{}}, {"svm-on.png", SVM{Strength: .3, Width: 2}}} {
			if err := d.BlurHorizontalSVM(blur, src, .42*pitch/ratio, .42, .30, s.svm); err != nil {
				t.Fatal(err)
			}
			if err := d.ScanlineSpot(field, blur, 0, 0, float32(pw), pitch, .42, .30, 0, [4]float32{}); err != nil {
				t.Fatal(err)
			}
			px, err := field.Readback()
			if err != nil {
				t.Fatal(err)
			}
			write(s.name, pw, ph, zoom, px)
		}
	}
}
