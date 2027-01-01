package probe

import "testing"

func TestOutputParsing(t *testing.T) {
	s := "Output: 1 HDMI-A-1 uuid\nModes: 1:2560x1440@59.95*!\nHDR: incapable\nOutput: 2 DP-1 uuid\nModes: 35:3840x2160@60.00! 36:\x1b[01;32m3840x2160@240.00*\x1b[0;0m\nScale: 1.45\nVrr: incapable\nHDR: enabled\nSDR brightness: 270 nits\nPeak brightness: 465 nits, overridden with: 400 nits\n"
	o := ParseOutputs(s)
	if len(o) != 2 || o[1].Width != 3840 || o[1].Height != 2160 || o[1].NominalHz != 240 || o[1].ReferenceNits != 270 || o[1].PeakNits != 400 || o[1].Scale != 1.45 {
		t.Fatal(o)
	}
}
