package signal

import (
	"math"
	"testing"
)

// DVD upscale: 1024x576 file, 480 tube lines, 16:9, on 3840x2160.
func TestFitModes(t *testing.T) {
	sar := 480.0 / 576
	cases := []struct {
		mode            FitMode
		left, top, w, h int
		pitch           float64
	}{
		{FitInteger, 213, 120, 3413, 1920, 4},
		{FitFill, 0, 0, 3840, 2160, 4.5},
		{FitOverscan, -213, -120, 4267, 2400, 5},
	}
	for _, c := range cases {
		r, err := FitWith(1024, 480, sar, 3840, 2160, true, c.mode)
		if err != nil || r.Left != c.left || r.Top != c.top || r.Width != c.w || r.Height != c.h || r.Pitch != c.pitch {
			t.Fatalf("%s: %+v %v", c.mode, r, err)
		}
	}
	// 4:3 (GTO: 768x576 file, 480 tube lines): overscan crops inside a 4:3
	// frame and keeps the pillarbox bars.
	r, err := FitWith(768, 480, 480.0/576, 3840, 2160, true, FitOverscan)
	if err != nil || r.Pitch != 5 || r.Width != 3200 || r.Height != 2400 || r.Left != 320 || r.Top != -120 ||
		r.ClipLeft != 480 || r.ClipTop != 0 || r.ClipWidth != 2880 || r.ClipHeight != 2160 {
		t.Fatalf("4:3 overscan: %+v %v", r, err)
	}
	r, _ = FitWith(768, 480, 480.0/576, 3840, 2160, true, FitFill)
	if r.Width != 2880 || r.Height != 2160 || r.Left != 480 || r.ClipWidth != 2880 {
		t.Fatalf("4:3 fill: %+v", r)
	}
	// Without scanlines the mode is ignored.
	for _, m := range []FitMode{FitInteger, FitFill, FitOverscan} {
		r, _ := FitWith(1920, 1040, 1, 3840, 2160, false, m)
		if r.Width != 3840 || r.Height != 2080 || r.Pitch != 0 {
			t.Fatalf("HD %s: %+v", m, r)
		}
	}
}

// Fractional pitch must give the same mean transmission as nearby integers
// would suggest (smooth in pitch), and integers must be unchanged.
func TestTransmissionFractionalPitch(t *testing.T) {
	t4, t45, t5 := Transmission(4, DefaultSigma), Transmission(4.5, DefaultSigma), Transmission(5, DefaultSigma)
	if !(t45 > math.Min(t4, t5)-0.02 && t45 < math.Max(t4, t5)+0.02) {
		t.Fatalf("transmission 4=%g 4.5=%g 5=%g", t4, t45, t5)
	}
}

// Wider beams transmit more light (roadmap item 1 raises SD white), and the
// third line is only summed above ThirdLineSigma.
func TestTransmissionWideBeam(t *testing.T) {
	t32, t40, t45 := Transmission(4.5, .32), Transmission(4.5, .40), Transmission(4.5, .45)
	if !(t32 < t40 && t40 < t45 && t45 > .95 && t45 <= 1.0001) {
		t.Fatalf("transmission .32=%g .40=%g .45=%g", t32, t40, t45)
	}
}
