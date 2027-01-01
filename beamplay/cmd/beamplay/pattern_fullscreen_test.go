package main

import (
	"beamplay/internal/config"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// pattern's --check path prints the options without opening a window.
// The flag's help promises borderless fullscreen for every pattern.
func TestPatternFullscreen(t *testing.T) {
	path := writeConfig(t, "output = \"DP-1\"\nreference_nits = 270\npeak_nits = 400\nnominal_hz = 240\nfullscreen = false\n")
	for _, tc := range []struct {
		name       string
		configured bool
		flags      []string
		want       bool
	}{
		{"enable", false, []string{"--fullscreen"}, true},
		{"inherit", true, nil, true},
		{"disable", true, []string{"--fullscreen=false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path = writeConfig(t, "output = \"DP-1\"\nreference_nits = 270\npeak_nits = 400\nnominal_hz = 240\nfullscreen = "+strconv.FormatBool(tc.configured)+"\n")
			for _, name := range []string{"t1", "t2", "t4", "t4m"} {
				t.Run(name, func(t *testing.T) {
					f, err := os.CreateTemp(t.TempDir(), "stdout")
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					previous := os.Stdout
					os.Stdout = f
					args := append([]string{"--config", path, "--check", "--out", filepath.Join(t.TempDir(), "match.json")}, tc.flags...)
					err = pattern(append(args, name))
					os.Stdout = previous
					if err != nil {
						t.Fatal(err)
					}
					if _, err := f.Seek(0, 0); err != nil {
						t.Fatal(err)
					}
					var result struct {
						Config         config.Config
						DisplayCreated bool
					}
					if err := json.NewDecoder(f).Decode(&result); err != nil {
						t.Fatal(err)
					}
					if result.DisplayCreated {
						t.Fatal("--check opened a display")
					}
					if result.Config.Fullscreen != tc.want {
						t.Fatalf("Fullscreen=%t, want %t", result.Config.Fullscreen, tc.want)
					}
				})
			}
		})
	}
}
