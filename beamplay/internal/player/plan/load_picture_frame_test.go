package plan

import (
	"beamplay/internal/config"
	"testing"
)

// The refresh shader uses PictureFrame to clip light to the actual picture.
// Loading between two wide sources can keep the same tube rectangle while
// changing letterbox bars, so the render owner must adopt the new frame.
func TestLoadUpdatesPictureFrame(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 480
	wide := Metadata{Width: 1920, Height: 1080, SAR: Rate{1, 1}, FrameRate: Rate{24, 1}, Color: Color{Primaries: "bt709"}}
	scope := wide
	scope.Height = 800
	a, err := BuildVariant(c, wide, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildVariant(c, scope, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if a.Setup.Rect != b.Setup.Rect || a.Setup.PictureFrame() == b.Setup.PictureFrame() {
		t.Fatal("fixture must keep tube rectangle but change picture frame")
	}
	for _, pair := range [][2]Variant{{a, b}, {b, a}} {
		if change := RenderPlanChange([]Variant{pair[0]}, []Variant{pair[1]}, wide, scope); change == "" {
			t.Fatalf("load skips render update: old picture frame=%v, new=%v; reverse load clips the new picture to the old letterbox", a.Setup.PictureFrame(), b.Setup.PictureFrame())
		}
	}
}
