package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// --control reaches the launch options of both play and compare; without it
// there is no socket.
func TestControlFlag(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "not media")
	warm := writePreset(t, dir, "warm.toml", "output = \"DP-1\"\n")
	o, err := parseCompare([]string{"--check", "--control", "/run/x.sock", warm, clip})
	if err != nil || o.play.Control != "/run/x.sock" {
		t.Fatalf("compare control %q err %v", o.play.Control, err)
	}
	p, err := parsePlay([]string{"--config", warm, "--control", "/run/y.sock", "--check", clip})
	if err != nil || p.Control != "/run/y.sock" {
		t.Fatalf("play control %q err %v", p.Control, err)
	}
	if p, err = parsePlay([]string{"--config", warm, "--check", clip}); err != nil || p.Control != "" || p.Start != 0 {
		t.Fatalf("default control %q start %g err %v", p.Control, p.Start, err)
	}
	if p, err = parsePlay([]string{"--config", warm, "--start", "754.25", "--check", clip}); err != nil || p.Start != 754.25 {
		t.Fatalf("play --start %g err %v", p.Start, err)
	}
	if _, err = parsePlay([]string{"--config", warm, "--start", "-1", "--check", clip}); err == nil {
		t.Fatal("negative --start accepted")
	}
}

// A mistyped preset path must be refused, not compared as the built-in
// defaults under that name (review finding 4).
func TestParseCompareRefusesMissingPreset(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "not media")
	warm := writePreset(t, dir, "warm.toml", "output = \"DP-1\"\nwhite_nits = 194\n")
	missing := filepath.Join(dir, "wram.toml")
	_, err := parseCompare([]string{"--check", warm, missing, clip})
	if err == nil || !strings.Contains(err.Error(), "wram.toml") {
		t.Fatalf("missing preset accepted: err = %v", err)
	}
}
