package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// Device names are quoted strings, not restricted identifiers. Validate and
// Save must not accept an offset that makes the next launch unreadable.
func TestDeviceEqualsRoundTrip(t *testing.T) {
	// This is a file the current parser accepts. Escaping '=' in a quoted
	// name works, but Save canonicalizes the name back to a literal '='.
	c, err := Read(strings.NewReader(`audio_device_offset."DAC \u003d headphones" = -0.125`))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Save accepted the device name but Load rejects its own file: %v", err)
	}
	if got.AudioDeviceOffsets["DAC = headphones"] != -.125 {
		t.Fatalf("offset lost: %v", got.AudioDeviceOffsets)
	}
}

func TestEditDeviceEqualsPreservesLine(t *testing.T) {
	const base = "# mine\n  audio_device_offset.\"DAC = \\\"headphones\\\" #1\" = -0.125 # keep\n"
	const key = `audio_device_offset."DAC = \"headphones\" #1"`
	text, c, errs := Edit(base, []Assignment{{key, "0.25"}})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if want := strings.Replace(base, "-0.125", "0.25", 1); text != want {
		t.Fatalf("edited %q want %q", text, want)
	}
	if c.AudioDeviceOffsets[`DAC = "headphones" #1`] != .25 {
		t.Fatal(c.AudioDeviceOffsets)
	}
}
