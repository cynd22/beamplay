package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// userBase is a config with every user key away from its default.
func userBase() Config {
	c := Default()
	c.GPUPriority = "high"
	c.Output, c.AudioOffsetSeconds, c.AudioDeviceOffsets = "DP-2", .07, map[string]float64{"Headphones": -.1}
	c.AudioLang, c.Volume, c.Width, c.Height, c.Fullscreen = "eng", .6, 1600, 900, true
	c.SubtitleStyle, c.SubtitleFont = "fansub90s", "Missing face,DejaVu Sans"
	c.ReferenceNits, c.PeakNits, c.NominalHz, c.PresentQueue = 250, 600, 144, 4
	c.Halation, c.MaskType = .1, "rgb" // look keys the shader below leaves alone
	return c
}

// Every listed user key is a real config key.
func TestUserKeysAreKeys(t *testing.T) {
	values := Values(userBase())
	for _, k := range UserKeys {
		if k == "audio_device_offset.*" {
			continue
		}
		if _, ok := values[k]; !ok {
			t.Errorf("user key %q is not a config key", k)
		}
	}
	if !IsUserKey(`audio_device_offset."Speakers"`) || IsUserKey("white_nits") || IsUserKey("beam") {
		t.Fatal("IsUserKey")
	}
}

// A shader's keys apply over the config except the user keys, which stay
// the config's whatever the shader says; keys the shader does not set stay
// the config's too.
func TestLayerKeepsUserKeys(t *testing.T) {
	base := userBase()
	base.Diag.AutoBeam = true
	shader := `# a shader that tries to set every user key
gpu_priority = "realtime"
output = "HDMI-A-1"
audio_offset_seconds = -0.3
audio_device_offset."Headphones" = 0.2
audio_device_offset."Other" = 0.4
audio_lang = "jpn"
subtitle_style = "file"
subtitle_font = "serif"
volume = 1.2
width = 800
height = 600
fullscreen = false
reference_nits = 100
peak_nits = 1000
nominal_hz = 60
present_queue = 6
white_nits = 150   # look keys
mask_strength = 0.5
tube_primaries = "p22"
`
	got, err := Layer(base, shader)
	if err != nil {
		t.Fatal(err)
	}
	gv, bv := Values(got), Values(base)
	for k, v := range gv {
		if IsUserKey(k) && bv[k] != v {
			t.Errorf("user key %s = %v, config has %v", k, v, bv[k])
		}
	}
	if !reflect.DeepEqual(got.AudioDeviceOffsets, base.AudioDeviceOffsets) {
		t.Errorf("device offsets %v", got.AudioDeviceOffsets)
	}
	if got.WhiteNits != 150 || got.MaskStrength != .5 || got.TubePrimaries != "p22" {
		t.Errorf("shader look keys not applied: %+v", got)
	}
	if got.Halation != .1 || got.MaskType != "rgb" || !got.Diag.AutoBeam {
		t.Errorf("keys the shader leaves alone changed: %+v", got)
	}
	// Errors name the shader's own line (user-key lines blanked, not dropped).
	if _, err := Layer(base, "output = \"x\"\nwhite_nits = 150\nbogus = 1\n"); err == nil || !strings.HasPrefix(err.Error(), "shader line 3: ") {
		t.Fatalf("error %v", err)
	}
	if _, err := Layer(base, "mask_size = 99\n"); err == nil {
		t.Fatal("invalid shader accepted")
	}
}

// SaveLook writes look keys only, under a name line, and layering the file
// over any config reproduces the look exactly.
func TestSaveLookRoundTrip(t *testing.T) {
	look := Default()
	look.WhiteNits, look.BeamSigma, look.BeamBloom, look.MaskSize = 163, .38, .02, 3
	look.PhosphorDecay, look.BlackLift, look.Halation, look.Beam = .15, .7, .05, true
	path := filepath.Join(t.TempDir(), "shaders", "mine.toml")
	if err := SaveLook(path, "My warm look", look, userBase()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	text := string(b)
	if !strings.HasPrefix(text, "# name: My warm look\n") {
		t.Fatalf("first line: %q", text)
	}
	for _, k := range UserKeys {
		if strings.Contains(text, "\n"+strings.TrimSuffix(k, "*")) {
			t.Errorf("saved user key %s", k)
		}
	}
	got, err := Layer(userBase(), text)
	if err != nil {
		t.Fatal(err)
	}
	gv, lv := Values(got), Values(look)
	for k, v := range gv {
		if !IsUserKey(k) && k != "beam" && lv[k] != v {
			t.Errorf("%s = %v after reload, saved %v", k, v, lv[k])
		}
	}
	if got.Beam {
		t.Error("beam saved on")
	}
	if err := SaveLook(path, "two\nlines", look, userBase()); err == nil {
		t.Error("a name with a newline accepted")
	}
}

// WithUserKeys takes the look keys from one config and the user keys from
// the other.
func TestWithUserKeys(t *testing.T) {
	look := Default()
	look.WhiteNits, look.Width = 150, 2000
	user := userBase()
	got, err := WithUserKeys(look, user)
	if err != nil {
		t.Fatal(err)
	}
	if got.WhiteNits != 150 || got.Width != 1600 || got.Output != "DP-2" || got.Halation != 0 || got.AudioDeviceOffsets["Headphones"] != -.1 {
		t.Fatalf("%+v", got)
	}
}
