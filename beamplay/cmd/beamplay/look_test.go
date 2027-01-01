package main

import (
	"beamplay/internal/config"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// play --look applies the shader's keys over config.toml except the user
// keys; flags still win; base preset files are only read. A shader saved by
// config.SaveLook loads back with the same look.
func TestPlayLookLayersOverConfig(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	user := config.Default()
	user.Output, user.Width, user.Height, user.Volume, user.PresentQueue = "DP-1", 1600, 900, .6, 4
	user.MaskType, user.WhiteNits = "rgb", 120
	if err := config.Save(cfgPath, user); err != nil {
		t.Fatal(err)
	}
	preset, err := filepath.Abs("../../presets/sd480.toml")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(preset)
	if err != nil {
		t.Fatal(err)
	}
	presetCfg, err := config.Load(preset)
	if err != nil {
		t.Fatal(err)
	}
	o, err := parsePlay([]string{"--config", cfgPath, "--look", preset, "--check", input})
	if err != nil {
		t.Fatal(err)
	}
	c := o.Config
	if o.LookPath != preset || c.WhiteNits != presetCfg.WhiteNits || c.TubeLines != presetCfg.TubeLines || c.WhiteNits == 120 {
		t.Fatalf("shader not applied: %+v", c)
	}
	if c.Output != "DP-1" || c.Width != 1600 || c.Height != 900 || c.Volume != .6 || c.PresentQueue != 4 || c.Fullscreen {
		t.Fatalf("user keys not from the config: %+v", c)
	}
	if o.UserConfig.WhiteNits != 120 || o.UserConfig.MaskType != "rgb" {
		t.Fatalf("user config %+v", o.UserConfig)
	}
	if after, _ := os.ReadFile(preset); string(after) != string(before) {
		t.Fatal("preset rewritten")
	}
	// Flags win over the shader.
	if o, err = parsePlay([]string{"--config", cfgPath, "--look", preset, "--white-nits", "99", "--check", input}); err != nil || o.Config.WhiteNits != 99 || o.UserConfig.WhiteNits != 99 {
		t.Fatal(o.Config.WhiteNits, err)
	}
	// A saved shader reproduces the look over this config.
	look := c
	look.BeamSigma, look.MaskSize, look.BlackLift = .4, 3, .7
	shader := filepath.Join(dir, "shaders", "mine.toml")
	if err := config.SaveLook(shader, "Mine", look, c); err != nil {
		t.Fatal(err)
	}
	if o, err = parsePlay([]string{"--config", cfgPath, "--look", shader, "--check", input}); err != nil {
		t.Fatal(err)
	}
	gv, lv := config.Values(o.Config), config.Values(config.ForLaunch(look))
	for k, v := range gv {
		if !config.IsUserKey(k) && lv[k] != v {
			t.Errorf("%s = %v, saved %v", k, v, lv[k])
		}
	}
	// Without --look nothing changes.
	if o, err = parsePlay([]string{"--config", cfgPath, "--check", input}); err != nil || o.LookPath != "" || o.Config.MaskType != "rgb" || o.Config.WhiteNits != 120 {
		t.Fatal(o, err)
	}
	if _, err := parsePlay([]string{"--config", cfgPath, "--look", filepath.Join(dir, "missing.toml"), "--check", input}); err == nil {
		t.Fatal("missing shader accepted")
	}
}

// config get --json lists the user keys from config.UserKeys.
func TestConfigGetUserKeys(t *testing.T) {
	v := configGet(t, filepath.Join(t.TempDir(), "config.toml"))
	if !reflect.DeepEqual(v.UserKeys, config.UserKeys) || len(v.UserKeys) == 0 {
		t.Fatalf("user_keys %v", v.UserKeys)
	}
}

// play --source lays the source fixes over the shader (which may set them
// too) and keeps the config without it; a bad layer refuses the launch.
func TestPlaySourceOverLook(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	cfgPath := filepath.Join(dir, "config.toml")
	shader := filepath.Join(dir, "old.toml")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("output = \"DP-1\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shader, []byte("white_nits = 140\ndeband = true\ndeflicker = 0.3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := parsePlay([]string{"--config", cfgPath, "--look", shader, "--source", "deband=false,deband_grain=0", "--check", input})
	if err != nil {
		t.Fatal(err)
	}
	if c := o.Config; c.Deband || c.DebandGrain != 0 || c.Deflicker != .3 || c.WhiteNits != 140 {
		t.Fatalf("source not over the shader: %+v", c)
	}
	if f := o.SourceFree; !f.Deband || f.DebandGrain != 32 || o.Source.String() != "deband=false,deband_grain=0" {
		t.Fatalf("source-free config %+v layer %q", f, o.Source.String())
	}
	if o.UserConfig.Deband {
		t.Fatal("the source layer leaked into the config under the shader")
	}
	for _, bad := range []string{"white_nits=90", "deflicker=2", "deband=perhaps"} {
		if _, err := parsePlay([]string{"--config", cfgPath, "--source", bad, "--check", input}); err == nil {
			t.Errorf("--source %s accepted", bad)
		}
	}
}

// The reader retained by play uses the current file, original flags and
// diagnostics, without probing the running display again.
func TestLiveLookReloadUserConfig(t *testing.T) {
	input := filepath.Join(t.TempDir(), "clip.mkv")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("white_nits = 120\nhalation = 0.05\n")
	o, err := parsePlay([]string{"--config", path, "--output", "DP-1", "--white-nits", "99", "--width", "1280", "--height", "720", "--check", input})
	if err != nil {
		t.Fatal(err)
	}
	write("white_nits = 180\ngain = 0.7\n")
	c, _, err := o.ReloadUser()
	if err != nil || c.WhiteNits != 99 || c.Gain != .7 || c.Halation != 0 || c.Output != "DP-1" || c.Diag != o.UserConfig.Diag {
		t.Fatalf("reload: %+v, %v", c, err)
	}
	write("halation = broken\n")
	if _, _, err := o.ReloadUser(); err == nil || !strings.Contains(err.Error(), "current look kept") {
		t.Fatalf("invalid config: %v", err)
	}
	write("subtitle_style = \"fansub90s\"\n")
	if _, _, err := o.ReloadUser(); err == nil || !strings.Contains(err.Error(), "needs restart: subtitle_style") {
		t.Fatalf("fixed user key: %v", err)
	}
	write("audio_offset_seconds = 0.2\nvolume = 0.3\n")
	if _, _, err := o.ReloadUser(); err != nil {
		t.Fatalf("ignored audio keys: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c, notice, err := o.ReloadUser()
	if err != nil || !reflect.DeepEqual(c, o.UserConfig) || c.Gain != 1 || c.Halation != .05 || c.WhiteNits != 99 || c.Output != "DP-1" || !strings.Contains(notice, "config.toml is missing") {
		t.Fatalf("deleted: %+v, %q, %v", c, notice, err)
	}
	if _, notice, err := o.ReloadUser(); err != nil || notice != "" {
		t.Fatalf("repeated missing config notice: %q, %v", notice, err)
	}
}

func TestLiveLookReloadRefusesCadenceChanges(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"crt_hz", "48"}, {"pulldown", "true"},
		{"nominal_hz", "120"}, {"fph_slew", "0.002"},
		{"gain", "0.7"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "clip.mkv")
			path := filepath.Join(t.TempDir(), "config.toml")
			for _, p := range []string{input, path} {
				if err := os.WriteFile(p, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			o, err := parsePlay([]string{"--config", path, "--output", "DP-1", "--check", input})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.key+" = "+tc.value+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			c, notice, err := o.ReloadUser()
			if tc.key == "gain" {
				if err != nil || notice != "" || c.Gain != .7 {
					t.Fatalf("live gain: %+v %q %v", c, notice, err)
				}
			} else if err == nil || err.Error() != "needs restart: "+tc.key {
				t.Fatalf("cadence change: %v", err)
			}
		})
	}
}
