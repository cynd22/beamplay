package osd

import (
	"image"
	"testing"
)

func TestOSDVisible(t *testing.T) {
	im := image.NewNRGBA64(image.Rect(0, 0, 320, 30))
	Draw(im, 2, 2, 2, "ESC QUITS  BEAM OFF", 30000)
	n := 0
	for y := 0; y < 30; y++ {
		for x := 0; x < 320; x++ {
			if im.NRGBA64At(x, y).R == 30000 {
				n++
			}
		}
	}
	if n < 200 {
		t.Fatal(n)
	}
}
