package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type masterCase struct{ Text, Error, Config, Warnings string }
type masterCompatibility struct {
	Revision                    string
	Live, User, Source, Ignored []string
	Cases                       []masterCase
}

func readMasterCompatibility(t *testing.T) masterCompatibility {
	t.Helper()
	b, err := os.ReadFile("testdata/compat-master.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture masterCompatibility
	if err := json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// Recorded by running the pre-refactor config package (1cc5b45, a commit in
// the unpublished development history) in an isolated /tmp tree. The hash includes the partial Config on failure,
// including NaN/Inf, which JSON cannot encode. Warnings are checked too.
// Case IDs are one-based array positions. Error expectations include the
// revised validation messages and the extended present queue range.
func TestReadMatchesMaster(t *testing.T) {
	fixture := readMasterCompatibility(t)
	for id, tc := range fixture.Cases {
		t.Run(fmt.Sprintf("case-%03d", id+1), func(t *testing.T) {
			var warnings bytes.Buffer
			c, err := read(strings.NewReader(tc.Text), &warnings)
			message := ""
			if err != nil {
				message = err.Error()
			}
			// These master cases predate FlashBalance and AudioDriftCorrection.
			// Check their defaults separately,
			// then remove only that field from the original Go-value spelling.
			if !c.AudioDriftCorrection {
				t.Fatalf("%q: master case disabled audio drift correction", tc.Text)
			}
			if c.FlashBalance != 0 {
				t.Fatalf("%q: master case enabled flash balance: %g", tc.Text, c.FlashBalance)
			}
			if c.Diag.OSDWithClient {
				t.Fatalf("%q: master case enabled OSDWithClient", tc.Text)
			}
			masterText := configBeforeGlassHalo(t, c)
			if strings.Count(masterText, ", OSDWithClient:false") != 1 {
				t.Fatal("unexpected OSDWithClient spelling in compatibility Config")
			}
			masterText = strings.Replace(masterText, ", OSDWithClient:false", "", 1)
			if strings.Count(masterText, ", FlashBalance:0") != 1 {
				t.Fatal("unexpected FlashBalance spelling in compatibility Config")
			}
			masterText = strings.Replace(masterText, ", FlashBalance:0", "", 1)
			if strings.Count(masterText, ", AudioDriftCorrection:true") != 1 {
				t.Fatal("unexpected AudioDriftCorrection spelling in compatibility Config")
			}
			masterText = strings.Replace(masterText, ", AudioDriftCorrection:true", "", 1)
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(masterText)))
			wantError := tc.Error
			if wantError == "halation_kernel must be gauss, ring or disc" {
				wantError = "halation_kernel must be gauss, ring, disc or glass"
			}
			if message != wantError || hash != tc.Config || warnings.String() != tc.Warnings {
				t.Errorf("%q: error %q (want %q); Config %s (want %s); warnings %q (want %q)",
					tc.Text, message, wantError, hash, tc.Config, warnings.String(), tc.Warnings)
			}
		})

	}
	for _, pair := range []struct{ got, want []string }{
		{slices.DeleteFunc(slices.Clone(LiveKeys), func(k string) bool {
			return strings.HasPrefix(k, "emitter_") || k == "diffusion_radius" || k == "spot_skirt" || k == "glass_thickness_mm" || k == "glass_panel_width_mm"
		}), fixture.Live}, {slices.DeleteFunc(slices.Clone(UserKeys), func(k string) bool {
			return k == "pacing" || k == "gpu_priority" || k == "subtitle_style" || k == "subtitle_font"
		}), fixture.User},
		{SourceKeys, fixture.Source}, {LiveIgnoredKeys, fixture.Ignored},
	} {
		if !slices.Equal(pair.got, pair.want) {
			t.Errorf("key order %v, master %v", pair.got, pair.want)
		}
	}
}

func TestKeysDescribeEveryStoredValue(t *testing.T) {
	values := Values(Default())
	seen := map[string]bool{}
	for _, k := range Keys() {
		if seen[k.Name] || k.Description == "" {
			t.Errorf("duplicate or undescribed key: %+v", k)
		}
		seen[k.Name] = true
		if k.Legacy || k.Kind == "device-offset" {
			if k.Default != nil {
				t.Errorf("%s has a stored default", k.Name)
			}
			continue
		}
		if !reflect.DeepEqual(values[k.Name], k.Default) {
			t.Errorf("%s default: %v, values: %v", k.Name, k.Default, values[k.Name])
		}
		if k.User == k.Look || k.Source && (!k.Look || !k.Live) {
			t.Errorf("classification: %+v", k)
		}
		delete(values, k.Name)
	}
	if len(values) != 0 {
		t.Errorf("undescribed values: %v", values)
	}
	// Callers cannot mutate the bounds, sentinels or enum choices of the table.
	keys := Keys()
	for i := range keys {
		if len(keys[i].Allowed) > 0 {
			keys[i].Allowed[0] = "changed"
		}
		if keys[i].Min != nil {
			*keys[i].Min = -123456
		}
		if keys[i].Max != nil {
			*keys[i].Max = -123456
		}
		if len(keys[i].Sentinels) > 0 {
			keys[i].Sentinels[0] = -123456
		}
	}
	for _, k := range Keys() {
		if slices.Contains(k.Allowed, "changed") || k.Min != nil && *k.Min == -123456 || k.Max != nil && *k.Max == -123456 || slices.Contains(k.Sentinels, -123456) {
			t.Fatal("Keys returned shared options")
		}
	}
}

func TestEveryKeySetSaveReload(t *testing.T) {
	// Pick a non-default, valid spelling from the independent master fixture
	// for each key. This catches field wiring mistakes even for zero defaults.
	fixture := readMasterCompatibility(t)
	for _, k := range Keys() {
		if k.Legacy {
			continue
		} // Legacy gates are deliberately not writable.
		t.Run(k.Name, func(t *testing.T) {
			name := k.Name
			if k.Kind == "device-offset" {
				name = `audio_device_offset."USB # DAC"`
			}
			value := ""
			for _, tc := range fixture.Cases {
				if tc.Error != "" || strings.Count(tc.Text, "\n") != 1 {
					continue
				}
				key, raw, ok := strings.Cut(strings.TrimSpace(tc.Text), " = ")
				if !ok || key != name {
					continue
				}
				c, err := read(strings.NewReader(tc.Text), &bytes.Buffer{})
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(Values(c)[name], Values(Default())[name]) {
					value = raw
					break
				}
			}
			// This new key has no sample in the unchanged master corpus.
			if name == "pacing" {
				value = `"compositor"`
			}
			if name == "flash_balance" {
				value = "0.5"
			}
			if name == "audio_drift_correction" {
				value = "false"
			}
			if name == "gpu_priority" {
				value = `"high"`
			}
			if name == "subtitle_style" {
				value = `"fansub90s"`
			}
			if name == "subtitle_font" {
				value = `"Missing face,DejaVu Sans"`
			}
			if name == "diffusion_radius" {
				value = "0.0018"
			}
			if name == "spot_skirt" {
				value = "0.02"
			}
			if name == "glass_thickness_mm" {
				value = "12.7"
			}
			if name == "glass_panel_width_mm" {
				value = "605"
			}
			if name == "emitter_layout" {
				value = "true"
			} else if strings.HasPrefix(name, "emitter_") {
				value = "-0.25"
			}
			// beam=true is readable but cannot be set or saved through Edit.
			if name == "beam" {
				value = "false"
			}
			// gamut has only one implemented choice, so exercise that value.
			if value == "" && len(k.Allowed) == 1 {
				value, _ = FormatValue(name, k.Default)
			}
			if value == "" {
				t.Fatal("fixture lacks a non-default valid value")
			}
			text, c, errs := Edit("# retained\n", []Assignment{{name, value}})
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := WriteText(path, text); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path)
			if err != nil || !reflect.DeepEqual(got, c) {
				t.Fatalf("set reload: %+v, %v; want %+v", got, err, c)
			}
			if err := Save(path, c); err != nil {
				t.Fatal(err)
			}
			got, err = Load(path)
			if err != nil || !reflect.DeepEqual(got, c) {
				t.Fatalf("save reload: %+v, %v; want %+v", got, err, c)
			}
			if name == "beam" {
				if _, _, errs := Edit("", []Assignment{{name, "true"}}); len(errs) != 1 || errs[0].Error() != "beam: the beam always starts off; it is never saved on" {
					t.Fatalf("beam error: %v", errs)
				}
			}
		})
	}
}

// Evaluate the table's range notation independently of Validate, at and on
// either side of every bound. Grouped validation stays in its historical
// order; these checks ensure its limits cannot drift from the exported table.
var rangeNumber = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

func rangeAllows(k Key, v float64, c Config) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	if k.Name == "beam_sigma" && !(c.BeamBloom < v-.05) {
		return false
	}
	limits, _, _ := strings.Cut(k.Range, ";")
	limits = strings.ReplaceAll(limits, "beam_sigma - 0.05", strconv.FormatFloat(c.BeamSigma-.05, 'g', -1, 64))
	for _, option := range strings.Split(limits, " or ") {
		if option[0] != '[' && option[0] != '(' {
			n, err := strconv.ParseFloat(option, 64)
			if err == nil && v == n {
				return true
			}
			continue
		}
		loText, hiText, _ := strings.Cut(option[1:len(option)-1], ",")
		lo, errLo := strconv.ParseFloat(loText, 64)
		hi, errHi := strconv.ParseFloat(hiText, 64)
		if errLo != nil || errHi != nil {
			panic("invalid table interval: " + option)
		}
		lower := v >= lo
		upper := v <= hi
		if option[0] == '(' {
			lower = v > lo
		}
		if option[len(option)-1] == ')' {
			upper = v < hi
		}
		if lower && upper {
			return true
		}
	}
	return false
}
func TestKeyRangesAgreeWithValidator(t *testing.T) {
	for _, e := range keyTable {
		if e.Kind == "enum" {
			for _, value := range append(append([]string(nil), e.Allowed...), "invalid-option", "") {
				c := Default()
				if err := e.set(&c, strconv.Quote(value)); err != nil {
					t.Fatal(err)
				}
				if got, want := c.Validate() == nil, slices.Contains(e.Allowed, value); got != want {
					t.Errorf("%s=%q: valid %v, want %v", e.Name, value, got, want)
				}
			}
		}
		if e.Kind != "int" && e.Kind != "float" {
			continue
		}
		if e.Range == "" {
			t.Fatalf("%s has no range", e.Name)
		}
		candidates := []float64{-1, 0, 1, math.NaN(), math.Inf(1), math.Inf(-1)}
		bounds := rangeNumber.FindAllString(e.Range, -1)
		for _, bound := range []*float64{e.Min, e.Max} {
			if bound != nil {
				bounds = append(bounds, strconv.FormatFloat(*bound, 'g', -1, 64))
			}
		}
		for _, value := range e.Sentinels {
			bounds = append(bounds, strconv.FormatFloat(value, 'g', -1, 64))
		}
		for _, bound := range bounds {
			n, _ := strconv.ParseFloat(bound, 64)
			delta := .000001
			if e.Kind == "int" {
				delta = 1
			}
			candidates = append(candidates, n-delta, n, n+delta)
			if e.Kind == "float" {
				candidates = append(candidates, math.Nextafter(n, math.Inf(-1)), math.Nextafter(n, math.Inf(1)))
			}
		}
		if e.Name == "beam_bloom" {
			n := Default().BeamSigma - .05
			candidates = append(candidates, n, math.Nextafter(n, 0), math.Nextafter(n, 1))
		}
		for _, v := range candidates {
			if e.Kind == "int" && (math.IsNaN(v) || math.IsInf(v, 0)) {
				continue
			}
			c := Default()
			// Bypass the read-time volume clamp to test Validate's actual range.
			switch e.get(c).(type) {
			case int:
				if err := e.set(&c, strconv.Itoa(int(v))); err != nil {
					t.Fatal(err)
				}
				v = float64(int(v))
			case float64:
				if err := e.set(&c, strconv.FormatFloat(v, 'g', -1, 64)); err != nil {
					t.Fatal(err)
				}
				if e.Name == "volume" {
					c.Volume = v
				}
			}
			want := rangeAllows(e.Key, v, c)
			if structured := structuredRangeAllows(e.Key, v, c); structured != want {
				t.Errorf("%s=%v: structured range says %v, text %q says %v", e.Name, v, structured, e.Range, want)
			}
			if got := c.Validate() == nil; got != want {
				t.Errorf("%s=%v: valid %v, table %q says %v", e.Name, v, got, e.Range, want)
			}
		}
	}
}

func TestStringAndDeviceRangesAgreeWithValidator(t *testing.T) {
	// The remaining constraints concern bytes and device names, rather than
	// the interval/enum notation exercised above. Keep their descriptions
	// tied to these explicit boundary checks.
	for _, tc := range []struct{ key, limits string }{
		{"output", "no NUL"},
		{"audio_lang", "at most 64 bytes; no NUL, newline or double quote"},
		{"audio_device_offset.*", "[-10,10]; nonempty device name without NUL"},
	} {
		if got := keysByName[tc.key].Range; got != tc.limits {
			t.Errorf("%s limits %q; update boundary tests for %q", tc.key, got, tc.limits)
		}
	}
	for _, value := range []string{"", "DP # 1", "a\"b\\c", "\r", "\n", "\x00", strings.Repeat("a", 64), strings.Repeat("a", 65), strings.Repeat("é", 32), strings.Repeat("é", 33)} {
		for _, name := range []string{"output", "audio_lang"} {
			c := Default()
			if err := keysByName[name].set(&c, strconv.Quote(value)); err != nil {
				t.Fatal(err)
			}
			want := !strings.ContainsRune(value, 0)
			if name == "audio_lang" {
				want = len(value) <= 64 && !strings.ContainsAny(value, "\x00\n\"")
			}
			if got := c.Validate() == nil; got != want {
				t.Errorf("%s=%q: valid %v, want %v", name, value, got, want)
			}
		}
	}
	for _, name := range []string{"", "\x00", "USB # DAC", "quoted \"device\"", "line\nbreak"} {
		for _, value := range []float64{-10.001, math.Nextafter(-10, math.Inf(-1)), -10, math.Nextafter(-10, 0), 0, math.Nextafter(10, 0), 10, math.Nextafter(10, math.Inf(1)), 10.001, math.NaN(), math.Inf(1), math.Inf(-1)} {
			c := Default()
			c.AudioDeviceOffsets = map[string]float64{name: value}
			want := name != "" && !strings.ContainsRune(name, 0) && !math.IsNaN(value) && !math.IsInf(value, 0) && math.Abs(value) <= 10
			if got := c.Validate() == nil; got != want {
				t.Errorf("device %q=%v: valid %v, want %v", name, value, got, want)
			}
			k := keysByName["audio_device_offset.*"].Key
			structured := name != "" && !strings.ContainsRune(name, 0) && structuredRangeAllows(k, value, c)
			if structured != want {
				t.Errorf("device %q=%v: structured range says %v, want %v", name, value, structured, want)
			}
		}
	}
}

// Evaluate exported numeric metadata independently of both the text range
// parser above and the production validators. Cross-key notes are checked
// explicitly because they are deliberately prose, not executable expressions.
func structuredRangeAllows(k Key, v float64, c Config) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	interval := (k.Min == nil || v > *k.Min || k.MinInclusive && v == *k.Min) &&
		(k.Max == nil || v < *k.Max || k.MaxInclusive && v == *k.Max)
	if !interval && !slices.Contains(k.Sentinels, v) {
		return false
	}
	if k.Name == "beam_sigma" || k.Name == "beam_bloom" {
		return c.BeamBloom < c.BeamSigma-.05
	}
	return true
}

func TestCrossKeyRangeNotesAgreeWithValidator(t *testing.T) {
	for _, name := range []string{"beam_sigma", "beam_bloom"} {
		if keysByName[name].Note != "beam_bloom < beam_sigma - 0.05." {
			t.Fatalf("%s: update cross-key boundary tests for %q", name, keysByName[name].Note)
		}
	}
	for _, sigma := range []float64{0, math.Nextafter(.05, 0), .05, math.Nextafter(.05, 1), .1, .32, .5, math.Nextafter(.5, 1)} {
		edge := sigma - .05
		for _, bloom := range []float64{0, math.Nextafter(edge, math.Inf(-1)), edge, math.Nextafter(edge, math.Inf(1))} {
			c := Default()
			c.BeamSigma, c.BeamBloom = sigma, bloom
			want := structuredRangeAllows(keysByName["beam_sigma"].Key, sigma, c) && structuredRangeAllows(keysByName["beam_bloom"].Key, bloom, c)
			if got := c.Validate() == nil; got != want {
				t.Errorf("sigma %g bloom %g: valid %v, metadata says %v", sigma, bloom, got, want)
			}
		}
	}
}

// The earlier parser and config recordings predate the glass halo. Preserve
// their hashes after separately checking the two new values and opt-in.
func configBeforeGlassHalo(t *testing.T, c Config) string {
	t.Helper()
	if c.GlassThicknessMM != 13 || c.GlassPanelWidthMM != 597 || c.HalationKernel == "glass" {
		t.Fatal("recorded case changed glass halo settings")
	}
	text := configBeforeSubtitlePreferences(t, c)
	const fields = ", GlassThicknessMM:13, GlassPanelWidthMM:597"
	if strings.Count(text, fields) != 1 {
		t.Fatal("unexpected glass halo spelling in compatibility Config")
	}
	return strings.Replace(text, fields, "", 1)
}

// Check the newly added user defaults before excluding only those fields from
// older full-Config recordings. Never re-record the historical hashes.
func configBeforeSubtitlePreferences(t *testing.T, c Config) string {
	t.Helper()
	if c.SubtitleStyle != "file" || c.SubtitleFont != "Cantarell,DejaVu Sans,sans-serif" {
		t.Fatal("recorded case changed subtitle defaults")
	}
	if c.Pacing != "off" {
		t.Fatal("recorded case enabled pacing")
	}
	text := fmt.Sprintf("%#v", c)
	const emitters = ", EmitterLayout:false, EmitterX:[3]float64{0, 0, 0}, EmitterY:[3]float64{0, 0, 0}"
	if c.EmitterLayout || c.EmitterX != ([3]float64{}) || c.EmitterY != ([3]float64{}) || strings.Count(text, emitters) != 1 {
		t.Fatal("recorded case changed emitter defaults")
	}
	text = strings.Replace(text, emitters, "", 1)
	if strings.Count(text, `, Pacing:"off"`) != 1 {
		t.Fatal("unexpected pacing spelling")
	}
	text = strings.Replace(text, `, Pacing:"off"`, "", 1)
	if c.GPUPriority != "default" {
		t.Fatal("recorded case changed GPU priority default")
	}
	const priority = `GPUPriority:"default", `
	if strings.Count(text, priority) != 1 {
		t.Fatal("unexpected GPU priority spelling")
	}
	text = strings.Replace(text, priority, "", 1)
	const fields = `, SubtitleStyle:"file", SubtitleFont:"Cantarell,DejaVu Sans,sans-serif"`
	if strings.Count(text, fields) != 1 {
		t.Fatal("unexpected subtitle preference spelling in compatibility Config")
	}
	text = strings.Replace(text, fields, "", 1)
	const nearbyLight = ", DiffusionRadius:0, SpotSkirt:0"
	if c.DiffusionRadius != 0 || c.SpotSkirt != 0 || strings.Count(text, nearbyLight) != 1 {
		t.Fatal("unexpected diffusion radius or spot skirt in compatibility Config")
	}
	return strings.Replace(text, nearbyLight, "", 1)
}
