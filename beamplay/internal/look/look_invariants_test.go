package look

import (
	"math"
	"testing"
)

// Mask geometry, colour coordinates and blur radii must retain their declared
// physical units and primary colours.
func TestAutoSlotCellIsOneTriadTall(t *testing.T) {
	stripe, cell := MaskGeometry(MaskSlot, 3, 0, 0)
	if stripe != 2 || cell != 6 {
		t.Fatalf("auto slot: stripe=%d cell=%d, want 2 px and one 6 px triad", stripe, cell)
	}
}

// Automatic mask geometry retains each mask's declared integer dimensions and
// rounding.
func TestAutoStripeRoundsToNearestPixel(t *testing.T) {
	stripe, cell := MaskGeometry(MaskSlot, 4, 0, 0)
	if stripe != 3 || cell != 9 {
		t.Fatalf("8/3-pixel auto stripe rounds to 3, with a 9-pixel cell: %d, %d", stripe, cell)
	}
}

// Automatic mask geometry retains each mask's declared integer dimensions and
// rounding.
func TestAutoRGBAndDotCellsAreTwoStripesTall(t *testing.T) {
	for _, typ := range []int{MaskRGB, MaskDot} {
		stripe, cell := MaskGeometry(typ, 3, 0, 0)
		if stripe != 2 || cell != 4 {
			t.Errorf("mask type %d: auto stripe=%d cell=%d, want 2 and 4", typ, stripe, cell)
		}
	}
}

func TestIntegerMGPatternAndEvenDotStagger(t *testing.T) {
	// Three pixels of magenta followed by three of green, repeated.
	for x := 0; x < 12; x++ {
		want := [3]float64{1, 0, 1}
		if x%6 >= 3 {
			want = [3]float64{0, 1, 0}
		}
		if got := MaskPattern(MaskMG, 3, 0, 0, x, 0); got != want {
			t.Errorf("integer MG at x=%d: %v, want %v", x, got, want)
		}
	}
	// Dot rows stagger even when the cell height is even: at row 4 the
	// three-pixel shift puts the first pixel in the green stripe.
	if got := MaskPattern(MaskDot, 3, 2, 4, 0, 4); got != [3]float64{0, 1, 0} {
		t.Fatalf("even-cell dot stagger: %v, want green", got)
	}
}

func TestOddMaskCellsKeepShaderStagger(t *testing.T) {
	// Shader geometry uses floor(cell/2) and floor(pitch/2). Explicit
	// odd values catch rounding to the next row/column instead.
	if got := MaskPattern(MaskSlot, 3, 2, 5, 6, 2); got != [3]float64{} {
		t.Fatalf("odd slot cell: staggered bottom bar is missing: %v", got)
	}
	if got := MaskPattern(MaskDot, 3, 3, 5, 1, 5); got != [3]float64{0, 1, 0} {
		t.Fatalf("odd dot pitch: shifted row phosphor is %v, want green", got)
	}
	if got := MaskPattern(MaskSlot, 3, 2, 6, 0, 0); got != [3]float64{1, 0, 0} {
		t.Fatalf("slot starts with red, not a dark bar: %v", got)
	}
}

func TestTintedWhiteTransmissionIsRelative(t *testing.T) {
	// Each RGB phosphor occupies exactly a third of a tile. Relative
	// transmission therefore does not change when the white is tinted.
	white := [3]float64{.6, .8, 1}
	got := MaskTransmission(MaskRGB, 3, .75, 2, 4, &white)
	if !(math.Abs(got-.5) <= 1e-12) {
		t.Fatalf("tinted-white RGB transmission %g, want 0.5", got)
	}
}

func TestTubeWhiteUsesLuminanceWeights(t *testing.T) {
	for _, kelvin := range []float64{5000, 6500, 9300, 12000} {
		s, err := NewSignal("p22", kelvin, 2.4, false, "smpte-c")
		if err != nil {
			t.Fatal(err)
		}
		// These are the specified BT.2020 luminance weights, not an RGB
		// mean. Include warm whites, where the blue channel is below 1.
		want := .2627*s.White[0] + .6780*s.White[1] + .0593*s.White[2]
		if !(math.Abs(s.WhiteY-want) <= 1e-12) {
			t.Fatalf("%g K tube white luminance %g, want %g for %v", kelvin, s.WhiteY, want, s.White)
		}
	}
}

func TestRGBToXYZPreservesSpecifiedChromaticities(t *testing.T) {
	for name, p := range primaries {
		m := RGBToXYZ(p, d65)
		for c := 0; c < 4; c++ {
			in, want := [3]float64{1, 1, 1}, d65
			if c < 3 {
				in = [3]float64{}
				in[c], want = 1, p[c]
			}
			xyz := m.Apply(in)
			sum := xyz[0] + xyz[1] + xyz[2]
			// CIE xy coordinates are X/(X+Y+Z) and Y/(X+Y+Z).
			// Check each primary's declared colour and the combined white.
			for axis := 0; axis < 2; axis++ {
				if got := xyz[axis] / sum; !(math.Abs(got-want[axis]) <= 1e-12) {
					t.Errorf("%s primary/white %d coordinate %d: %g, want %g", name, c, axis, got, want[axis])
				}
			}
			if c == 3 && !(math.Abs(xyz[1]-1) <= 1e-12) {
				t.Errorf("%s: white luminance %g, want 1", name, xyz[1])
			}
		}
	}
}

func TestDaylightWhiteChromaticities(t *testing.T) {
	// Reference values evaluated with 50-digit decimal arithmetic from
	// the declared CIE daylight-locus polynomials. Include both branches,
	// their join, the exact D65 exception and the usual cool-tube white.
	for _, tc := range []struct {
		kelvin float64
		xy     [2]float64
	}{
		{5000, [2]float64{.345741, .358666152757}},
		{6500, [2]float64{.3127, .329}},
		{6501, [2]float64{.31276266247493556, .3291673921878337}},
		{7000, [2]float64{.3053574314868805, .32164634547455223}},
		{7001, [2]float64{.3053433374415094, .3216317172973735}},
		{9300, [2]float64{.2831450071050541, .29711288524594187}},
		{12000, [2]float64{.26970916666666667, .28083620458125}},
	} {
		got := WhiteXY(tc.kelvin)
		for c := range got {
			if !(math.Abs(got[c]-tc.xy[c]) <= 1e-13) {
				t.Errorf("%g K coordinate %d: %.16g, want %.16g", tc.kelvin, c, got[c], tc.xy[c])
			}
		}
	}
}

func TestGlassRadiusUsesDownsampledTexels(t *testing.T) {
	// A 5% radius on a 2160-row picture is 108 panel pixels, or 13.5
	// texels in the glass image downsampled by eight.
	if got := BlurSigma(.05, 2160); got != 13.5 {
		t.Fatalf("glass sigma %g, want 13.5 low-resolution texels", got)
	}
}

func TestRingPeakAndHazeUseRequestedRadius(t *testing.T) {
	const radius = 13.5
	k := NewRingKernel(radius)
	if !(math.Abs(k.HazeSigma-3.375) <= 1e-12) {
		t.Fatalf("near haze sigma %g, want a quarter of requested radius", k.HazeSigma)
	}
	// Locate the annulus' maximum independently by sampling its two
	// Gaussian densities. The haze is separate and does not set the peak.
	density := func(s, r float64) float64 { return math.Exp(-r*r/(2*s*s)) / (2 * math.Pi * s * s) }
	peakR, peakV := 0.0, 0.0
	for i := 0; i <= 4000; i++ {
		r := radius * float64(i) / 1000
		v := k.Outer*density(k.OuterSigma, r) - k.Inner*density(k.InnerSigma, r)
		if v < -1e-14 {
			t.Fatalf("negative annulus at radius %g: %g", r, v)
		}
		if v > peakV {
			peakR, peakV = r, v
		}
	}
	if !(math.Abs(peakR-radius) <= radius/1000) {
		t.Fatalf("annulus peaks at %g texels, requested %g", peakR, radius)
	}
}

// Decoded white equals the white used for the light budget and no channel
// exceeds one.
func TestDecodedWhiteMatchesBudgetWhite(t *testing.T) {
	for _, kelvin := range []float64{5000, 6500, 9300, 10000} {
		s, err := NewSignal("trinitron", kelvin, 2.4, false, "smpte-c")
		if err != nil {
			t.Fatal(err)
		}
		actual := s.Decode.Apply([3]float64{1, 1, 1})
		for c := range actual {
			if !(math.Abs(actual[c]-s.White[c]) <= 1e-12) || actual[c] > 1+1e-12 {
				t.Fatalf("%g K channel %d: rendered white %g, budget white %g", kelvin, c, actual[c], s.White[c])
			}
		}
	}
}

// SMPTE 240M selects SMPTE-C source primaries.
func TestSMPTE240UsesSMPTECPhosphors(t *testing.T) {
	if got := SourcePrimaries("smpte240m"); got != "smpte-c" {
		t.Fatalf("SMPTE 240M source planned as %q, want smpte-c", got)
	}
}

// RGB, S-video and composite choose their own bandwidths; an unknown link is
// rejected.
func TestVideoLinksSelectTheirOwnBandwidths(t *testing.T) {
	for _, tc := range []struct {
		link    string
		on      bool
		y, i, q float64
	}{
		{"rgb", false, 0, 1.4, 3},
		{"svideo", true, 0, 1.4, 3},
		{"composite", true, .6, 3, 3},
	} {
		s, err := NewSignalLink("off", 6500, 2.4, tc.link, "smpte-c")
		if err != nil || s.On != tc.on || s.SVideo != tc.on || s.SigmaY != tc.y || s.SigmaI != tc.i || s.SigmaQ != tc.q {
			t.Errorf("video link %s: %+v, %v", tc.link, s, err)
		}
	}
	if _, err := NewSignalLink("off", 6500, 2.4, "typo", "smpte-c"); err == nil {
		t.Fatal("unknown video link accepted")
	}
}
