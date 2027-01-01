package signal

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegerPitchDARAndBlackBars(t *testing.T) {
	tests := []struct {
		w, h int
		sar  float64
		want Rect
	}{{640, 480, 1, Rect{640, 120, 2560, 1920, 4, 640, 120, 2560, 1920}}, {720, 480, 8.0 / 9, Rect{640, 120, 2560, 1920, 4, 640, 120, 2560, 1920}}, {720, 576, 16.0 / 15, Rect{768, 216, 2304, 1728, 3, 768, 216, 2304, 1728}}, {1920, 1080, 1, Rect{0, 0, 3840, 2160, 2, 0, 0, 3840, 2160}}}
	for _, tc := range tests {
		got, e := Fit(tc.w, tc.h, tc.sar, 3840, 2160, true)
		if e != nil || got != tc.want {
			t.Fatalf("geometry %dx%d sar%g got%v want%v err%v", tc.w, tc.h, tc.sar, got, tc.want, e)
		}
	}
}
func TestScanlineTransmissionAndPeak(t *testing.T) {
	for _, pitch := range []int{2, 3, 4, 7, 11} {
		tr := Transmission(float64(pitch), DefaultSigma)
		if tr < .78 || tr > .80 {
			t.Fatalf("transmission pitch%d %g", pitch, tr)
		}
		for row := 0; row < pitch; row++ {
			lo := float64(row) / float64(pitch)
			hi := lo + 1/float64(pitch)
			other := 1.5
			if (lo+hi)/2 < .5 {
				other = -.5
			}
			weight := Weight(lo, hi, .5, float64(pitch), DefaultSigma) + Weight(lo, hi, other, float64(pitch), DefaultSigma)
			if weight < 0 || weight > 1 {
				t.Fatal("profile escaped peak ceiling", weight)
			}
		}
	}
}
func TestAreaIntegrationIndependentOfPitch(t *testing.T) {
	// The footprint weights sum to a line's area instead of point-sampling it.
	for _, pitch := range []int{2, 4, 8, 32} {
		sum := 0.0
		for row := -pitch * 8; row < pitch*8; row++ {
			sum += Weight(float64(row)/float64(pitch), float64(row+1)/float64(pitch), .5, float64(pitch), .32)
		}
		want := float64(pitch) * math.Sqrt(2*math.Pi) * .32 / ProfileNormalization(.32)
		if math.Abs(sum-want) > 1e-12 {
			t.Fatal(sum, want)
		}
	}
}
func TestGuestMissingLUTIsLoudAndUnsafePassesDisabled(t *testing.T) {
	if _, e := LoadGuest("../../testdata/upstream/crt-guest-advanced-ntsc-anime.glsl", ""); e == nil || !strings.Contains(e.Error(), "sidecar") {
		t.Fatal("missing LUT silently accepted", e)
	}
	dir := t.TempDir()
	lut := filepath.Join(dir, "textures.glsl")
	preset := filepath.Join(dir, "preset.glsl")
	os.WriteFile(lut, []byte("//!TEXTURE LUT\n"), 0600)
	os.WriteFile(preset, []byte("//!HOOK MAIN\n//!BIND LUT\n#define shadowMask 5\n#define PR PERSISTENCE_RED\n#define PG .2\n#define PB .3\n"), 0600)
	text, e := LoadGuest(preset, lut)
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"#define shadowMask -1.0", "#define PR 0.0", "#define PG 0.0", "#define PB 0.0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("unsafe pass left on: %s", want)
		}
	}
	os.WriteFile(lut, []byte("//!TEXTURE OTHER\n"), 0600)
	if _, e = LoadGuest(preset, lut); e == nil || !strings.Contains(e.Error(), "unresolved texture LUT") {
		t.Fatal("incomplete LUT accepted", e)
	}
}
