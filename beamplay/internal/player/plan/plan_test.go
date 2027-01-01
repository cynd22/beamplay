package plan

import (
	"beamplay/internal/config"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"math"
	"os"
	"strings"
	"testing"
)

// DESIGN.md: "The chosen model treats all sources as DVD sources".
// An SD look puts every source on a 4:3 or a
// 16:9 tube with tube_lines lines and 720 samples across it; scope pictures
// are letterboxed in lines, narrower ones pillarboxed in samples.
func TestDVDTube(t *testing.T) {
	const w, h = 3840, 2160
	src := func(width, height int, sar Rate) Metadata {
		return Metadata{Width: width, Height: height, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: sar, Color: Color{Primaries: "bt709"}}
	}
	one := Rate{Num: 1, Den: 1}
	for _, tc := range []struct {
		name   string
		meta   Metadata
		Lines  int
		tube   float64
		Window signal.Window // in the 720 x lines tube image
	}{
		{"4:3 DVD", src(720, 480, Rate{Num: 8, Den: 9}), 480, signal.Tube43, win(0, 0, 720, 480)},
		{"16:9 anamorphic DVD", src(720, 480, Rate{Num: 32, Den: 27}), 480, signal.Tube169, win(0, 0, 720, 480)},
		{"1080p 16:9 Blu-ray", src(1920, 1080, one), 480, signal.Tube169, win(0, 0, 720, 480)},
		// 2.4:1 stored cropped: 480 x (16/9)/2.4 = 355.6 lines, 62 black above.
		{"cropped 1920x800 scope", src(1920, 800, one), 480, signal.Tube169, win(0, 62, 720, 356)},
		{"cropped 1920x800 scope, PAL", src(1920, 800, one), 576, signal.Tube169, win(0, 74, 720, 427)},
		{"1.85 (1998x1080)", src(1998, 1080, one), 480, signal.Tube169, win(0, 9, 720, 461)},
		{"PAL 4:3 DVD", src(720, 576, Rate{Num: 16, Den: 15}), 576, signal.Tube43, win(0, 0, 720, 576)},
		{"PAL 16:9 DVD", src(720, 576, Rate{Num: 64, Den: 45}), 576, signal.Tube169, win(0, 0, 720, 576)},
		// An NTSC disc on a PAL tube: its 480 lines resampled to 576,
		// as a DVD player set to PAL output does; the shape is kept.
		{"NTSC 4:3 DVD, PAL", src(720, 480, Rate{Num: 8, Den: 9}), 576, signal.Tube43, win(0, 0, 720, 576)},
		{"NTSC 16:9 DVD, PAL", src(720, 480, Rate{Num: 32, Den: 27}), 576, signal.Tube169, win(0, 0, 720, 576)},
		// A 2.4:1 NTSC file cropped to 720x356 anamorphic: 356 lines on the
		// NTSC tube, the same picture height on PAL's (427 of 576).
		{"cropped 720x356 NTSC scope", src(720, 356, Rate{Num: 32, Den: 27}), 480, signal.Tube169, win(0, 62, 720, 356)},
		{"cropped 720x356 NTSC scope, PAL", src(720, 356, Rate{Num: 32, Den: 27}), 576, signal.Tube169, win(0, 74, 720, 427)},
		// A small file on an NTSC tube is resampled up the same way.
		{"320x240 on 480", src(320, 240, one), 480, signal.Tube43, win(0, 0, 720, 480)},
		// Narrower than the tube: pillarboxed in samples.
		{"1.66 (1792x1080)", src(1792, 1080, one), 480, signal.Tube169, win(24, 0, 672, 480)},
		{"1.19 (1286x1080)", src(1286, 1080, one), 480, signal.Tube43, win(38, 0, 643, 480)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, tc.Lines
			v, err := BuildVariant(c, tc.meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.Setup
			if !sp.Scanlines || sp.Lines != tc.Lines || sp.NativeWidth() != 720 {
				t.Fatalf("tube image %dx%d scanlines %t", sp.NativeWidth(), sp.Lines, sp.Scanlines)
			}
			// The tube's shape and placement on the panel: integer pitch,
			// centred, the tube's aspect (not the picture's).
			rc := sp.Rect
			pitch := math.Floor(float64(h) / float64(tc.Lines))
			if rc.Pitch != pitch || rc.Height != int(pitch)*tc.Lines || math.Abs(float64(rc.Width)/float64(rc.Height)-tc.tube) > 1e-3 ||
				rc.Left != (w-rc.Width)/2 || rc.Top != (h-rc.Height)/2 {
				t.Fatalf("tube rect %+v, want %.4f:1 at pitch %g", rc, tc.tube, pitch)
			}
			// Black lift and the bars are framed by the tube, not the picture.
			if rc.ClipLeft != rc.Left || rc.ClipTop != rc.Top || rc.ClipWidth != rc.Width || rc.ClipHeight != rc.Height {
				t.Fatalf("clip is not the tube: %+v", rc)
			}
			if sp.Window != tc.Window {
				t.Fatalf("picture window %+v, want %+v", sp.Window, tc.Window)
			}
			// Bars are centred: the extra line/sample goes below/right.
			if top, bottom := sp.Window.Top, sp.Lines-sp.Window.Top-sp.Window.Height; bottom-top < 0 || bottom-top > 1 {
				t.Fatalf("letterbox %d above, %d below", top, bottom)
			}
			if sw, sh := SubtitleSize(sp); sw != tc.Window.Width || sh != tc.Window.Height {
				t.Fatalf("subtitle frame %dx%d, want the picture window", sw, sh)
			}
			if want := float64(tc.Window.Width) / float64(tc.meta.Width); math.Abs(sp.HScale-want) > 1e-12 {
				t.Fatalf("hScale %g, want %g", sp.HScale, want)
			}
		})
	}
}

// The same cropped scope file on a 16:9 tube: the integer pitch now comes
// from the tube's 576 lines on the panel (3, not today's 2 on the picture).
func TestDVDTubeScopePitch(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 576
	v, err := BuildVariant(c, Metadata{Width: 1920, Height: 800, FrameRate: Rate{Num: 24, Den: 1}, SAR: Rate{Num: 1, Den: 1}}, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if rc := v.Setup.Rect; rc.Pitch != 3 || rc.Width != 3072 || rc.Height != 1728 {
		t.Fatalf("tube %+v, want 3072x1728 at pitch 3 (research §5)", rc)
	}
}

// HD looks (tube_lines 0) keep the source's own shape and the whole image.
func TestHDLookKeepsSourceShape(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	for _, m := range []Metadata{
		{Width: 1920, Height: 800, FrameRate: Rate{Num: 24, Den: 1}, SAR: Rate{Num: 1, Den: 1}},
		{Width: 720, Height: 480, FrameRate: Rate{Num: 24, Den: 1}, SAR: Rate{Num: 8, Den: 9}},
	} {
		v, err := BuildVariant(c, m, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		sp := v.Setup
		dar := float64(m.Width) * m.SAR.Float64() / float64(m.Height)
		if math.Abs(float64(sp.Rect.Width)/float64(sp.Rect.Height)-dar) > 2e-3 {
			t.Fatalf("%dx%d: rect %+v is not the source's %.3f:1", m.Width, m.Height, sp.Rect, dar)
		}
		if want := (signal.Window{Width: sp.NativeWidth(), Height: sp.Lines}); sp.Scanlines && sp.Window != want {
			t.Fatalf("window %+v, want the whole image %+v", sp.Window, want)
		} else if !sp.Scanlines && sp.Window != (signal.Window{Width: sp.Rect.Width, Height: sp.Rect.Height}) {
			t.Fatalf("window %+v, want the whole rect %+v", sp.Window, sp.Rect)
		}
	}
}

// the signal pass's bandwidth is per 720 samples across the tube, so
// a 720-wide DVD and a 1920-wide Blu-ray get the same blur per picture
// width, for S-video and composite, with and without tube samples.
func TestSignalBlurPerPictureWidth(t *testing.T) {
	dvd := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 32, Den: 27}, Color: Color{Primaries: "smpte170m"}}
	bd := Metadata{Width: 1920, Height: 1080, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 1, Den: 1}, Color: Color{Primaries: "bt709"}}
	for _, link := range []string{"svideo", "composite"} {
		for _, samples := range []int{config.TubeSamplesAuto, 0} {
			// Sigma in texels of the pass's texture, per picture width
			// (the window spans the picture inside it).
			perWidth := func(m Metadata) [3]float64 {
				c := config.Default()
				c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines, c.VideoLink, c.TubeSamples = 240, 400, 270, 480, link, samples
				v, err := BuildVariant(c, m, 3840, 2160)
				if err != nil {
					t.Fatal(err)
				}
				sp := v.Setup
				if sp.SourceWidth != look.LineSamples {
					t.Fatalf("%s: sourceWidth %d, want %d", link, sp.SourceWidth, look.LineSamples)
				}
				scale := float64(sp.NativeWidth()) / float64(sp.SourceWidth) // gpu.LookSignal's
				s := sp.Signal
				return [3]float64{s.SigmaY * scale / float64(sp.Window.Width), s.SigmaI * scale / float64(sp.Window.Width), s.SigmaQ * scale / float64(sp.Window.Width)}
			}
			a, b := perWidth(dvd), perWidth(bd)
			for i := range a {
				if math.Abs(a[i]-b[i]) > 1e-12*math.Abs(a[i]) {
					t.Fatalf("%s samples %d: blur per picture width DVD %v, Blu-ray %v", link, samples, a, b)
				}
			}
			if samples == config.TubeSamplesAuto && link == "svideo" {
				// 720 texels across the tube: the design values unscaled.
				if got := a[1] * 720; math.Abs(got-look.SigmaI) > 1e-12 {
					t.Fatalf("sigma_I %g texels, want %g", got, look.SigmaI)
				}
			}
		}
	}
}

// H SOFTNESS is in source pixels and scales by the native
// picture's width ratio; a 320x240 source on 4K (ratio 9) at the 2.0
// maximum asked BlurHorizontal for sigma 18 (limit 16), a fatal error.
func TestPlanVariantClampsHorizontalSigma(t *testing.T) {
	meta := Metadata{Width: 320, Height: 240, FrameRate: Rate{Num: 30000, Den: 1001}, SAR: Rate{Num: 1, Den: 1}}
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.BeamHSigma, c.TubeSamples = 240, 400, 270, 2, 0
	v, err := BuildVariant(c, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Setup.Scanlines || v.Setup.HScale <= 8 {
		t.Fatalf("fixture does not reach the limit: %+v", v.Setup)
	}
	if v.Setup.HSigma > 16 || v.Setup.HSigma <= 0 {
		t.Fatalf("hSigma %g outside (0, 16]", v.Setup.HSigma)
	}
}

// the default spot is round and the default picture is Rec. 601's 720
// samples per line: at 480 lines on 2160 rows (pitch 4.5) the white beam's
// sigma 0.32 line is 1.44 panel px; in the 720-wide native picture of a
// 2880-px 4:3 picture that is 0.36 texel. tube_samples 0 keeps panel width
// (1.44 texels); beam_h_sigma 0 is the old sharp spot.
func TestAutoRoundSpotAndTubeSamples(t *testing.T) {
	meta := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 8, Den: 9}}
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.ScanlineFit = 240, 400, 270, "fill"
	v, err := BuildVariant(c, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	sp := v.Setup
	if sp.Rect.Pitch != 4.5 || sp.NativeWidth() != 720 || math.Abs(sp.HSigma-.32*4.5*720/float64(sp.Rect.Width)) > 1e-9 || math.Abs(sp.HScale-1) > 1e-12 {
		t.Fatalf("auto: rect %+v native %d hSigma %g hScale %g", sp.Rect, sp.NativeWidth(), sp.HSigma, sp.HScale)
	}
	if !sp.HSpot { // auto follows the vertical spot's bloom
		t.Fatal("auto horizontal spot is not brightness-dependent")
	}
	if w, h := SubtitleSize(sp); w != 720 || h != 480 {
		t.Fatalf("subtitles at %dx%d", w, h)
	}
	t.Logf("picture %d px wide, native %d, round spot %.3f texels (%.2f px)", sp.Rect.Width, sp.NativeWidth(), sp.HSigma, sp.HSigma*float64(sp.Rect.Width)/720)
	c.TubeSamples = 0
	if v, _ = BuildVariant(c, meta, 3840, 2160); v.Setup.NativeWidth() != v.Setup.Rect.Width || math.Abs(v.Setup.HSigma-.32*4.5) > 1e-9 {
		t.Fatalf("samples off: %+v", v.Setup)
	}
	c.BeamHSigma = 0
	if v, _ = BuildVariant(c, meta, 3840, 2160); v.Setup.HSigma != 0 || v.Setup.HSpot {
		t.Fatalf("explicit 0: %g", v.Setup.HSigma)
	}
	c.BeamHSigma, c.TubeSamples = .5, 360
	if v, _ = BuildVariant(c, meta, 3840, 2160); v.Setup.NativeWidth() != 360 || math.Abs(v.Setup.HSigma-.25) > 1e-9 {
		t.Fatalf("explicit .5 source px at 360 Samples: %+v", v.Setup)
	}
	// No scanlines (HD): the picture goes straight to the field.
	c = config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	hd := Metadata{Width: 1920, Height: 1080, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 1, Den: 1}}
	if v, _ = BuildVariant(c, hd, 3840, 2160); v.Setup.Scanlines || v.Setup.NativeWidth() != v.Setup.Rect.Width {
		t.Fatalf("HD: %+v", v.Setup)
	}
	sp2 := sp
	sp2.Samples = 640
	if TextureLayoutChanged([]PictureSetup{sp}, []PictureSetup{sp}) || !TextureLayoutChanged([]PictureSetup{sp}, []PictureSetup{sp2}) {
		t.Fatal("a sample-count change must (and only it) reallocate the native picture")
	}
}

// Damper wires sit at 1/3 and 2/3 (or the middle) of the tube's face: the
// 4:3 or 16:9 DVD tube, not the panel or the letterboxed picture inside it.
// A wire over a letterbox bar lands in the bar, where the picture is black
// (and the output PQ 0, TestDVDTubeBarsArePQZero), so it shows nothing.
func TestDamperRowsFollowTheTube(t *testing.T) {
	const w, h = 3840, 2160
	one := Rate{Num: 1, Den: 1}
	src := func(width, height int, sar Rate) Metadata {
		return Metadata{Width: width, Height: height, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: sar, Color: Color{Primaries: "bt709"}}
	}
	for _, tc := range []struct {
		name  string
		meta  Metadata
		Lines int
		fit   string
		tube  float64
	}{
		{"4:3 DVD", src(720, 480, Rate{Num: 8, Den: 9}), 480, "fill", signal.Tube43},
		{"16:9 DVD", src(720, 480, Rate{Num: 32, Den: 27}), 480, "fill", signal.Tube169},
		{"scope letterboxed", src(1920, 800, one), 480, "fill", signal.Tube169},
		{"PAL 4:3 integer", src(720, 576, Rate{Num: 16, Den: 15}), 576, "integer", signal.Tube43},
		{"overscan 4:3", src(720, 480, Rate{Num: 8, Den: 9}), 480, "overscan", signal.Tube43},
	} {
		for _, wires := range []int{1, 2} {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines, c.ScanlineFit = 240, 400, 270, tc.Lines, tc.fit
			c.DamperWires = wires
			v, err := BuildVariant(c, tc.meta, w, h)
			if err != nil {
				t.Fatal(tc.name, err)
			}
			rc := v.Setup.Rect
			// The tube's visible face: the clip (overscan frame, else the tube).
			top, height := float64(rc.ClipTop), float64(rc.ClipHeight)
			if math.Abs(float64(rc.ClipWidth)/height-tc.tube) > 2e-3 {
				t.Fatalf("%s: face %+v is not the %.3f:1 tube", tc.name, rc, tc.tube)
			}
			want := [2]float64{top + height/2, look.DamperNone}
			if wires == 2 {
				want = [2]float64{top + height/3, top + 2*height/3}
			}
			for i := range 2 {
				if math.Abs(float64(v.DamperRows[i])-want[i]) > 1e-3 {
					t.Fatalf("%s, %d wires: rows %v, want %v (face top %g height %g)", tc.name, wires, v.DamperRows, want, top, height)
				}
			}
			if tc.name == "scope letterboxed" && wires == 2 {
				// 16:9 tube on 2160 rows: 1/3 is row 720; the scope picture
				// (window lines 62..418 of 480) spans rows ~279..1881, so
				// both wires cross the picture, not only the bars.
				fr := v.Setup.PictureFrame()
				for _, r := range v.DamperRows {
					if r < fr[1] || r >= fr[3] {
						t.Fatalf("wire row %g outside the picture %v", r, fr)
					}
				}
			}
		}
	}
	// damper_wires 0: no rows.
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 480
	v, err := BuildVariant(c, src(720, 480, Rate{Num: 8, Den: 9}), w, h)
	if err != nil || v.DamperRows != [2]float32{look.DamperNone, look.DamperNone} {
		t.Fatal(v.DamperRows, err)
	}
}

// svm reaches the horizontal beam pre-pass with its width in native texels;
// off (0) or without scanlines it is the zero SVM (the old pass exactly).
func TestSVMPlan(t *testing.T) {
	meta := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 8, Den: 9}, Color: Color{Primaries: "bt709"}}
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 480
	v, err := BuildVariant(c, meta, 3840, 2160)
	if err != nil || v.Setup.SVM != (SVM{}) {
		t.Fatal(v.Setup.SVM, err)
	}
	c.SVM, c.SVMWidth = .3, 2
	if v, err = BuildVariant(c, meta, 3840, 2160); err != nil || v.Setup.SVM != (SVM{Strength: .3, Width: 2}) {
		t.Fatal(v.Setup.SVM, err)
	}
	c.TubeSamples = 0 // panel-wide tube-line image (2560 px): 2 samples = 7 texels
	if v, err = BuildVariant(c, meta, 3840, 2160); err != nil || v.Setup.Samples != 2560 || v.Setup.SVM.Width != 7 {
		t.Fatal(v.Setup.SVM, v.Setup.Samples, err)
	}
	c.Scanlines = false
	if v, err = BuildVariant(c, meta, 3840, 2160); err != nil || v.Setup.SVM != (SVM{}) {
		t.Fatal(v.Setup.SVM, err)
	}
}

// Variants plan independently: brightness, mask, cadence and picture
// geometry each come from their own preset.
func TestPlanVariantPerPreset(t *testing.T) {
	meta := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 1, Den: 1}}
	a := config.Default()
	a.NominalHz, a.PeakNits, a.ReferenceNits = 240, 400, 270
	a.TubeLines, a.ScanlineFit = 480, "fill"
	b := a
	b.Scanlines, b.CRTHz, b.TubeLines = false, 120, 0
	va, err := BuildVariant(a, meta, 2400, 1350)
	if err != nil {
		t.Fatal(err)
	}
	vb, err := BuildVariant(b, meta, 2400, 1350)
	if err != nil {
		t.Fatal(err)
	}
	if !va.Setup.Scanlines || va.ScanTransmission >= 1 || vb.Setup.Scanlines || vb.ScanTransmission != 1 {
		t.Fatalf("scanline setup a=%+v b=%+v", va.Setup, vb.Setup)
	}
	if va.Plan.CRTHz == vb.Plan.CRTHz || va.FPH == vb.FPH {
		t.Fatalf("crt_hz did not change the cadence: %v vs %v", va.Plan.CRTHz, vb.Plan.CRTHz)
	}
	// Tube lines above the source height are resampled up.
	up := a
	up.TubeLines = 1080
	if v, err := BuildVariant(up, meta, 2400, 1350); err != nil || v.Setup.Lines != 1080 || v.Setup.Scanlines {
		t.Fatalf("1080 tube lines on a 480-line file: %v", err)
	}
}

// Default keys plan today's look exactly (mg mask at 1 - s/2, no signal or
// glass pass); look keys plan their passes and the budget's figures.
func TestPlanLook(t *testing.T) {
	meta := Metadata{Width: 704, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 10, Den: 11}, Color: Color{Primaries: "smpte170m"}}
	a := config.Default()
	a.NominalHz, a.PeakNits, a.ReferenceNits = 240, 400, 270
	a.TubeLines, a.ScanlineFit, a.MaskSize = 480, "fill", 3
	va, err := BuildVariant(a, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if va.MaskType != look.MaskMG || va.MaskTransmission != 1-a.MaskStrength/2 || va.White != 1 || va.Setup.Signal.On || va.Setup.Glass.Diffusion != 0 || va.Setup.Glass.Halation {
		t.Fatalf("defaults changed the look: %+v", va)
	}
	b := a
	b.MaskType, b.TubePrimaries, b.TubeGamma, b.VideoLink, b.Diffusion, b.Halation = "rgb", "trinitron", 2.5, "svideo", .07, .1
	vb, err := BuildVariant(b, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if vb.MaskType != look.MaskRGB || vb.MaskStripe != 2 || math.Abs(vb.MaskTransmission-(1-2*b.MaskStrength/3)) > 1e-9 || math.Abs(vb.White-1) > 1e-9 {
		t.Fatalf("rgb/D65 plan %+v", vb)
	}
	if !vb.Setup.Signal.On || !vb.Setup.Signal.SVideo || vb.Setup.SourceWidth != look.LineSamples || !vb.Setup.Glass.Halation || vb.Setup.Glass.ScanTransmission != vb.ScanTransmission || !(vb.Setup.Glass.HalationSigma > 10) {
		t.Fatalf("passes %+v", vb.Setup)
	}
}

// PAL resampling: the 576-line
// shaders play a 480-line NTSC DVD by resampling its lines to 576, like a
// DVD player set to PAL output. Each one plans 4:3 and 16:9 discs and a
// cropped scope file on its 576-line tube with the right window and
// subtitle frame, and 720 samples per line as before.
func TestPALShadersPlanNTSCDVD(t *testing.T) {
	const w, h = 3840, 2160
	for _, name := range []string{"pal576", "wega576", "pal-100hz"} {
		c := layerPreset(t, name)
		for _, s := range []struct {
			name   string
			height int
			sar    Rate
			want   [4]int // window left, top, width, height in the 720 x 576 image
		}{
			{"4:3", 480, Rate{Num: 8, Den: 9}, [4]int{0, 0, 720, 576}},
			{"16:9", 480, Rate{Num: 32, Den: 27}, [4]int{0, 0, 720, 576}},
			{"scope 720x356", 356, Rate{Num: 32, Den: 27}, [4]int{0, 74, 720, 427}},
			// DAR 1.0 (SAR 2:3) pillarboxed in the 4:3 tube: 540 of 720 samples.
			{"pillarbox 1:1", 480, Rate{Num: 2, Den: 3}, [4]int{90, 0, 540, 576}},
		} {
			meta := Metadata{Width: 720, Height: s.height, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: s.sar, Color: Color{Primaries: "smpte170m"}}
			v, err := BuildVariant(c, meta, w, h)
			if err != nil {
				t.Fatalf("%s %s: %v", name, s.name, err)
			}
			sp := v.Setup
			if sp.Lines != 576 || !sp.Scanlines || sp.NativeWidth() != 720 || sp.Window != win(s.want[0], s.want[1], s.want[2], s.want[3]) {
				t.Fatalf("%s %s: %dx%d scanlines %t window %+v, want %v", name, s.name, sp.NativeWidth(), sp.Lines, sp.Scanlines, sp.Window, s.want)
			}
			if sw, sh := SubtitleSize(sp); sw != s.want[2] || sh != s.want[3] {
				t.Fatalf("%s %s: subtitle frame %dx%d, want the window", name, s.name, sw, sh)
			}
			if sp.SourceWidth != look.LineSamples {
				t.Fatalf("%s %s: signal bandwidth per %d samples, want %d", name, s.name, sp.SourceWidth, look.LineSamples)
			}
		}
	}
}

// tuned grille knobs re-plan the mask the budget and shader use.
// Untuned, PlanMask reproduces planLook; lower strength passes more light,
// and GRILLE SIZE moves the RGB stripe.
func TestReviewTunedMaskReplans(t *testing.T) {
	meta := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 1, Den: 1}}
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.MaskType, c.TubePrimaries = 240, 400, 270, "rgb", "trinitron"
	v, err := BuildVariant(c, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if m := PlanMask(&v, c); m != (MaskPlan{v.MaskTransmission, v.MaskStripe, v.MaskCell}) {
		t.Fatalf("untuned %+v vs plan %g %g %g", m, v.MaskTransmission, v.MaskStripe, v.MaskCell)
	}
	weak := c
	weak.MaskStrength = 0
	if m := PlanMask(&v, weak); math.Abs(m.Transmission-1) > 1e-9 {
		t.Fatalf("strength 0 transmission %g", m.Transmission)
	}
	big := c
	big.MaskSize = 6
	if m := PlanMask(&v, big); m.Stripe == v.MaskStripe {
		t.Fatalf("GRILLE SIZE 6 kept stripe %g", m.Stripe)
	}
}

func TestTrueVFR(t *testing.T) {
	film := Rate{Num: 24000, Den: 1001}
	ntsc := Rate{Num: 30000, Den: 1001}
	cases := []struct {
		meta Metadata
		want bool
	}{
		{Metadata{FrameRate: film, Cadence: Variable, RateSet: []Rate{film}}, false},
		{Metadata{FrameRate: film, Cadence: Variable, RateSet: []Rate{film, ntsc}}, true},
		{Metadata{FrameRate: film, Cadence: Variable}, true},
		{Metadata{FrameRate: film, RateSet: []Rate{film}}, false},
	}
	for i, c := range cases {
		if got := TrueVFR(c.meta); got != c.want {
			t.Errorf("case %d: TrueVFR=%t want %t", i, got, c.want)
		}
	}
}

func TestPlanVariantVFRCRTOverride(t *testing.T) {
	film, ntsc := Rate{Num: 24000, Den: 1001}, Rate{Num: 30000, Den: 1001}
	meta := Metadata{Width: 720, Height: 480, SAR: Rate{Num: 8, Den: 9}, FrameRate: film, Cadence: Variable, RateSet: []Rate{film, ntsc}}
	for _, tc := range []struct{ panel, target float64 }{
		{240, 0}, {240, 96}, {240, 120}, {239.98, 120},
	} {
		c := config.Default()
		c.NominalHz, c.PeakNits, c.ReferenceNits, c.CRTHz = tc.panel, 400, 270, tc.target
		c.FPHSlew = 0
		v, err := BuildVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		want := tc.target
		if want == 0 {
			want = 60
		}
		want *= tc.panel / 240
		if !v.Plan.Beam || math.Abs(v.Plan.CRTHz-want) > 1e-9 || v.Plan.Speed != 1 || v.Plan.Flashes != 0 || v.Info.TargetCRTHz != tc.target {
			t.Fatalf("panel=%g target=%g: %+v", tc.panel, tc.target, v.Plan)
		}
	}
}

// Which differences make the render thread re-Plan: rate, VFR, picture
// rectangle, light budget; not decode details, duration or untinted colour.
func TestRenderPlanChange(t *testing.T) {
	const w, h = 3840, 2160
	cfgs := []config.Config{loadTestConfig()}
	base := Metadata{Width: 720, Height: 480, FrameRate: Rate{Num: 24000, Den: 1001}, SAR: Rate{Num: 8, Den: 9}, Color: Color{Primaries: "smpte170m"}, DecodePath: "software"}
	plan := func(m Metadata, c []config.Config) []Variant {
		v, err := BuildVariants(c, m, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cur := plan(base, cfgs)
	same := base
	same.DecodePath = "vulkan"
	same.Color = Color{Primaries: "bt709"}
	if c := RenderPlanChange(cur, plan(same, cfgs), base, same); c != "" {
		t.Fatalf("next episode re-plans: %s", c)
	}
	rate := base
	rate.FrameRate = Rate{Num: 25, Den: 1}
	if c := RenderPlanChange(cur, plan(rate, cfgs), base, rate); !strings.HasPrefix(c, "frame rate 24000/1001 vs 25/1") {
		t.Fatalf("rate: %q", c)
	}
	size := base
	size.Width, size.Height, size.SAR = 720, 576, Rate{Num: 16, Den: 15}
	if c := RenderPlanChange(cur, plan(size, cfgs), base, size); !strings.HasPrefix(c, "picture 720x480 vs 720x576") {
		t.Fatalf("size: %q", c)
	}
	tube := loadTestConfig()
	tube.TubePrimaries = "trinitron"
	tubeCur := plan(base, []config.Config{tube})
	if c := RenderPlanChange(tubeCur, plan(same, []config.Config{tube}), base, same); c != "" && !strings.HasPrefix(c, "light budget") {
		t.Fatalf("tube colour: %q", c)
	}
	sp := func(v []Variant) []PictureSetup { return []PictureSetup{v[0].Setup} }
	if TextureLayoutChanged(sp(cur), sp(plan(same, cfgs))) || !TextureLayoutChanged(sp(cur), sp(plan(size, cfgs))) {
		t.Fatal("texture layout")
	}
}
func win(left, top, width, height int) signal.Window {
	return signal.Window{Left: left, Top: top, Width: width, Height: height}
}
func loadTestConfig() config.Config {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	return c
}
func layerPreset(t *testing.T, name string) config.Config {
	t.Helper()
	text, err := os.ReadFile("../../../presets/" + name + ".toml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Layer(loadTestConfig(), string(text))
	if err != nil {
		t.Fatal(name, err)
	}
	return c
}
