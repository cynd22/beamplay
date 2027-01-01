package main

import (
	"beamplay/internal/config"
	"beamplay/shaders"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func configGet(t *testing.T, path string) configView {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := configCmd([]string{"get", "--config", path, "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("get: %v %s", err, stderr.String())
	}
	var v configView
	if err := json.Unmarshal(stdout.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func configSet(path string, pairs ...string) (stdout, stderr string, err error) {
	var o, e bytes.Buffer
	err = configCmd(append([]string{"set", "--config", path}, pairs...), &o, &e)
	return o.String(), e.String(), err
}

func TestConfigGetMissingFilePrintsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beamplay", "config.toml")
	v := configGet(t, path)
	if v.Exists || v.Path != path {
		t.Fatalf("path %q exists %v", v.Path, v.Exists)
	}
	if !reflect.DeepEqual(v.Values, v.Defaults) {
		t.Error("a missing file must report the defaults as values")
	}
	// Every key the config package knows is present, generically.
	for k := range config.Values(config.Default()) {
		if _, ok := v.Values[k]; !ok {
			t.Errorf("values lacks %s", k)
		}
	}
	if v.Values["white_nits"] != "120" || v.Values["audio_lang"] != `"jpn,ja"` || v.Values["fph_slew"] != "0.001" {
		t.Errorf("spelling: %q %q %q", v.Values["white_nits"], v.Values["audio_lang"], v.Values["fph_slew"])
	}
	if !reflect.DeepEqual(v.LiveKeys, abLiveKeys) {
		t.Errorf("live_keys %v", v.LiveKeys)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("get created the file")
	}
}

func TestConfigSetRoundTripPreservesOtherKeys(t *testing.T) {
	// A sparse preset with a comment and a per-device offset.
	path := writeConfig(t, "# my preset\nmask = false\nphosphor_decay = 0.25\naudio_device_offset.\"BT # one\" = -0.2\n")
	out, stderr, err := configSet(path, "white_nits=110", "audio_lang=eng", `tube_primaries="smpte-c"`, "gain=0.1")
	if err != nil {
		t.Fatal(err, stderr)
	}
	var printed configView
	if err := json.Unmarshal([]byte(out), &printed); err != nil {
		t.Fatal(err, out)
	}
	got := configGet(t, path)
	if !reflect.DeepEqual(printed, got) || !got.Exists {
		t.Fatalf("set printed %v, get %v", printed, got)
	}
	want := map[string]string{"white_nits": "110", "audio_lang": `"eng"`, "tube_primaries": `"smpte-c"`, "gain": "0.1",
		"mask": "false", "phosphor_decay": "0.25", `audio_device_offset."BT # one"`: "-0.2"}
	for k, v := range want {
		if got.Values[k] != v {
			t.Errorf("%s = %q, want %q", k, got.Values[k], v)
		}
	}
	// Everything else is untouched (at its default here).
	for k, v := range got.Defaults {
		if _, set := want[k]; !set && got.Values[k] != v {
			t.Errorf("%s changed to %q", k, got.Values[k])
		}
	}
	// The written file loads with the real parser to the same values.
	c, err := config.Load(path)
	if err != nil || c.WhiteNits != 110 || c.AudioLang != "eng" || c.Mask || c.Gain != 0.1 || c.AudioDeviceOffsets["BT # one"] != -0.2 {
		t.Fatal(c, err)
	}
	// Setting a value back from get's spelling is a no-op.
	before, _ := os.ReadFile(path)
	if _, _, err := configSet(path, "audio_lang="+got.Values["audio_lang"], "gain="+got.Values["gain"]); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Errorf("round trip changed the file:\n%s\n%s", before, after)
	}
}

func TestConfigSetInvalidWritesNothing(t *testing.T) {
	text := "white_nits = 150\n# keep me\n"
	path := writeConfig(t, text)
	missing := filepath.Join(t.TempDir(), "absent.toml")
	for _, pairs := range [][]string{
		{"white_nits=110", "gain=9"},     // out of range after a valid pair
		{"white_nits=abc"},               // unparsable
		{"pq_mapping=sideways"},          // rejected by Validate
		{"mask_transmission=0.5"},        // parser refuses
		{"beam=true"},                    // never saved on
		{"white_nits"},                   // no '='
		{"white_nits=110\nmask = false"}, // line injection
		{"first_launch_complete=true"},   // accepted by Load, not a setting
		{"nosuch=1", "white_nits=100"},   // unknown key
		{"fullscreen=maybe", "width=-5"}, // two errors
	} {
		for _, p := range []string{path, missing} {
			_, stderr, err := configSet(p, pairs...)
			if err == nil {
				t.Errorf("%v accepted", pairs)
			}
			if stderr == "" {
				t.Errorf("%v: no key: message on stderr", pairs)
			}
		}
		if b, _ := os.ReadFile(path); string(b) != text {
			t.Fatalf("%v modified the file: %q", pairs, b)
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("%v created a file", pairs)
		}
	}
}

func TestConfigSetUnknownKeyErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.toml")
	_, stderr, err := configSet(path, "nosuch=1")
	if err == nil || !strings.HasPrefix(stderr, "nosuch: ") || !strings.Contains(stderr, "unknown key") {
		t.Fatalf("err %v stderr %q", err, stderr)
	}
	_, stderr, _ = configSet(path, "fullscreen=maybe", "width=-5")
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "fullscreen: ") || !strings.HasPrefix(lines[1], "width: ") {
		t.Fatalf("stderr %q", stderr)
	}
}

// set edits the file in place: comments, order and untouched keys stay,
// only the touched lines change, and no default gets pinned.
func TestConfigSetEditsInPlace(t *testing.T) {
	text := "# example config\n\n# brightness\nwhite_nits = 150   # was 120\n  mask = false\naudio_lang = \"jpn\" # first\ngain = 0.2\n"
	path := writeConfig(t, text)
	if _, stderr, err := configSet(path, "white_nits=110", "audio_lang=eng", "phosphor_decay=0.3"); err != nil {
		t.Fatal(err, stderr)
	}
	got, _ := os.ReadFile(path)
	want := "# example config\n\n# brightness\nwhite_nits = 110   # was 120\n  mask = false\naudio_lang = \"eng\" # first\ngain = 0.2\nphosphor_decay = 0.3\n"
	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	c, err := config.Load(path)
	if err != nil || c.WhiteNits != 110 || c.AudioLang != "eng" || c.PhosphorDecay != 0.3 || c.Mask || c.Gain != 0.2 {
		t.Fatal(c, err)
	}
	// Setting the same values again leaves the bytes alone.
	if _, stderr, err := configSet(path, "white_nits=110", "audio_lang=eng"); err != nil {
		t.Fatal(err, stderr)
	}
	if again, _ := os.ReadFile(path); string(again) != want {
		t.Fatalf("round trip changed the file: %q", again)
	}

	// A sparse or missing file stays sparse.
	for _, p := range []string{writeConfig(t, ""), filepath.Join(t.TempDir(), "new", "config.toml")} {
		if _, stderr, err := configSet(p, "volume=0.5"); err != nil {
			t.Fatal(err, stderr)
		}
		if b, _ := os.ReadFile(p); string(b) != "volume = 0.5\n" {
			t.Fatalf("%s became %q", p, b)
		}
	}

	// The last duplicate is the one Read uses, so that one is edited; a file
	// without a final newline gets one before an appended key.
	dup := writeConfig(t, "gain = 0.1\ngain = 0.2 # this one")
	if _, stderr, err := configSet(dup, "gain=0.3", "volume=0.4"); err != nil {
		t.Fatal(err, stderr)
	}
	if b, _ := os.ReadFile(dup); string(b) != "gain = 0.1\ngain = 0.3 # this one\nvolume = 0.4\n" {
		t.Fatalf("dup file is %q", b)
	}
}

func TestConfigSetNeverWritesBeamOn(t *testing.T) {
	path := writeConfig(t, "# hand-edited\nbeam = true # oops\nwhite_nits = 150\n")
	if _, stderr, err := configSet(path, "white_nits=120"); err != nil {
		t.Fatal(err, stderr)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "# hand-edited\nbeam = false # oops\nwhite_nits = 120\n" {
		t.Fatalf("got %q", got)
	}
}

// unset removes the key's lines (every duplicate), keeps the rest byte for
// byte and the "# name:" line of a shader, and writes nothing on an error.
func TestConfigUnsetRemovesKeyLines(t *testing.T) {
	text := "# name: Mine\nwhite_nits = 150 # warm\nmask = false\nwhite_nits = 160\n  halation = 0.02\ngain = 0.5\n"
	path := writeConfig(t, text)
	var o, e bytes.Buffer
	if err := configCmd([]string{"unset", "--config", path, "white_nits", "halation", "svm"}, &o, &e); err != nil {
		t.Fatal(err, e.String())
	}
	got, _ := os.ReadFile(path)
	if string(got) != "# name: Mine\nmask = false\ngain = 0.5\n" {
		t.Fatalf("got %q", got)
	}
	var v configView
	if err := json.Unmarshal(o.Bytes(), &v); err != nil || v.Values["white_nits"] != "120" || v.Values["gain"] != "0.5" {
		t.Fatalf("view %v %v", v.Values, err)
	}
	o.Reset()
	e.Reset()
	err := configCmd([]string{"unset", "--config", path, "gain", "nonsense_key"}, &o, &e)
	if err == nil || !strings.Contains(e.String(), "nonsense_key: unknown key") {
		t.Fatalf("err %v stderr %q", err, e.String())
	}
	if again, _ := os.ReadFile(path); string(again) != string(got) {
		t.Fatalf("an error wrote %q", again)
	}
	// A missing file stays missing.
	missing := filepath.Join(t.TempDir(), "none.toml")
	if err := configCmd([]string{"unset", "--config", missing, "gain"}, &o, &e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("unset created the file")
	}
}

func TestConfigKeysJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	// Must not load or validate the file to describe the schema.
	path := writeConfig(t, "invalid configuration")
	if err := configCmd([]string{"keys", "--json", "--config", path}, &stdout, &stderr); err != nil {
		t.Fatal(err, stderr.String())
	}
	var got []config.Key
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(config.Keys())
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.Marshal(got)
	if err != nil || !bytes.Equal(actual, want) {
		t.Fatalf("keys differ: %s\nwant: %s; %v", actual, want, err)
	}
	for _, args := range [][]string{{"keys"}, {"keys", "--json", "extra"}} {
		stdout.Reset()
		if err := configCmd(args, &stdout, &stderr); err == nil || stdout.Len() != 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

// The shader editor groups its fields by these feature objects, so every look
// key must carry one (its owner, or the single fallback group), and the
// features must be exactly the embedded feature files' (shaders.Features).
func TestConfigKeysJSONNamesEachKeysFeature(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := configCmd([]string{"keys", "--json"}, &stdout, &stderr); err != nil {
		t.Fatal(err, stderr.String())
	}
	var rows []struct {
		Name    string      `json:"name"`
		Look    bool        `json:"look"`
		Feature *keyFeature `json:"feature"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	owner := map[string]keyFeature{}
	features := shaders.Features()
	for i, f := range features {
		for _, k := range f.Keys {
			owner[k] = keyFeature{Name: f.Name, Order: i + 1, Idea: f.Summary.Idea, Settings: f.Summary.Settings}
		}
	}
	fallback := *fallbackFeature()
	if fallback.Order <= len(features) {
		t.Errorf("fallback order %d does not sort after the %d features", fallback.Order, len(features))
	}
	seen := map[string]keyFeature{}
	for _, r := range rows {
		want, owned := owner[r.Name]
		switch {
		case owned && (r.Feature == nil || *r.Feature != want):
			t.Errorf("%s: feature %+v, want its owner %+v", r.Name, r.Feature, want)
		case !owned && r.Look && (r.Feature == nil || *r.Feature != fallback):
			t.Errorf("%s: look key owned by no feature file has %+v, want the fallback group", r.Name, r.Feature)
		case !owned && !r.Look && r.Feature != nil:
			t.Errorf("%s: not a look key and owned by no feature, but has %+v", r.Name, r.Feature)
		}
		if r.Feature != nil {
			if prev, ok := seen[r.Feature.Name]; ok && prev != *r.Feature {
				t.Errorf("feature %q described two ways: %+v and %+v", r.Feature.Name, prev, *r.Feature)
			}
			seen[r.Feature.Name] = *r.Feature
		}
	}
	// Every feature that owns a key appears, and nothing else but the fallback.
	for i, f := range features {
		if len(f.Keys) == 0 {
			continue
		}
		got, ok := seen[f.Name]
		if !ok || got.Order != i+1 || got.Idea != f.Summary.Idea || got.Settings != f.Summary.Settings {
			t.Errorf("feature %q (order %d) missing or different in the payload: %+v", f.Name, i+1, got)
		}
		delete(seen, f.Name)
	}
	delete(seen, fallback.Name)
	if len(seen) != 0 {
		t.Errorf("payload names features that are not feature files: %v", seen)
	}
}
