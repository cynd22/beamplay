package plan

import (
	"beamplay/internal/clock"
	"beamplay/internal/signal"
	"math"
	"strings"
	"testing"
)

// Picture plans must preserve light-budget inputs, physical window bounds
// and native-size fallbacks, including exact calibration limits.
func TestBloomNarrowsDarkSpot(t *testing.T) {
	c := loadTestConfig()
	c.BeamSigma, c.BeamBloom = .4, .1
	v, err := BuildVariant(c, Metadata{Width: 720, Height: 480, SAR: Rate{1, 1}, FrameRate: Rate{24, 1}}, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v.Setup.SigmaWhite-.4) <= 1e-12) || !(math.Abs(v.Setup.SigmaDark-.3) <= 1e-12) {
		t.Fatalf("white sigma %g dark %g, want 0.4 and 0.3 lines", v.Setup.SigmaWhite, v.Setup.SigmaDark)
	}
}

func TestBloomBudgetUsesWhiteSpot(t *testing.T) {
	c := loadTestConfig()
	c.BeamSigma, c.BeamBloom = .4, .1
	meta := Metadata{Width: 720, Height: 480, SAR: Rate{1, 1}, FrameRate: Rate{24, 1}}
	withBloom, err := BuildVariant(c, meta, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	c.BeamBloom = 0
	withoutBloom, err := BuildVariant(c, meta, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	// Bloom changes the dark spot only. The brightest scanline's width
	// and mean transmission, which determine the budget, stay the same.
	if withBloom.ScanTransmission != withoutBloom.ScanTransmission ||
		withBloom.Setup.Glass.ScanTransmission != withoutBloom.Setup.Glass.ScanTransmission {
		t.Fatalf("bloom changed white transmission from %g to %g", withoutBloom.ScanTransmission, withBloom.ScanTransmission)
	}
}

// Changing any transmission, luminance or mask geometry input triggers
// adoption of a new light budget.
func TestEveryLightBudgetInputTriggersAdoption(t *testing.T) {
	base := Variant{ScanTransmission: .8, White: .9, MaskType: 0, MaskTransmission: .75, MaskStripe: 2, MaskCell: 4}
	meta := Metadata{FrameRate: Rate{24, 1}}
	for _, tc := range []struct {
		name   string
		change func(*Variant)
	}{
		{"scanline transmission", func(v *Variant) { v.ScanTransmission = .7 }},
		{"white luminance", func(v *Variant) { v.White = .8 }},
		{"mask type", func(v *Variant) { v.MaskType = 1 }},
		{"mask transmission", func(v *Variant) { v.MaskTransmission = .6 }},
		{"stripe width", func(v *Variant) { v.MaskStripe = 3 }},
		{"cell height", func(v *Variant) { v.MaskCell = 6 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := base
			tc.change(&next)
			if reason := RenderPlanChange([]Variant{base}, []Variant{next}, meta, meta); !strings.HasPrefix(reason, "light budget") {
				t.Fatalf("changed %s did not trigger light-budget adoption: %q", tc.name, reason)
			}
		})
	}
}

// Native/pixel windows and overscan clipping produce hand-calculated physical
// light bounds, including left/top offsets.
func TestPictureFrameUsesWindowAndClip(t *testing.T) {
	rc := signal.Rect{Left: -20, Top: -10, Width: 1200, Height: 900, Pitch: 3,
		ClipLeft: 0, ClipTop: 0, ClipWidth: 1160, ClipHeight: 880}
	for _, tc := range []struct {
		name string
		sp   PictureSetup
		want [4]float32
	}{
		{"scan window", PictureSetup{Rect: rc, Scanlines: true, Samples: 400, Lines: 300,
			Window: signal.Window{Left: 10, Top: 20, Width: 380, Height: 260}}, [4]float32{10, 50, 1150, 830}},
		{"scan overscan", PictureSetup{Rect: rc, Scanlines: true, Samples: 400, Lines: 300,
			Window: signal.Window{Width: 400, Height: 300}}, [4]float32{0, 0, 1160, 880}},
		{"pixel window", PictureSetup{Rect: rc,
			Window: signal.Window{Left: 30, Top: 60, Width: 1140, Height: 780}}, [4]float32{10, 50, 1150, 830}},
		{"no window", PictureSetup{Rect: rc}, [4]float32{0, 0, 1160, 880}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.sp.PictureFrame(); got != tc.want {
				t.Fatalf("picture's physical light bounds %v, want %v", got, tc.want)
			}
		})
	}
}

// Calibration accepts a legal 0.4% panel slowdown.
func TestCalibrationUsesFullTolerance(t *testing.T) {
	for _, target := range []float64{96, 120} {
		p, err := CalibrationCadence(239.04, target)
		if err != nil || !p.Beam || !(math.Abs(p.CRTHz-target*.996) <= 1e-12) {
			t.Fatalf("calibration target %g at legal -0.4%%: %+v, %v", target, p, err)
		}
	}
}

// An empty rectangle has no blur width.
func TestAutoSigmaForEmptyRectangleIsZero(t *testing.T) {
	sp := PictureSetup{Samples: 720, Rect: signal.Rect{Pitch: 4}}
	if got := sp.NativeHSigma(-1, .32); got != 0 {
		t.Fatalf("no rectangle to blur: sigma %g, want 0", got)
	}
}

// Omitted native/window sizes fall back correctly; zero iterations disable
// deband.
func TestOptionalSizesAndDisabledDeband(t *testing.T) {
	sp := PictureSetup{Rect: signal.Rect{Width: 800, Height: 600}, Lines: 480, Scanlines: true}
	if got := sp.NativeWidth(); got != 800 {
		t.Errorf("omitted native width: %d, want rectangle width 800", got)
	}
	if w, h := SubtitleSize(sp); w != 800 || h != 480 {
		t.Errorf("no window: subtitles %dx%d, want native width and tube lines", w, h)
	}
	if (Deband{}).On() || !(Deband{Iterations: 1}).On() {
		t.Error("deband needs at least one iteration")
	}
}

func TestIncompleteWindowAndNativeSizeFallbacks(t *testing.T) {
	rc := signal.Rect{Left: 100, Top: 50, Width: 800, Height: 600, Pitch: 2,
		ClipLeft: 100, ClipTop: 50, ClipWidth: 800, ClipHeight: 600}
	for _, window := range []signal.Window{{Height: 200}, {Width: 200}} {
		sp := PictureSetup{Rect: rc, Samples: 400, Lines: 300, Scanlines: true, Window: window}
		if got := sp.PictureFrame(); got != [4]float32{100, 50, 900, 650} {
			t.Errorf("incomplete window %+v must use whole rectangle: %v", window, got)
		}
		if w, h := SubtitleSize(sp); w != 400 || h != 300 {
			t.Errorf("incomplete window %+v must use native subtitle size: %dx%d", window, w, h)
		}
	}
	for _, size := range [][2]int{{0, 300}, {400, 0}} {
		sp := PictureSetup{Rect: rc, Samples: size[0], Lines: size[1], Scanlines: true,
			Window: signal.Window{Left: 10, Top: 20, Width: 780, Height: 560}}
		// Without both native dimensions, the window uses panel pixels.
		if got := sp.PictureFrame(); got != [4]float32{110, 70, 890, 630} {
			t.Errorf("incomplete native size %v: pixel window became %v", size, got)
		}
	}
}

// Wires and glass use the whole face if no clip is supplied.
func TestLookWithoutClipUsesWholeTubeFace(t *testing.T) {
	c := loadTestConfig()
	c.DamperWires, c.Diffusion, c.Halation, c.HalationRadius = 1, .1, .1, .05
	v := Variant{ScanTransmission: 1, Setup: PictureSetup{Rect: signal.Rect{Left: 100, Top: 50, Width: 800, Height: 600}}}
	if err := planLook(&v, c, Metadata{Color: Color{Primaries: "bt709"}}); err != nil {
		t.Fatal(err)
	}
	if v.DamperRows != [2]float32{350, -1e4} || v.Setup.Glass.DiffusionSigma != .6 || v.Setup.Glass.HalationSigma != 3.75 {
		t.Fatalf("omitted clip lost the 600-row face: wires=%v glass=%+v", v.DamperRows, v.Setup.Glass)
	}
}

// Include both +/-0.5% endpoints and reject values beyond them.
func TestCalibrationRelativeToleranceBoundaries(t *testing.T) {
	for _, target := range []float64{96, 120} {
		for _, panel := range []float64{238.8, 241.2} {
			p, err := CalibrationCadence(panel, target)
			if err != nil || !p.Beam || !(math.Abs(p.CRTHz-target*panel/240) <= 1e-12) {
				t.Errorf("target %g panel %g at +/-0.5%% boundary: %+v, %v", target, panel, p, err)
			}
		}
		for _, panel := range []float64{238.79, 241.21} {
			if p, err := CalibrationCadence(panel, target); err == nil || p.Beam {
				t.Errorf("target %g panel %g beyond tolerance accepted: %+v, %v", target, panel, p, err)
			}
		}
	}
}

// Include the representable exact lower tube-rate floor.
func TestCalibrationIncludesExactLowerFloor(t *testing.T) {
	const floor = 96 * (1 - clock.SpeedTolerance)
	panel := float64(240 * (1 - clock.SpeedTolerance))
	for _, hz := range []float64{panel, math.Nextafter(panel, 0), math.Nextafter(panel, math.Inf(1))} {
		if hz/2.5 != float64(floor) {
			continue
		}
		p, err := CalibrationCadence(hz, 96)
		if err != nil || !p.Beam || p.CRTHz != float64(floor) {
			t.Fatalf("included lower tube-rate floor at panel %.17g: %+v, %v", hz, p, err)
		}
		return
	}
	t.Fatal("fixture could not reach the exact floating-point lower floor")
}
