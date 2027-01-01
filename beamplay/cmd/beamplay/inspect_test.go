package main

import (
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const fixtureASS = `[Script Info]
ScriptType: v4.00+

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,0,0,2,0,0,0,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.50,0:00:01.00,Default,,0,0,0,,hi
`

// tracksFixture writes a 2 s 320x240 FFV1 file with two audio tracks (eng
// mono default, jpn stereo "Japanese") and two ASS tracks (a default
// "Signs & Songs" and a full-dialogue "Full"), the fansub layout select.go
// exists for. It skips without ffmpeg.
func tracksFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	ass := filepath.Join(dir, "script.ass")
	if err := os.WriteFile(ass, []byte(fixtureASS), 0o644); err != nil {
		t.Fatal(err)
	}
	mkv := filepath.Join(dir, "tracks.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=320x240:r=24:d=2",
		"-f", "lavfi", "-i", "sine=d=2", "-f", "lavfi", "-i", "sine=d=2:f=880",
		"-i", ass, "-i", ass,
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:s", "-map", "4:s",
		"-c:v", "ffv1", "-pix_fmt", "yuv420p", "-c:a", "flac", "-ac:a:1", "2", "-c:s", "ass",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "-metadata:s:a:1", "title=Japanese",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:0", "title=Signs & Songs",
		"-metadata:s:s:1", "language=eng", "-metadata:s:s:1", "title=Full",
		"-disposition:a:0", "default", "-disposition:a:1", "0",
		"-disposition:s:0", "default", "-disposition:s:1", "0", mkv)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v\n%s", err, out)
	}
	return mkv
}

func inspectJSONOutput(t *testing.T, args ...string) map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := inspect(append([]string{"--json"}, args...), &stdout, &stderr); err != nil {
		t.Fatalf("inspect --json: %v\n%s", err, stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, stdout.String())
	}
	return out
}

func keysOf(v any) []string {
	m, _ := v.(map[string]any)
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The schema is ui/PROTOCOL.md section 2; the Python shell parses it.
func TestInspectJSONSchema(t *testing.T) {
	mkv := tracksFixture(t)
	missing := filepath.Join(t.TempDir(), "none.toml")
	out := inspectJSONOutput(t, "--config", missing, mkv)

	want := map[string][]string{
		"":         {"audio_tracks", "chapters", "chosen", "codec", "color", "duration", "field_order", "frame_rate", "height", "path", "sidecar_subtitle", "start", "subtitle_tracks", "vfr", "width"},
		"color":    {"matrix", "primaries", "range", "transfer"},
		"chosen":   {"audio_track", "subtitle_track"},
		"audio":    {"channels", "codec", "default", "index", "lang", "title"},
		"subtitle": {"bitmap", "codec", "default", "forced", "index", "lang", "signs_only", "title"},
	}
	check := func(name string, v any) {
		if got := keysOf(v); !reflect.DeepEqual(got, want[name]) {
			t.Errorf("%s keys = %v, want %v", name, got, want[name])
		}
	}
	check("", out)
	check("color", out["color"])
	check("chosen", out["chosen"])
	audioTracks, _ := out["audio_tracks"].([]any)
	subTracks, _ := out["subtitle_tracks"].([]any)
	if len(audioTracks) != 2 || len(subTracks) != 2 {
		t.Fatalf("tracks: audio %v subtitles %v", audioTracks, subTracks)
	}
	for _, a := range audioTracks {
		check("audio", a)
	}
	for _, s := range subTracks {
		check("subtitle", s)
	}

	wantValues := map[string]any{
		"path": mkv, "duration": 2.0, "start": 0.0, "width": 320.0, "height": 240.0,
		"frame_rate": "24/1", "vfr": false, "codec": "ffv1", "field_order": "progressive",
		"sidecar_subtitle": nil,
	}
	for k, v := range wantValues {
		if out[k] != v {
			t.Errorf("%s = %#v, want %#v", k, out[k], v)
		}
	}
	if r := out["color"].(map[string]any)["range"]; r != "tv" {
		t.Errorf("color.range = %v", r)
	}
	a1 := audioTracks[1].(map[string]any)
	if a1["index"] != 1.0 || a1["lang"] != "jpn" || a1["title"] != "Japanese" || a1["codec"] != "flac" || a1["channels"] != 2.0 || a1["default"] != false {
		t.Errorf("audio track 1 = %v", a1)
	}
	if a0 := audioTracks[0].(map[string]any); a0["lang"] != "eng" || a0["channels"] != 1.0 || a0["default"] != true {
		t.Errorf("audio track 0 = %v", a0)
	}
	s0, s1 := subTracks[0].(map[string]any), subTracks[1].(map[string]any)
	if s0["signs_only"] != true || s0["default"] != true || s0["title"] != "Signs & Songs" || s0["codec"] != "ass" || s0["bitmap"] != false {
		t.Errorf("subtitle track 0 = %v", s0)
	}
	if s1["signs_only"] != false || s1["index"] != 1.0 {
		t.Errorf("subtitle track 1 = %v", s1)
	}
	// Default config: audio_lang jpn,ja picks the jpn track; the signs-only
	// default subtitle is passed over for the full-dialogue track.
	chosen := out["chosen"].(map[string]any)
	if chosen["audio_track"] != 1.0 || chosen["subtitle_track"] != 1.0 {
		t.Errorf("chosen = %v", chosen)
	}
}

func TestInspectJSONChosenFollowsConfigAndSidecar(t *testing.T) {
	mkv := tracksFixture(t)
	out := inspectJSONOutput(t, "--config", writeConfig(t, `audio_lang = "eng"`+"\n"), mkv)
	if a := out["chosen"].(map[string]any)["audio_track"]; a != 0.0 {
		t.Errorf("audio_lang eng chose %v", a)
	}
	// No language match: FFmpeg's default stream, as play does.
	out = inspectJSONOutput(t, "--config", writeConfig(t, `audio_lang = "fra"`+"\n"), mkv)
	if a := out["chosen"].(map[string]any)["audio_track"]; a != 0.0 {
		t.Errorf("audio_lang fra chose %v", a)
	}
	sidecar := strings.TrimSuffix(mkv, ".mkv") + ".ass"
	if err := os.WriteFile(sidecar, []byte(fixtureASS), 0o644); err != nil {
		t.Fatal(err)
	}
	out = inspectJSONOutput(t, "--config", writeConfig(t, ""), mkv)
	if out["sidecar_subtitle"] != sidecar {
		t.Errorf("sidecar_subtitle = %v, want %s", out["sidecar_subtitle"], sidecar)
	}
	if s := out["chosen"].(map[string]any)["subtitle_track"]; s != "sidecar" {
		t.Errorf("with a sidecar the choice must be sidecar, got %v", s)
	}
}

func TestInspectJSONChapters(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.toml")
	if ch, ok := inspectJSONOutput(t, "--config", missing, tracksFixture(t))["chapters"].([]any); !ok || len(ch) != 0 {
		t.Fatalf("no chapters must be [], got %v", ch)
	}
	ch, _ := inspectJSONOutput(t, "--config", missing, mediatest.Chapters(t))["chapters"].([]any)
	want := []map[string]any{{"start": 0.0, "end": 2.0, "title": "Intro"}, {"start": 2.0, "end": 4.5, "title": "Part A"}, {"start": 4.5, "end": 6.0, "title": ""}}
	if len(ch) != len(want) {
		t.Fatalf("chapters %v", ch)
	}
	for i, w := range want {
		if !reflect.DeepEqual(ch[i], any(w)) {
			t.Errorf("chapter %d = %v, want %v", i, ch[i], w)
		}
	}
}

func TestInspectJSONErrorObject(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := inspect([]string{"--json", filepath.Join(t.TempDir(), "missing.mkv")}, &stdout, &stderr)
	var out map[string]any
	if err == nil || json.Unmarshal(stdout.Bytes(), &out) != nil || keysOf(out)[0] != "error" || len(out) != 1 {
		t.Fatalf("err %v stdout %q", err, stdout.String())
	}
}

// Plain inspect stays the indented media.Metadata dump plus the stderr
// subtitle line.
func TestInspectPlainUnchanged(t *testing.T) {
	mkv := tracksFixture(t)
	var stdout, stderr bytes.Buffer
	if err := inspect([]string{mkv}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	d, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(d.Metadata(), "", "  ")
	d.Close()
	if stdout.String() != string(want)+"\n" {
		t.Errorf("plain inspect stdout changed:\n%s\nwant\n%s", stdout.String(), want)
	}
	wantErr := `subtitle_tracks=0:ass:eng:"Signs & Songs":default,1:ass:eng:"Full" sidecar=""` + "\n"
	if stderr.String() != wantErr {
		t.Errorf("stderr %q, want %q", stderr.String(), wantErr)
	}
}
