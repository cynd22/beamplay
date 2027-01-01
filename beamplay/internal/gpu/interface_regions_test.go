package gpu

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestInterfaceRegionsProtectSubtitles(t *testing.T) {
	d := device(t)
	in, past, out := texture(t, d, 40, 24, 32), texture(t, d, 40, 24, 32), texture(t, d, 40, 24, 32)
	in.Clear(.45, .3, .7, 1)
	past.Clear(.45, .3, .7, 1)
	p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Encode: true, Dither: true, ReferenceNits: 270, PeakNits: 400, SlotNits: 280}
	render := func() []float32 {
		t.Helper()
		if err := d.Refresh(out, in, past, in, p); err != nil {
			t.Fatal(err)
		}
		pixels, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		return pixels
	}
	before := render()
	main, menu, toast := image.Rect(5, 21, 9, 24), image.Rect(6, 12, 10, 16), image.Rect(28, 2, 33, 4)
	atlas := image.NewRGBA(image.Rect(0, 0, 5, 9))
	atlas.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	atlas.SetRGBA(0, 3, color.RGBA{0, 255, 0, 255})
	atlas.SetRGBA(0, 7, color.RGBA{0, 0, 255, 255})
	if err := d.SetInterfaceRegions(atlas, main, menu, toast); err != nil {
		t.Fatal(err)
	}
	composed := render()
	for i := 0; i < len(before); i += 4 {
		at := image.Pt(i/4%40, i/4/40)
		old, got := before[i:i+4], composed[i:i+4]
		var channel int
		switch at {
		case main.Min:
			channel = 0
		case menu.Min:
			channel = 1
		case toast.Min:
			channel = 2
		default:
			if !slices.Equal(old, got) {
				t.Fatalf("pixel %v changed outside ink", at)
			}
			continue
		}
		if got[channel] == 0 || got[(channel+1)%3] != 0 || got[(channel+2)%3] != 0 {
			t.Fatalf("atlas pixel %v did not use layer %d: %v", at, channel, got)
		}
	}
	past.SetSubtitleTop(2)
	blocked := render()
	off := 4 * (toast.Min.Y*40 + toast.Min.X)
	copy(composed[off:off+4], before[off:off+4])
	if !slices.Equal(blocked, composed) {
		t.Fatal("top subtitle from picture history failed to suppress only the toast")
	}
	if err := d.SetInterfaceRegions(atlas.SubImage(image.Rect(0, 7, 5, 9)).(*image.RGBA),
		image.Rectangle{}, image.Rectangle{}, toast); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(render(), before) {
		t.Fatal("a covered toast alone did not use the hidden path")
	}
	if err := d.SetInterface(nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(render(), before) {
		t.Fatal("hiding the atlas changed picture pixels")
	}
}
