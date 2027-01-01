package main

import (
	"beamplay/internal/config"
	"beamplay/internal/player"
	"path/filepath"
	"testing"
	"time"
)

// A start position and a segment length must be finite seconds. Decay's
// prepareDecay already enforces this; these launch parsers must do so too.
func TestNonfinitePlayAndCompareStart(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "parser-only input")
	preset := writePreset(t, dir, "config.toml", "output = \"DP-1\"\n")
	for _, value := range []string{"NaN", "+Inf", "-Inf"} {
		t.Run("play/"+value, func(t *testing.T) {
			o, err := parsePlay([]string{"--config", preset, "--start", value, "--check", clip})
			if err == nil {
				t.Fatalf("accepted --start=%s as Start=%g", value, o.Start)
			}
		})
		t.Run("compare/"+value, func(t *testing.T) {
			o, err := parseCompare([]string{"--start", value, "--check", preset, clip})
			if err == nil {
				t.Fatalf("accepted --start=%s as start=%g", value, o.start)
			}
		})
	}
}

func TestNonfiniteABTiming(t *testing.T) {
	clip := tracksFixture(t)
	dir := t.TempDir()
	preset := writePreset(t, dir, "preset.toml", "output = \"DP-1\"\n")
	for _, flag := range []string{"--start", "--loop"} {
		for _, value := range []string{"NaN", "+Inf", "-Inf"} {
			t.Run(flag+"/"+value, func(t *testing.T) {
				args := []string{"--a", preset, "--b", preset, "--loop", "1", "--out", filepath.Join(dir, "report.json"), "--check", flag, value, clip}
				o, err := parseAB(args, time.Now())
				if err == nil {
					_, reportErr := writeABReport(o, player.NewABSession(o.start, o.loop, o.trials, o.seed), "quit", time.Now())
					t.Fatalf("accepted %s=%s: start=%g loop=%g; saving results then fails: %v", flag, value, o.start, o.loop, reportErr)
				}
			})
		}
	}
}

func TestSlackSweepPlayFlag(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "parser-only input")
	config := writePreset(t, dir, "config.toml", "output = \"DP-1\"\n")
	for _, flag := range []string{"--kms=false", "--kms"} {
		o, err := parsePlay([]string{"--config", config, "--slack-sweep", flag, clip})
		if err != nil || !o.SlackSweep || o.KMS != (flag == "--kms") {
			t.Errorf("parse %s: sweep=%t kms=%t err=%v", flag, o.SlackSweep, o.KMS, err)
		}
	}
	o, err := parsePlay([]string{"--config", config, "--slack-sweep-for", "5m", clip})
	if err != nil || !o.SlackSweep || o.SlackSweepFor != 5*time.Minute {
		t.Errorf("--slack-sweep-for 5m: sweep=%t for=%s err=%v", o.SlackSweep, o.SlackSweepFor, err)
	}
	for _, bad := range []string{"10s", "2h"} {
		if _, err := parsePlay([]string{"--config", config, "--slack-sweep-for", bad, clip}); err == nil {
			t.Errorf("--slack-sweep-for %s accepted", bad)
		}
	}
}

func TestShortQueueSweepFlags(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "parser-only input")
	cfg := writePreset(t, dir, "config.toml", "output = \"DP-1\"\npresent_queue = 2\n")
	for _, backend := range []string{"--kms=false", "--kms"} {
		args := []string{"--config", cfg, backend, "--slack-sweep-for", "4m", "--auto-beam"}
		for _, depth := range []int{1, 2} {
			a := append([]string{}, args...)
			if depth == 1 {
				a = append(a, "--present-queue", "1")
			}
			o, err := parsePlay(append(a, clip))
			if err != nil || o.Config.PresentQueue != depth || !o.SlackSweep || o.SlackSweepFor != 4*time.Minute || !o.Config.Diag.AutoBeam {
				t.Fatalf("%v queue=%d sweep=%t duration=%v err=%v", a, o.Config.PresentQueue, o.SlackSweep, o.SlackSweepFor, err)
			}
		}
	}
}

func TestShortQueueAudioAdvance(t *testing.T) {
	c := config.Default()
	for _, hz := range []float64{240, 144} {
		c.NominalHz = hz
		for depth := 1; depth <= 6; depth++ {
			c.PresentQueue = depth
			want := time.Duration(float64(time.Second) * float64(max(0, 3-depth)) / hz)
			if got := shortQueueAudioAdvance(c); got != want {
				t.Fatalf("depth %d at %.0f Hz: audio advance %v, want %v", depth, hz, got, want)
			}
		}
	}
}
