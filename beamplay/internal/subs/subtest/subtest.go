// Package subtest generates a tiny styled-ASS Matroska fixture for tests.
package subtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"beamplay/internal/fontfile"
)

// Font is a system font attached to the fixture. Tests that render with
// system fonts disabled prove the attachment, not fontconfig, supplied it.
// It is "" where the font is not installed; RequireFont skips there.
var Font = fontfile.Find("DejaVuSans-Bold.ttf")

// RequireFont skips a test whose text is drawn with DejaVu Sans.
func RequireFont(t testing.TB) {
	t.Helper()
	if Font == "" {
		t.Skip("DejaVuSans-Bold.ttf is not installed")
	}
}

// Script has one styled sign from 1.000 s to 2.000 s: a red, bold full-block
// pair centred at (240,60) on a 320x240 script, i.e. the upper-right quadrant.
const Script = `[Script Info]
ScriptType: v4.00+
PlayResX: 320
PlayResY: 240
YCbCr Matrix: None
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Sign,DejaVu Sans,48,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,-1,0,0,0,100,100,0,0,1,0,0,5,0,0,0,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:02.00,Sign,,0,0,0,,{\pos(240,60)\c&H0000FF&}` + "██" + `
`

// SRT has one line from 0.500 s to 2.500 s.
const SRT = "1\n00:00:00,500 --> 00:00:02,500\nHello there\n\n"

// TracksFixture writes Fixture's video and attached font with three subtitle
// tracks: 0 Script (ASS, default), 1 SRT (subrip), 2 a copy of Script
// whose only event is moved to 0.0-0.5 s. It skips like Fixture.
func TracksFixture(t testing.TB) string {
	t.Helper()
	RequireFont(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ass := write("sign.ass", Script)
	srt := write("line.srt", SRT)
	early := write("early.ass", strings.Replace(Script, "0:00:01.00,0:00:02.00", "0:00:00.00,0:00:00.50", 1))
	mkv := filepath.Join(dir, "tracks.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=320x240:r=24:d=3", "-i", ass, "-i", srt, "-i", early,
		"-attach", Font, "-metadata:s:t:0", "mimetype=application/x-truetype-font",
		"-map", "0:v", "-map", "1:s", "-map", "2:s", "-map", "3:s", "-c:v", "ffv1", "-pix_fmt", "yuv420p",
		"-c:s:0", "ass", "-c:s:1", "srt", "-c:s:2", "ass",
		"-disposition:s:0", "default", mkv)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v\n%s", err, out)
	}
	return mkv
}

// Fixture writes a 3 s 320x240 black FFV1 video (24 fps, every frame a
// keyframe) with Script as its default ASS track and Font attached. It
// returns the .mkv path and the .ass path, or skips without ffmpeg/the font.
func Fixture(t testing.TB) (mkv, ass string) {
	t.Helper()
	RequireFont(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	ass = filepath.Join(dir, "sign.ass")
	if err := os.WriteFile(ass, []byte(Script), 0o644); err != nil {
		t.Fatal(err)
	}
	mkv = filepath.Join(dir, "sign.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=320x240:r=24:d=3", "-i", ass,
		"-attach", Font, "-metadata:s:t:0", "mimetype=application/x-truetype-font",
		"-map", "0:v", "-map", "1:s", "-c:v", "ffv1", "-pix_fmt", "yuv420p", "-c:s", "ass",
		"-disposition:s:0", "default", mkv)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v\n%s", err, out)
	}
	return mkv, ass
}
