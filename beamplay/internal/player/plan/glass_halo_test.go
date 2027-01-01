package plan

import (
	"beamplay/internal/config"
	"beamplay/internal/look"
	"testing"
)

func TestGlassHaloPlan(t *testing.T) {
	base := loadTestConfig()
	base.Halation, base.HalationKernel = .025, "ring"
	meta := Metadata{Width: 720, Height: 480, SAR: Rate{8, 9}, FrameRate: Rate{24000, 1001}}
	build := func(c config.Config) Glass {
		t.Helper()
		v, err := BuildVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		return v.Setup.Glass
	}
	ring := build(base)
	for _, old := range []string{"gauss", "ring", "disc"} {
		c := base
		c.HalationKernel = old
		want := build(c)
		c.GlassThicknessMM, c.GlassPanelWidthMM = 26, 605
		if got := build(c); got != want || got.HalationGlass != nil {
			t.Fatalf("glass dimensions changed the %s plan: %+v", old, got)
		}
	}
	base.HalationKernel = "glass"
	glass := build(base)
	want := look.NewGlassHaloKernel(13, 597, 3840)
	if glass.HalationGlass == nil || *glass.HalationGlass != want {
		t.Fatalf("glass plan has kernel %+v, want %+v", glass.HalationGlass, want)
	}
	glass.HalationGlass, glass.HalationRing = nil, true
	if glass != ring {
		t.Fatalf("glass plan changed more than the profile: %+v versus %+v", glass, ring)
	}
	base.Halation = 0
	if got := build(base); got.Halation || got.HalationGlass != nil {
		t.Fatalf("zero halation builds a glass kernel: %+v", got)
	}
}
