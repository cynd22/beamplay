package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Baseline: 1cc5b45e2d9d86863f731293378bf8594d364565
// (a commit in the unpublished development history).
// Each digest covers the complete Config, Values JSON bytes, canonical Save
// bytes and the Config layered over userBase. Walk all preset subfolders;
// suggested.toml is a catalog, whose existing parser error is recorded.
func presetSnapshot(t *testing.T) map[string]string {
	t.Helper()
	// Preserve the pre-feature baseline, while checking the new setting is off.
	// Shadow only added fields; every original JSON field keeps its order/value.
	type masterConfig struct {
		Config
		Pacing               string      `json:",omitempty"`
		GPUPriority          string      `json:",omitempty"`
		FlashBalance         float64     `json:",omitempty"`
		AudioDriftCorrection bool        `json:",omitempty"`
		SubtitleStyle        string      `json:",omitempty"`
		SubtitleFont         string      `json:",omitempty"`
		DiffusionRadius      float64     `json:",omitempty"`
		SpotSkirt            float64     `json:",omitempty"`
		GlassThicknessMM     float64     `json:",omitempty"`
		GlassPanelWidthMM    float64     `json:",omitempty"`
		EmitterLayout        bool        `json:",omitempty"`
		EmitterX, EmitterY   *[3]float64 `json:",omitempty"`
	}
	out := map[string]string{}
	visit := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d != nil && d.IsDir() || filepath.Ext(path) != ".toml" {
			return nil
		}
		name, err := filepath.Rel("../../presets", path)
		if err != nil {
			return err
		}
		if filepath.ToSlash(name) == "look/sd480-qd-oled.toml" {
			return nil // the new preset is compared separately against SD 480
		}
		c, err := Load(path)
		if err != nil {
			if name != "suggested.toml" {
				return err
			}
			out[filepath.ToSlash(name)] = err.Error()
			return nil
		}
		text, err := spell(c, func(string) bool { return true })
		if err != nil {
			return err
		}
		layered, err := LayerFile(userBase(), path)
		if err != nil {
			return err
		}
		pathSaved := filepath.Join(t.TempDir(), "saved.toml")
		if err := Save(pathSaved, c); err != nil {
			return err
		}
		saved, err := os.ReadFile(pathSaved)
		if err != nil {
			return err
		}
		if string(saved) != text {
			return fmt.Errorf("Save and spell disagree: %s", name)
		}
		if c.FlashBalance != 0 || layered.FlashBalance != 0 {
			return fmt.Errorf("%s: flash balance must stay off (loaded %g, layered %g)", name, c.FlashBalance, layered.FlashBalance)
		}
		if !c.AudioDriftCorrection || !layered.AudioDriftCorrection {
			return fmt.Errorf("%s: audio drift correction must stay on", name)
		}
		// Save still must match the complete spell output above. Only the new
		// default line and value are excluded from the historical digest.
		if strings.Count(string(saved), "flash_balance = 0\n") != 1 {
			return fmt.Errorf("%s: expected one saved default flash_balance", name)
		}
		savedMaster := strings.Replace(string(saved), "flash_balance = 0\n", "", 1)
		if strings.Count(savedMaster, "audio_drift_correction = true\n") != 1 {
			return fmt.Errorf("%s: expected one saved default audio_drift_correction", name)
		}
		savedMaster = strings.Replace(savedMaster, "audio_drift_correction = true\n", "", 1)
		if c.Pacing != "off" || layered.Pacing != "off" || strings.Count(savedMaster, `pacing = "off"`+"\n") != 1 {
			return fmt.Errorf("%s: unexpected pacing default", name)
		}
		savedMaster = strings.Replace(savedMaster, `pacing = "off"`+"\n", "", 1)
		if c.GPUPriority != "default" || layered.GPUPriority != userBase().GPUPriority {
			return fmt.Errorf("%s: unexpected GPU priority", name)
		}
		for _, line := range []string{`gpu_priority = "default"` + "\n", `subtitle_style = "file"` + "\n", `subtitle_font = "Cantarell,DejaVu Sans,sans-serif"` + "\n"} {
			if strings.Count(savedMaster, line) != 1 {
				return fmt.Errorf("%s: expected one saved default %s", name, line)
			}
			savedMaster = strings.Replace(savedMaster, line, "", 1)
		}
		if layered.SubtitleStyle != userBase().SubtitleStyle || layered.SubtitleFont != userBase().SubtitleFont {
			return fmt.Errorf("%s: shader changed subtitle preferences", name)
		}
		if c.GlassThicknessMM != 13 || c.GlassPanelWidthMM != 597 || c.HalationKernel == "glass" ||
			layered.GlassThicknessMM != 13 || layered.GlassPanelWidthMM != 597 || layered.HalationKernel == "glass" {
			return fmt.Errorf("%s: unexpected glass halo settings", name)
		}
		for _, line := range []string{"glass_thickness_mm = 13\n", "glass_panel_width_mm = 597\n"} {
			if strings.Count(savedMaster, line) != 1 {
				return fmt.Errorf("%s: expected one saved glass halo setting %q", name, line)
			}
			savedMaster = strings.Replace(savedMaster, line, "", 1)
		}
		masterValues := Values(c)
		for _, field := range []struct {
			key     string
			layered float64
		}{{"diffusion_radius", layered.DiffusionRadius}, {"spot_skirt", layered.SpotSkirt}} {
			line := field.key + " = 0\n"
			if masterValues[field.key] != float64(0) || field.layered != 0 || strings.Count(savedMaster, line) != 1 {
				return fmt.Errorf("%s: unexpected %s", name, field.key)
			}
			savedMaster = strings.Replace(savedMaster, line, "", 1)
			delete(masterValues, field.key)
		}
		delete(masterValues, "glass_thickness_mm")
		delete(masterValues, "glass_panel_width_mm")
		delete(masterValues, "pacing")
		if masterValues["flash_balance"] != float64(0) {
			return fmt.Errorf("%s: unexpected flash_balance value %v", name, masterValues["flash_balance"])
		}
		delete(masterValues, "flash_balance")
		if masterValues["audio_drift_correction"] != true {
			return fmt.Errorf("%s: unexpected audio_drift_correction value %v", name, masterValues["audio_drift_correction"])
		}
		delete(masterValues, "audio_drift_correction")
		if masterValues["subtitle_style"] != "file" || masterValues["subtitle_font"] != "Cantarell,DejaVu Sans,sans-serif" {
			return fmt.Errorf("%s: unexpected subtitle defaults", name)
		}
		if masterValues["gpu_priority"] != "default" {
			return fmt.Errorf("%s: unexpected GPU priority value", name)
		}
		delete(masterValues, "gpu_priority")
		delete(masterValues, "subtitle_style")
		delete(masterValues, "subtitle_font")
		if c.EmitterLayout || layered.EmitterLayout || c.EmitterX != ([3]float64{}) || c.EmitterY != ([3]float64{}) ||
			layered.EmitterX != ([3]float64{}) || layered.EmitterY != ([3]float64{}) {
			return fmt.Errorf("%s: expected all emitter settings off and zero", name)
		}
		for key, value := range masterValues {
			if !strings.HasPrefix(key, "emitter_") {
				continue
			}
			line := fmt.Sprintf("%s = %v\n", key, value)
			if strings.Count(savedMaster, line) != 1 {
				return fmt.Errorf("%s: expected one saved default %s", name, line)
			}
			savedMaster = strings.Replace(savedMaster, line, "", 1)
			delete(masterValues, key)
		}
		values, err := json.Marshal(masterValues)
		if err != nil {
			return err
		}
		data, err := json.Marshal(struct {
			Loaded, Layered masterConfig
			Saved           string
			Values          json.RawMessage
		}{masterConfig{Config: c}, masterConfig{Config: layered}, savedMaster, values})
		if err != nil {
			return err
		}
		// The baseline predates this runtime-only KMS switch. Presets must
		// leave it off; omit its zero value to keep the original hashes.
		if c.Diag.OSDWithClient || layered.Diag.OSDWithClient {
			return fmt.Errorf("%s: preset enabled OSDWithClient", name)
		}
		data = bytes.ReplaceAll(data, []byte(`,"OSDWithClient":false`), nil)
		out[filepath.ToSlash(name)] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	}
	if err := filepath.WalkDir("../../presets", visit); err != nil {
		t.Fatal(err)
	}
	if err := visit("../../config.example.toml", nil, nil); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPresetsMatchMaster(t *testing.T) {
	b, err := os.ReadFile("testdata/presets-master.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	warnings := captureConfigStderr(t, func() { got = presetSnapshot(t) })
	if warnings != "" {
		t.Fatalf("presets produced warnings: %s", warnings)
	}
	if !reflect.DeepEqual(got, want) {
		for name, digest := range got {
			if digest != want[name] {
				t.Errorf("%s: got %s, master %s", name, digest, want[name])
			}
		}
		for name := range want {
			if _, ok := got[name]; !ok {
				t.Errorf("missing preset %s", name)
			}
		}
	}
}
