package panel

import (
	"image"
	"testing"

	"beamplay/internal/config"
)

func TestFontRasterAndFallback(t *testing.T) {
	for _, path := range []string{"", t.TempDir() + "/missing.otf"} {
		f, err := New(nil, 1920, 1080, path)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 350, 52))
		f.label(img, 0, 35, 300, "Grille · 0.25", ink)
		shades := map[uint8]bool{}
		for i := 3; i < len(img.Pix); i += 4 {
			shades[img.Pix[i]] = true
		}
		if len(shades) < 10 {
			t.Errorf("%s: only %d alpha levels", path, len(shades))
		}
		f.Close()
	}
}

func TestScrollAndPointerControls(t *testing.T) {
	rows := make([]Row, 70)
	for i := range rows {
		rows[i] = Row{Key: &config.Key{Kind: "float"}, Fraction: .5}
	}
	f, err := New(rows, 800, 600, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Move(69)
	if f.first+f.visible != 70 {
		t.Fatal("last setting not visible")
	}
	f.Move(-100)
	if f.first != 0 || f.Selected != 0 {
		t.Fatal("top not restored")
	}
	at := image.Pt(f.width-5*f.unit, f.listTop+f.rowH+f.unit)
	_, edit := f.Pointer(PointerEvent{Kind: Press, Point: at})
	if f.Selected != 1 || edit.Step != 1 {
		t.Fatalf("step click: row %d, %+v", f.Selected, edit)
	}
	track := f.slider(f.listTop)
	_, edit = f.Pointer(PointerEvent{Kind: Press, Point: track.Max.Sub(image.Pt(1, 1))})
	if edit.Slider == nil || *edit.Slider != 1 || f.Selected != 0 {
		t.Fatal("slider endpoint", edit)
	}
	rows[0].Reason = "Fixed during playback."
	_, edit = f.Pointer(PointerEvent{Kind: Press, Point: track.Min})
	if edit.Slider != nil || edit.Step != 0 {
		t.Fatal("read-only slider accepted input")
	}
	rows[1] = Row{Key: &config.Key{Kind: "bool"}, Value: "true", Fraction: -1}
	_, edit = f.Pointer(PointerEvent{Kind: Press, Point: image.Pt(f.width/2+1, at.Y)})
	if edit.Step != -1 {
		t.Fatal("toggle click", edit)
	}
	if changed, _ := f.Pointer(PointerEvent{Kind: Wheel, Point: at, Wheel: -1}); !changed || f.Selected != 2 {
		t.Fatal("wheel failed")
	}
	f.Pointer(PointerEvent{Kind: Leave})
	if f.pointer.X >= 0 {
		t.Fatal("pointer stayed on image")
	}
	img := f.Image()
	if img.Bounds().Max != f.Size() || img.RGBAAt(0, 0) != lineColor {
		t.Fatal("clipped box or incorrect bitmap size")
	}
}
