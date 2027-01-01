package main

import (
	"beamplay/internal/player"
	"beamplay/internal/playlist"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestListPrintGolden(t *testing.T) {
	d := t.TempDir()
	l := &playlist.List{Path: filepath.Join(d, "list"), Entries: []playlist.Entry{}}
	for i, name := range []string{"Opening.mkv", "Episode 2.mkv", "Offline.mkv", "Ending.mkv"} {
		p := filepath.Join(d, name)
		if i != 2 {
			if err := os.WriteFile(p, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		l.Entries = append(l.Entries, playlist.Entry{Path: p, Progress: playlist.Progress{Duration: 600, Watched: i == 0}})
	}
	r := playlist.Record{Index: 1, Path: l.Entries[1].Path, Position: 120}
	var out bytes.Buffer
	listPrint(&out, l, r, time.Date(2026, 1, 1, 23, 50, 0, 0, time.UTC))
	want := "   1  ✓  10:00  Opening.mkv\n>  2     10:00  Episode 2.mkv  at 2:00\n   3     10:00  Offline.mkv [unavailable: skipped]\n   4     10:00  Ending.mkv\nTime left: 18:00. Ends at 00:08.\n"
	if out.String() != want {
		t.Fatalf("%q, want %q", out.String(), want)
	}
}
func TestListResumePrompt(t *testing.T) {
	for _, tc := range []struct {
		input        string
		resume, stop bool
	}{{"\n", true, false}, {"x\ny\n", true, false}, {"No\n", false, false}, {"s\n", false, true}, {"", false, true}} {
		var prompt bytes.Buffer
		yes, stop := askResume(strings.NewReader(tc.input), &prompt, 2, 760)
		if yes != tc.resume || stop != tc.stop || !strings.Contains(prompt.String(), "entry 3 at 12:40") {
			t.Errorf("%q: %v %v %q", tc.input, yes, stop, prompt.String())
		}
	}
}
func TestListOptionsUseExportedBrightnessAndTracks(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := t.TempDir()
	path := filepath.Join(d, "input")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	l := playlist.List{Display: playlist.Display{Output: "DP-3", Reference: 201, Peak: 340}, Entries: []playlist.Entry{{Path: path, Subtitle: "off"}}}
	o, err := listOptions(&l, 0, 32, "events", false)
	if err != nil || !o.KMS || o.Config.Output != "DP-3" || o.Config.ReferenceNits != 201 || o.Config.PeakNits != 340 || !o.Subtitles.Disabled || o.Start != 32 || o.TimingLog != "events" || o.Config.Diag.AutoBeam {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestListStartModesAndRestartCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	list := filepath.Join(dir, "beamplay", "list.m3u")
	if err := os.Mkdir(filepath.Dir(list), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("#BEAMPLAY-DISPLAY {\"output\":\"DP-1\",\"peak_nits\":360,\"reference_nits\":200}\nmissing\none\ntwo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := playlist.Read(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range l.Entries[1:] {
		if err := os.WriteFile(e.Path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := l.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	r.Path, r.Digest, r.Index, r.Position = l.Entries[2].Path, l.Digest, 2, 13
	if err := r.Save(list); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		flags     []string
		wantIndex int
		wantPos   float64
	}{{[]string{"--restart"}, 1, 0}, {[]string{"--from", "2"}, 1, 0}, {[]string{"--resume"}, 2, 13}, {[]string{"--from", "3"}, 2, 0}, {[]string{"--resume", "--playback-bar=false"}, 2, 13}, {[]string{"--window", "--resume"}, 2, 13}} {
		args := append([]string{"play", "--timing-log", "events"}, tc.flags...)
		window := slices.Contains(tc.flags, "--window")
		if window {
			t.Setenv("WAYLAND_DISPLAY", "desktop")
		}
		launched, replaced := false, false
		err := listWith(args, func(o playOptions) error {
			launched = true
			if o.PlaybackBar == slices.Contains(tc.flags, "--playback-bar=false") || o.KMS == window || o.Path != l.Entries[tc.wantIndex].Path || o.Start != tc.wantPos || o.Playlist.Snapshot().Current != tc.wantIndex {
				t.Fatalf("%v: %+v", args, o)
			}
			return &player.RestartEntry{Reason: "test load refusal"}
		}, func(exe string, argv, env []string) error {
			replaced = true
			want := []string{exe, "list", "play", "--resume", "--file", list}
			if slices.Contains(tc.flags, "--playback-bar=false") {
				want = append(want, "--playback-bar=false")
			}
			if window {
				want = append(want, "--window")
			}
			if !slices.Equal(argv, append(want, "--timing-log", "events")) {
				t.Fatal(argv)
			}
			return nil
		})
		if err != nil || !launched || !replaced {
			t.Fatal(err, launched, replaced)
		}
	}
	for _, flags := range [][]string{{"--from", "0"}, {"--from", "4"}, {"--restart", "--resume"}} {
		err := listWith(append([]string{"play"}, flags...), func(playOptions) error { t.Fatal("invalid invocation started player"); return nil }, nil)
		if err == nil {
			t.Fatal(flags)
		}
	}
}
