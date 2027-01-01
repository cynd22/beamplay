package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDecayOverridesFlashSettingsWarning(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       string
	}{
		{"decay only", "phosphor_decay = 0.25", ""},
		{"flash only", "min_flash = 1\nseam_soften = 0.5", ""},
		{"decay disabled", "phosphor_decay = 0\nmin_flash = 1\nseam_soften = 0.5", ""},
		{"flash disabled", "phosphor_decay = 0.25\nmin_flash = 0\nseam_soften = 0", ""},
		{"min flash", "phosphor_decay = 0.25\nmin_flash = 1", "warning"},
		{"soften", "seam_soften = 0.5\nphosphor_decay = 0.25", "warning"},
		{"both", "phosphor_decay = 0.25\nmin_flash = 1\nseam_soften = 0.5", "warning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings bytes.Buffer
			c, err := read(strings.NewReader(tc.text), &warnings)
			if err != nil {
				t.Fatalf("saved settings must still load: %v", err)
			}
			want := ""
			if tc.want != "" {
				want = "config warning: phosphor_decay overrides min_flash and seam_soften; those settings are ignored while decay is enabled\n"
			}
			if warnings.String() != want {
				t.Fatalf("warning %q want %q", warnings.String(), want)
			}
			// Warning must not clear saved values or turn into a validation error.
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			if tc.name == "both" && (c.PhosphorDecay != .25 || c.MinFlash != 1 || c.SeamSoften != .5) {
				t.Fatalf("warning changed settings: %+v", c)
			}
		})
	}
}

// The CRT look keys are optional (defaults = the look before them), parsed,
// validated, listed in Values and saved.
func TestLookKeys(t *testing.T) {
	d := Default()
	if d.MaskType != "mg" || d.MaskCut != -1 || d.EffectiveMaskCut() != d.MaskStrength || d.Diffusion != 0 || d.Halation != 0 || d.TubePrimaries != "off" || d.VideoLink != "rgb" || d.TubeWhiteK != 6500 {
		t.Fatalf("defaults changed the look: %+v", d)
	}
	text := "mask_type = \"slot\"\nmask_stripe = 2\nmask_cell = 6\nmask_cut = 0.9\ndiffusion = 0.07\nhalation = 0.1\nhalation_radius = 0.07\nhalation_shape = 0.3\ntube_primaries = \"trinitron\"\ntube_white_k = 6500\ntube_gamma = 2.5\nvideo_link = \"composite\"\nhalation_strobe = false\nhalation_kernel = \"disc\"\nhalation_spill = false\nhalation_mask = 0.55\n"
	c, err := Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if c.MaskType != "slot" || c.MaskStripe != 2 || c.MaskCell != 6 || c.EffectiveMaskCut() != .9 || c.Diffusion != .07 || c.Halation != .1 || c.HalationRadius != .07 || c.HalationShape != .3 || c.TubePrimaries != "trinitron" || c.TubeGamma != 2.5 || c.VideoLink != "composite" || c.HalationStrobe || c.HalationKernel != "disc" || c.HalationSpill || c.HalationMask != .55 {
		t.Fatalf("%+v", c)
	}
	v := Values(c)
	for _, k := range []string{"mask_type", "mask_stripe", "mask_cell", "mask_cut", "diffusion", "halation", "halation_radius", "halation_shape", "tube_primaries", "tube_white_k", "tube_gamma", "video_link", "halation_strobe", "halation_kernel", "halation_spill", "halation_mask", "tube_samples"} {
		if _, ok := v[k]; !ok {
			t.Fatalf("%s missing from Values", k)
		}
		if !slices.Contains(LiveKeys, k) {
			t.Fatalf("%s is not live-switchable", k)
		}
	}
	if got := Differing(Default(), c); len(got) != 15 {
		t.Fatalf("differing %v", got)
	}
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"mask_type = \"aperture\"", "mask_stripe = 9", "mask_stripe = -1", "mask_cell = 1", "mask_cut = 3", "mask_cut = -0.5", "diffusion = 0.6", "halation = 0.4", "halation = -0.1", "halation_radius = 0", "halation_shape = 2", "tube_primaries = \"sony\"", "tube_white_k = 30000", "tube_gamma = 4", "video_link = \"ntsc\"", "halation = NaN", "halation_kernel = \"donut\"", "halation_strobe = 2", "halation_spill = 1.5", "halation_mask = 1.01", "halation_mask = -0.1", "halation_mask = NaN", "beam_h_sigma = -0.5", "beam_h_sigma = 2.1", "tube_samples = 8", "tube_samples = -2"} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

// The halation keys switch live (A/B, the UI's shader keys 1-9).
func TestHalationKeysSwitchLive(t *testing.T) {
	a := Default()
	b := a
	b.HalationSpill, b.HalationMask, b.HalationKernel, b.HalationStrobe = false, .1, "disc", false
	live, fixed := LiveMismatch(a, b)
	if len(fixed) != 0 || !slices.Equal(live, []string{"halation_kernel", "halation_mask", "halation_spill", "halation_strobe"}) {
		t.Fatalf("live %v fixed %v", live, fixed)
	}
}

// beam_h_sigma and tube_samples default to auto (-1): a round spot and
// Rec. 601's 720 samples per line; 0 is the old look; Save keeps auto.
// Halation (when a preset turns it on) defaults to strobed, spill-only and
// 0.4 masked at radius 0.05.
func TestAutoBeamKeys(t *testing.T) {
	d := Default()
	if d.BeamHSigma != BeamHSigmaAuto || d.TubeSamples != TubeSamplesAuto || d.HalationKernel != "gauss" || !d.HalationStrobe || !d.HalationSpill || d.HalationMask != .4 || d.HalationRadius != .05 {
		t.Fatalf("defaults %+v", d)
	}
	c, err := Read(strings.NewReader("beam_h_sigma = 0\ntube_samples = 0\n"))
	if err != nil || c.BeamHSigma != 0 || c.TubeSamples != 0 {
		t.Fatal(c, err)
	}
	for _, ok := range []string{"beam_h_sigma = -1", "beam_h_sigma = 2", "tube_samples = 720", "tube_samples = -1", "tube_samples = 16"} {
		if _, err := Read(strings.NewReader(ok)); err != nil {
			t.Fatal(ok, err)
		}
	}
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := Save(path, d); err != nil {
		t.Fatal(err)
	}
	text, _, _ := ReadText(path)
	if !strings.Contains(text, "beam_h_sigma = -1\n") || !strings.Contains(text, "tube_samples = -1\n") || !strings.Contains(text, "halation_kernel = \"gauss\"\n") || !strings.Contains(text, "halation_strobe = true\n") || !strings.Contains(text, "halation_spill = true\n") || !strings.Contains(text, "halation_mask = 0.4\n") {
		t.Fatal(text)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, d) {
		t.Fatal(got, err)
	}
}

func TestStrictAndLegacyKeys(t *testing.T) {
	c, e := Read(strings.NewReader("beam = true\nwhite_nits = 300\n"))
	if e != nil || c.WhiteNits != 300 {
		t.Fatal(c, e)
	}
	for _, s := range []string{"gain = NaN", "gain = 2", "white_nits = -3", "gamma = 2", "pq_mapping = \"guess\"", "width = 0", "gamut = \"vivid\"", "mask_transmission = 0.9", "scanline_transmission = 0.9", "safe = maybe"} {
		if _, e := Read(strings.NewReader(s)); e == nil {
			t.Fatal(s)
		}
	}
	// Removed bring-up gates still parse so existing files load.
	c, e = Read(strings.NewReader("safe = true\nfirst_launch_complete = false\nwhite_nits = 200\npq_mapping = \"absolute\""))
	if e != nil || c.WhiteNits != 200 || c.PQMapping != "absolute" {
		t.Fatal(c, e)
	}
}

// deflicker/deflicker_window: off by default (no preset turns it on),
// parsed, validated, saved and loaded back, and live-switchable.
func TestDeflickerKeys(t *testing.T) {
	d := Default()
	if d.Deflicker != 0 || d.DeflickerWindow != .5 {
		t.Fatalf("defaults %+v", d)
	}
	c, err := Read(strings.NewReader("deflicker = 0.8\ndeflicker_window = 0.3\n"))
	if err != nil || c.Deflicker != .8 || c.DeflickerWindow != .3 {
		t.Fatal(c, err)
	}
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	live, fixed := LiveMismatch(d, c)
	if len(fixed) != 0 || !slices.Equal(live, []string{"deflicker", "deflicker_window"}) {
		t.Fatalf("live %v fixed %v", live, fixed)
	}
	for _, bad := range []string{"deflicker = -0.1", "deflicker = 1.01", "deflicker = NaN", "deflicker_window = 0.05", "deflicker_window = 2.5", "deflicker_window = NaN"} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	presets, err := filepath.Glob("../../presets/*.toml")
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob("../../presets/*/*.toml")
	for _, p := range append(presets, more...) {
		text, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "deflicker") {
			t.Fatalf("%s sets deflicker: it stays off in every preset (enabled per source)", p)
		}
	}
	if len(presets)+len(more) < 10 {
		t.Fatalf("found only %d presets", len(presets)+len(more))
	}
}

// deband and its keys: off by default (no preset turns it on), mpv's
// defaults bar the iterations (2), bool or 0/1, parsed, validated, saved and
// loaded back, and live-switchable.
func TestDebandKeys(t *testing.T) {
	d := Default()
	if d.Deband || d.DebandIterations != 2 || d.DebandThreshold != 48 || d.DebandRadius != 16 || d.DebandGrain != 32 {
		t.Fatalf("defaults %+v", d)
	}
	for _, on := range []string{"true", "1"} {
		if c, err := Read(strings.NewReader("deband = " + on)); err != nil || !c.Deband {
			t.Fatal(on, c.Deband, err)
		}
	}
	if c, err := Read(strings.NewReader("deband = 0")); err != nil || c.Deband {
		t.Fatal(c.Deband, err)
	}
	c, err := Read(strings.NewReader("deband = true\ndeband_iterations = 4\ndeband_threshold = 64\ndeband_radius = 24\ndeband_grain = 0\n"))
	if err != nil || !c.Deband || c.DebandIterations != 4 || c.DebandThreshold != 64 || c.DebandRadius != 24 || c.DebandGrain != 0 {
		t.Fatal(c, err)
	}
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	live, fixed := LiveMismatch(d, c)
	if want := []string{"deband", "deband_grain", "deband_iterations", "deband_radius", "deband_threshold"}; len(fixed) != 0 || !slices.Equal(live, want) {
		t.Fatalf("live %v fixed %v", live, fixed)
	}
	for _, bad := range []string{"deband = 2", "deband = yes", "deband_iterations = 0", "deband_iterations = 5", "deband_iterations = 1.5",
		"deband_threshold = -1", "deband_threshold = 257", "deband_threshold = NaN", "deband_radius = 0.5", "deband_radius = 65", "deband_radius = NaN",
		"deband_grain = -1", "deband_grain = 129", "deband_grain = Inf"} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	presets, _ := filepath.Glob("../../presets/*.toml")
	more, _ := filepath.Glob("../../presets/*/*.toml")
	for _, p := range append(presets, more...) {
		text, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "deband") {
			t.Fatalf("%s sets deband: it stays off in every preset (enabled per source)", p)
		}
	}
	if len(presets)+len(more) < 10 {
		t.Fatalf("found only %d presets", len(presets)+len(more))
	}
}

// damper_wires/damper_strength and svm/svm_width: off by default, parsed,
// validated, saved and loaded back, and live-switchable.
func TestDamperAndSVMKeys(t *testing.T) {
	d := Default()
	if d.DamperWires != 0 || d.DamperStrength != .3 || d.SVM != 0 || d.SVMWidth != 2 {
		t.Fatalf("defaults %+v", d)
	}
	c, err := Read(strings.NewReader("damper_wires = 2\ndamper_strength = 0.25\nsvm = 0.3\nsvm_width = 3\n"))
	if err != nil || c.DamperWires != 2 || c.DamperStrength != .25 || c.SVM != .3 || c.SVMWidth != 3 {
		t.Fatal(c, err)
	}
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	live, fixed := LiveMismatch(d, c)
	if len(fixed) != 0 || !slices.Equal(live, []string{"damper_strength", "damper_wires", "svm", "svm_width"}) {
		t.Fatalf("live %v fixed %v", live, fixed)
	}
	for _, bad := range []string{"damper_wires = 3", "damper_wires = -1", "damper_strength = 1.1", "damper_strength = NaN", "svm = -0.1", "svm = 1.5", "svm_width = 0", "svm_width = 5", "svm = NaN"} {
		if _, err := Read(strings.NewReader(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

// Drift correction is on by default, a user key, and can be turned off.
func TestAudioDriftCorrectionKey(t *testing.T) {
	if !Default().AudioDriftCorrection || !IsUserKey("audio_drift_correction") {
		t.Fatal("audio_drift_correction must default on and be a user key")
	}
	c, err := Read(strings.NewReader("audio_drift_correction = false\n"))
	if err != nil || c.AudioDriftCorrection {
		t.Fatalf("off not parsed: %v %+v", err, c.AudioDriftCorrection)
	}
	if Values(c)["audio_drift_correction"] != false {
		t.Fatal("audio_drift_correction missing from Values")
	}
}

// Queue priority belongs to the device lifetime: it must never be treated as
// a live look switch or silently ignored when the user reloads their config.
func TestGPUPriorityNeedsRestart(t *testing.T) {
	for _, value := range []string{"high", "realtime"} {
		a := Default()
		b := a
		b.GPUPriority = value
		live, fixed := LiveMismatch(a, b)
		if len(live) != 0 || !slices.Equal(fixed, []string{"gpu_priority"}) {
			t.Fatalf("%s: live %v fixed %v", value, live, fixed)
		}
	}
}
