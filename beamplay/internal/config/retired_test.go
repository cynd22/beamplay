package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Test-only keys: no production spelling is retired by this change. Tests
// touching this list or stderr must remain sequential.
const retiredTestKey = "test_only_retired_key"
const retiredTestKey2 = "test_only_retired_other"

func installRetiredTestKeys(t *testing.T) {
	t.Helper()
	for _, k := range []string{retiredTestKey, retiredTestKey2} {
		if _, active := Values(Default())[k]; active || retiredKeys[k] {
			t.Fatalf("test key already exists: %s", k)
		}
		retiredKeys[k] = true
		t.Cleanup(func() { delete(retiredKeys, k) })
	}
}

func captureConfigStderr(t *testing.T, run func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()
	run()
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func retiredTestText() string {
	return "# saved shader\r\nwhite_nits = 173 # keep\r\n" +
		retiredTestKey + " = 123\r\n" + retiredTestKey2 + " = \"old value\"\r\n" +
		retiredTestKey + " = false # duplicate\r\ngain = 0.8\r\n"
}

func TestRetiredKeysLoadAndWarn(t *testing.T) {
	installRetiredTestKeys(t)
	dir := t.TempDir()
	for _, shader := range []bool{false, true} {
		path := filepath.Join(dir, fmt.Sprintf("shader-%t.toml", shader))
		source := retiredTestText()
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		warnings := captureConfigStderr(t, func() {
			var c Config
			var err error
			if shader {
				c, err = LayerFile(Default(), path)
			} else {
				c, err = Load(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			want := Default()
			want.WhiteNits, want.Gain = 173, .8
			if !reflect.DeepEqual(c, want) {
				t.Fatalf("ignored keys changed config: %+v", c)
			}
		})
		want := fmt.Sprintf("config warning: %q: retired keys ignored: %q, %q; save again to remove them\n", path, retiredTestKey, retiredTestKey2)
		if warnings != want {
			t.Fatalf("warnings %q, want %q", warnings, want)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != source {
			t.Fatalf("load changed file: %q, %v", after, err)
		}
	}
	// Repeated text validation is silent (there is no filename to report).
	if warnings := captureConfigStderr(t, func() {
		if _, err := Read(strings.NewReader(retiredTestText())); err != nil {
			t.Fatal(err)
		}
		if _, err := Layer(Default(), retiredTestText()); err != nil {
			t.Fatal(err)
		}
	}); warnings != "" {
		t.Fatal(warnings)
	}
}

func TestRetiredKeysKeepUnknownKeysStrict(t *testing.T) {
	installRetiredTestKeys(t)
	text := retiredTestKey + " = 1\nwhiet_nits = 173\n"
	_, err := Read(strings.NewReader(text))
	if err == nil || err.Error() != `config line 2: unknown key "whiet_nits"` {
		t.Fatalf("unknown-key error: %v", err)
	}
	_, err = Layer(Default(), text)
	if err == nil || err.Error() != `shader line 2: unknown key "whiet_nits"` {
		t.Fatalf("shader error: %v", err)
	}
	if _, err := Read(strings.NewReader(retiredTestKey + " = 1\ngain = 2\n")); err == nil {
		t.Fatal("active key validation bypassed")
	}
	if _, _, errs := Edit(retiredTestText(), []Assignment{{retiredTestKey, "1"}}); len(errs) != 1 {
		t.Fatalf("retired key accepted as a new edit: %v", errs)
	}
}

func TestRetiredKeysDroppedOnSave(t *testing.T) {
	installRetiredTestKeys(t)
	source := retiredTestText()
	c, err := Read(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"config", "shader", "text", "edit", "unset"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "saved.toml")
			warnings := captureConfigStderr(t, func() {
				var err error
				switch mode {
				case "config":
					err = Save(path, c)
				case "shader":
					err = SaveLook(path, "Old shader", c, Default())
				case "text":
					err = WriteText(path, source)
				case "edit":
					text, _, errs := Edit(source, []Assignment{{"white_nits", "173"}})
					if len(errs) != 0 {
						t.Fatal(errs)
					}
					err = WriteText(path, text)
				case "unset":
					text, _, errs := Unset(source, []string{"mask_strength"})
					if len(errs) != 0 {
						t.Fatal(errs)
					}
					err = WriteText(path, text)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			if (mode == "config" || mode == "shader") && warnings != "" {
				t.Fatal(warnings)
			}
			if mode != "config" && mode != "shader" && strings.Count(warnings, "\n") != 1 {
				t.Fatalf("save warnings %q", warnings)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), retiredTestKey) || strings.Contains(string(b), retiredTestKey2) {
				t.Fatalf("retired key saved: %s", b)
			}
			if mode != "config" && mode != "shader" && string(b) != "# saved shader\r\nwhite_nits = 173 # keep\r\ngain = 0.8\r\n" {
				t.Fatalf("unrelated text changed: %q", b)
			}
			warnings = captureConfigStderr(t, func() {
				got, err := Load(path)
				if err != nil || !reflect.DeepEqual(got, c) {
					t.Fatalf("round trip: %+v, %v", got, err)
				}
			})
			if warnings != "" {
				t.Fatalf("saved file warns: %s", warnings)
			}
		})
	}
}
