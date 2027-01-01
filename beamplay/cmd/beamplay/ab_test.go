package main

import (
	"beamplay/internal/config"
	"beamplay/internal/player"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestABMismatchSplitsLiveAndFixedKeys(t *testing.T) {
	a := config.Default()
	b := a
	b.WhiteNits, b.Mask, b.TubeLines, b.ScanlineFit, b.CRTHz, b.PhosphorDecay = 150, false, 480, "fill", 120, .2
	b.AudioOffsetSeconds = .1
	b.AudioDeviceOffsets = map[string]float64{"usb": .05}
	live, fixed := abMismatch(a, b)
	if len(fixed) != 0 {
		t.Fatalf("live-switchable keys refused: %v", fixed)
	}
	for _, k := range []string{"white_nits", "mask", "tube_lines", "scanline_fit", "crt_hz", "phosphor_decay"} {
		if !slices.Contains(live, k) {
			t.Fatalf("%s missing from live keys %v", k, live)
		}
	}
	b.Output, b.PQMapping, b.PresentQueue = "HDMI-1", "relative", 4
	if _, fixed = abMismatch(a, b); !slices.Equal(fixed, []string{"output", "pq_mapping", "present_queue"}) {
		t.Fatalf("fixed keys %v", fixed)
	}
}

// The CRT look keys switch live (compare keys 1-9 flip between look presets).
func TestLookKeysSwitchLive(t *testing.T) {
	a := config.Default()
	b := a
	b.MaskType, b.MaskStripe, b.MaskCell, b.MaskCut = "slot", 2, 6, .9
	b.Diffusion, b.Halation, b.HalationRadius, b.HalationShape = .07, .1, .1, .3
	b.TubePrimaries, b.TubeWhiteK, b.TubeGamma, b.VideoLink = "trinitron", 9300, 2.5, "svideo"
	live, fixed := abMismatch(a, b)
	if len(fixed) != 0 || len(live) != 12 {
		t.Fatalf("live %v fixed %v", live, fixed)
	}
}

func writePreset(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Presets that differ on a key that cannot switch live are refused, with the
// key named, before any media or window is opened.
func TestParseABRefusesFixedKeyDifference(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "not media")
	a := writePreset(t, dir, "a.toml", "output = \"DP-1\"\nwhite_nits = 194\n")
	b := writePreset(t, dir, "b.toml", "output = \"DP-1\"\nwhite_nits = 150\nwidth = 1920\n")
	_, err := parseAB([]string{"--a", a, "--b", b, clip}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "must agree on width") {
		t.Fatalf("err = %v", err)
	}
	// --fullscreen makes width/height irrelevant; the next failure is the
	// fake clip, i.e. the presets were accepted.
	_, err = parseAB([]string{"--a", a, "--b", b, "--fullscreen", clip}, time.Now())
	if err == nil || strings.Contains(err.Error(), "must agree") {
		t.Fatalf("fullscreen presets refused: %v", err)
	}
	if _, err = parseAB([]string{"--a", a, "--b", filepath.Join(dir, "missing.toml"), clip}, time.Now()); err == nil {
		t.Fatal("missing preset B accepted")
	}
	if _, err = parseAB([]string{"--a", a, "--b", a, "--loop", "0", clip}, time.Now()); err == nil {
		t.Fatal("zero loop accepted")
	}
}

func TestABReportNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	// A media filename that matches a status must not change that status.
	o := abOptions{play: playOptions{Path: "quit"}, a: config.Default(), b: config.Default(), pathA: "a.toml", pathB: "b.toml", out: filepath.Join(dir, "ab.json"), differing: []string{"white_nits"}}
	s := player.NewABSession(5, 8, 10, 3)
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	first, err := writeABReport(o, s, "quit", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := writeABReport(o, s, "complete", now)
	if err != nil || second == first {
		t.Fatalf("second report %q err %v", second, err)
	}
	var r player.ABReport
	b, _ := os.ReadFile(first)
	if err := json.Unmarshal(b, &r); err != nil || r.Status != "quit" || r.Seed != 3 || r.A.Path != "a.toml" || r.Start != 5 || r.Loop != 8 {
		t.Fatalf("first report %s err %v", b, err)
	}
}

func TestABOutputLocation(t *testing.T) {
	clip := tracksFixture(t)
	preset := writePreset(t, t.TempDir(), "a.toml", "output = \"DP-1\"\n")
	now := time.Date(2026, 11, 9, 12, 34, 56, 0, time.UTC)
	for _, mode := range []string{"xdg", "home", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_STATE_HOME", "")
			args := []string{"--a", preset, "--b", preset, "--loop", "1", "--check"}
			want := filepath.Join(dir, ".local", "state", "beamplay", "ab", "ab-20261109-123456.json")
			switch mode {
			case "xdg":
				t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "custom-state"))
				want = filepath.Join(dir, "custom-state", "beamplay", "ab", "ab-20261109-123456.json")
			case "explicit":
				want = filepath.Join(dir, "custom-output", "results.json")
				args = append(args, "--out", want)
			}
			o, err := parseAB(append(args, clip), now)
			if err != nil {
				t.Fatal(err)
			}
			if o.out != want {
				t.Fatalf("output = %q, want %q", o.out, want)
			}
			if _, err := os.Stat(filepath.Dir(want)); !os.IsNotExist(err) {
				t.Fatalf("--check parsing created an output directory: %v", err)
			}
			path, err := writeABReport(o, player.NewABSession(0, 1, 10, 3), "quit", now)
			if err != nil || path != want {
				t.Fatalf("write report = %q, %v; want %q", path, err, want)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestABReportMediaIdentity(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	o := abOptions{a: config.Default(), b: config.Default(), out: filepath.Join(dir, "ab.json")}
	s := player.NewABSession(0, 1, 10, 3)
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	var identities []string
	for _, mediaPath := range []string{
		filepath.Join(dir, "private-folder-a", "episode.mkv"),
		filepath.Join("private-folder-a", "episode.mkv"),
		filepath.Join(dir, "private-folder-b", "episode.mkv"),
	} {
		o.play.Path = mediaPath
		path, err := writeABReport(o, s, "error: could not read "+mediaPath, now)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var r player.ABReport
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^episode\.mkv \[sha256:[0-9a-f]{12}\]$`).MatchString(r.File) {
			t.Fatalf("media identity = %q", r.File)
		}
		if strings.Contains(string(b), "private-folder") || strings.Contains(string(b), dir) {
			t.Fatalf("media directory leaked in report: %s", b)
		}
		if r.Status != "error: could not read "+r.File {
			t.Fatalf("status = %q", r.Status)
		}
		identities = append(identities, r.File)
	}
	if identities[0] != identities[1] || identities[0] == identities[2] {
		t.Fatalf("identities should agree for relative/absolute paths and differ across folders: %v", identities)
	}
}
