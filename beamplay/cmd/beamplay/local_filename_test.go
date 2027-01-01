package main

import (
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLocalFilenameWithColon(t *testing.T) {
	fixture := mediatest.Chapters(t)
	t.Chdir(t.TempDir())
	const filename = "Episode:01.mkv"
	if err := os.Rename(fixture, filename); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filename); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Check the actual path that the CLI passes to the decoder, without
	// launching a display. Both arguments name exactly the same local file.
	qualifiedOptions, err := parsePlay([]string{"--config", configPath, "--output", "test-output", "./" + filename})
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := media.Open(qualifiedOptions.Path)
	if err != nil {
		t.Fatalf("qualified local-file control: %v", err)
	}
	qualified.Close()
	plainOptions, err := parsePlay([]string{"--config", configPath, "--output", "test-output", filename})
	if err != nil {
		t.Fatalf("valid local video was rejected by the CLI: %v", err)
	}
	plain, err := media.Open(plainOptions.Path)
	if err != nil {
		t.Fatalf("valid local video %q was mistaken for a URL protocol: %v", filename, err)
	}
	plain.Close()
	for _, args := range [][]string{{filename}, {"--json", "--config", configPath, filename}} {
		var output bytes.Buffer
		if err := inspect(args, &output, io.Discard); err != nil {
			t.Fatalf("inspect %v: %v", args, err)
		}
	}
}

func TestFilePrefixOpensRequestedFile(t *testing.T) {
	fixture := mediatest.Chapters(t)
	t.Chdir(t.TempDir())
	if err := os.Rename(fixture, "Episode.mkv"); err != nil {
		t.Fatal(err)
	}
	const requested = "file:Episode.mkv"
	absolute, err := filepath.Abs(requested)
	if err != nil {
		t.Fatal(err)
	}
	// The absolute output name ensures ffmpeg creates the literal name.
	command := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i",
		"color=s=16x12:r=1:d=1", "-c:v", "ffv1", "-threads", "1", absolute)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create requested file: %v: %s", err, output)
	}
	control, err := media.Open("./" + requested)
	if err != nil {
		t.Fatal(err)
	}
	want := control.Metadata()
	control.Close()
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	options, err := parsePlay([]string{"--config", configPath, "--output", "test-output", requested})
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := media.Open(options.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	got := decoder.Metadata()
	if got.Width != want.Width || got.Height != want.Height {
		t.Fatalf("CLI requested %q (%dx%d), but decoder opened Episode.mkv (%dx%d)",
			requested, want.Width, want.Height, got.Width, got.Height)
	}
}
