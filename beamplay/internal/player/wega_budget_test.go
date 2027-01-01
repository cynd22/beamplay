package player

import (
	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"os"
	"testing"
)

// The SD defaults and the WEGA shaders load, plan a 4:3 DVD on the 4K
// panel at peak 400, and keep the 0.95 x peak ceiling: the flash slot plus
// black lift plus the halo's peak never exceed it. Damper wires (off by default) and SVM
// add no term (they only remove or move light). Logs each one's max white.
func TestWegaAndDefaultsBudget(t *testing.T) {
	meta := media.Metadata{Width: 720, Height: 480, FrameRate: media.Rate{Num: 24000, Den: 1001}, SAR: media.Rate{Num: 8, Den: 9}, Color: media.Color{Primaries: "smpte170m"}}
	for _, name := range []string{"sd480", "pal576", "wega480", "wega576"} {
		text, err := os.ReadFile("../../presets/" + name + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		base := config.Default()
		base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
		c, err := config.Layer(base, string(text))
		if err != nil {
			t.Fatal(name, err)
		}
		if c.DamperWires != 0 { // off in every preset to avoid distracting lines
			t.Fatalf("%s: damper wires %d, want 0", name, c.DamperWires)
		}
		wega := name[:4] == "wega"
		if wega != (c.SVM > 0) || c.MaskType != "mg" || wega != (c.MaskSize == 2) || wega != (c.TubePrimaries == "trinitron") {
			t.Fatalf("%s: svm %g mask %s size %g primaries %s", name, c.SVM, c.MaskType, c.MaskSize, c.TubePrimaries)
		}
		// The 576-line shaders plan the 480-line disc too, and a PAL one.
		v, err := planVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(name, err)
		}
		if c.TubeLines == 576 {
			pal := meta
			pal.Height, pal.SAR = 576, media.Rate{Num: 16, Den: 15}
			vp, err := planVariant(c, pal, 3840, 2160)
			if err != nil {
				t.Fatal(name, err)
			}
			if vp.scanTransmission != v.scanTransmission || vp.maskTransmission != v.maskTransmission || vp.white != v.white {
				t.Fatalf("%s: budget terms differ between a 480 and a 576 file", name)
			}
		}
		if wega && v.setup.SVM.Strength == 0 {
			t.Fatalf("%s: svm not planned", name)
		}
		b, err := budget.Compute(budget.Request{WhiteNits: c.WhiteNits, PeakNits: c.PeakNits, Gain: c.Gain, MaskTransmission: v.maskTransmission, ScanlineTransmission: v.scanTransmission, WhiteLuminance: v.white,
			SteadyNits: c.BlackLift, SteadyFraction: c.Halation, HaloStrobe: c.HalationStrobe, HaloMask: c.HalationMask})
		if err != nil {
			t.Fatal(name, err)
		}
		if total := b.SlotNits + c.BlackLift + b.HaloPeakNits; total > b.CeilingNits*(1+1e-12) {
			t.Fatalf("%s: slot %g + lift + halo peak %g = %g over the ceiling %g", name, b.SlotNits, b.HaloPeakNits, total, b.CeilingNits)
		}
		t.Logf("%s: max white %.0f nits (asks %.0f), mask transmission %.3f, stripe %g px", name, b.WhiteNits, c.WhiteNits, v.maskTransmission, v.maskStripe)
	}
}
