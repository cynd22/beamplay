package config

import (
	"io"
	"reflect"
	"strings"
	"testing"
)

// Accepted configs and valid device names must survive spelling and parsing
// without changing values.
func FuzzConfigRoundTrip(f *testing.F) {
	for _, s := range []string{"", "output = \"DP-1\"", "audio_device_offset.\"USB DAC\" = 0.1", "beam_sigma = 0.4\nbeam_bloom = 0.1", "subtitle_font = \"Sans #1\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := read(strings.NewReader(s), io.Discard)
		if err != nil {
			return
		}
		text, err := spell(c, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		got, err := read(strings.NewReader(text), io.Discard)
		if err != nil || !reflect.DeepEqual(Values(c), Values(got)) {
			t.Fatalf("accepted config does not round trip: %v", err)
		}
		layered, err := Layer(Default(), s)
		if err != nil {
			return
		}
		if err := layered.Validate(); err != nil {
			t.Fatal(err)
		}
	})
}

// Every validated device name survives spelling/parsing. Removed the original
// '=' exclusion because that defect is fixed; its existing seed now exercises
// the fix.
func FuzzDeviceOffsetRoundTrip(f *testing.F) {
	for _, s := range []string{"USB DAC", "=", "a#b", "\\", "\"", "\n", "a\x00b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		c := Default()
		c.AudioDeviceOffsets = map[string]float64{name: 0.1}
		if c.Validate() != nil {
			return
		}
		text, err := spell(c, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		got, err := read(strings.NewReader(text), io.Discard)
		if err != nil || !reflect.DeepEqual(Values(c), Values(got)) {
			t.Fatalf("valid device name %q does not round trip: %v", name, err)
		}
	})
}
