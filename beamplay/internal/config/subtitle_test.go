package config

import (
	"strconv"
	"strings"
	"testing"
)

func TestSubtitleFontValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"Cantarell,DejaVu Sans,sans-serif", true},
		{"Missing family", true}, // lookup falls back at render setup
		{"  Cantarell , DejaVu Sans  ", true},
		{`A "quoted" face`, true},
		{strings.Repeat("a", 256), true},
		{strings.Repeat("a", 257), false},
		{"", false}, {" , \t, ", false}, {"a\x00b", false}, {"a\nb", false}, {"a\rb", false},
	} {
		c := Default()
		if err := keysByName["subtitle_font"].set(&c, strconv.Quote(tc.value)); err != nil {
			t.Fatal(err)
		}
		if got := c.Validate() == nil; got != tc.valid {
			t.Errorf("font %q valid=%v want %v", tc.value, got, tc.valid)
		}
	}
}
