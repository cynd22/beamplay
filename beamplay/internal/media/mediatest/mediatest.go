// Package mediatest writes small ffmpeg-generated fixtures for tests. Each
// skips the test when ffmpeg is unavailable.
package mediatest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// ChapterMetadata is the ffmetadata of Chapters: Intro 0-2 s, "Part A"
// 2-4.5 s, and an untitled chapter 4.5-6 s (millisecond timebase).
const ChapterMetadata = `;FFMETADATA1
title=chapters fixture

[CHAPTER]
TIMEBASE=1/1000
START=0
END=2000
title=Intro

[CHAPTER]
TIMEBASE=1/1000
START=2000
END=4500
title=Part A

[CHAPTER]
TIMEBASE=1/1000
START=4500
END=6000
`

// Chapters writes a 6 s 160x120 FFV1 Matroska file with ChapterMetadata's
// chapters.
func Chapters(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	meta := filepath.Join(dir, "chapters.txt")
	if err := os.WriteFile(meta, []byte(ChapterMetadata), 0o644); err != nil {
		t.Fatal(err)
	}
	mkv := filepath.Join(dir, "chapters.mkv")
	run(t, "-f", "lavfi", "-i", "color=c=black:s=160x120:r=24:d=6", "-i", meta,
		"-map", "0:v", "-map_metadata", "1", "-map_chapters", "1", "-c:v", "ffv1", "-pix_fmt", "yuv420p", mkv)
	return mkv
}

// TwoAudio writes a 6 s 160x120 FFV1 Matroska file with two FLAC audio
// tracks: 0 a 440 Hz mono sine (eng, default) and 1 a 1000 Hz stereo sine
// (jpn) at 48 kHz.
func TwoAudio(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mkv := filepath.Join(t.TempDir(), "two_audio.mkv")
	run(t, "-f", "lavfi", "-i", "color=c=black:s=160x120:r=24:d=6",
		"-f", "lavfi", "-i", "sine=f=440:d=6:sample_rate=48000", "-f", "lavfi", "-i", "sine=f=1000:d=6:sample_rate=48000",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-c:v", "ffv1", "-pix_fmt", "yuv420p", "-c:a", "flac", "-ac:a:1", "2",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn",
		"-disposition:a:0", "default", "-disposition:a:1", "0", mkv)
	return mkv
}

func run(t testing.TB, args ...string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v\n%s", err, out)
	}
}

// Clip writes a seconds-long w x h FFV1 Matroska file of a flat colour
// (an ffmpeg colour name) at rate ("24", "25", "24000/1001"), with a
// 48 kHz mono FLAC sine at toneHz when toneHz > 0. name keeps several clips
// of one test apart.
func Clip(t testing.TB, name string, w, h int, rate string, seconds float64, colour string, toneHz int) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mkv := filepath.Join(t.TempDir(), name+".mkv")
	args := []string{"-f", "lavfi", "-i", fmt.Sprintf("color=c=%s:s=%dx%d:r=%s:d=%g", colour, w, h, rate, seconds)}
	if toneHz > 0 {
		args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("sine=f=%d:d=%g:sample_rate=48000", toneHz, seconds), "-map", "0:v", "-map", "1:a", "-c:a", "flac")
	}
	run(t, append(args, "-c:v", "ffv1", "-pix_fmt", "yuv420p", mkv)...)
	return mkv
}

// Flicker frames: a 720x480 (SAR 8:9, 23.976p) 10-bit FFV1 clip of 168
// frames whose exposure (linear light, BT.1886 SDR) alternates +/-3 % frame
// to frame all through, on top of a scene that holds (frames 0-47), fades
// to 40 % in linear light (48-95), holds (96-119), then cuts to a different
// picture at 60 % (120-167). The pictures are grey (a ramp and a box).
const (
	FlickerFrames    = 168
	FlickerFadeStart = 48
	FlickerFadeEnd   = 96
	FlickerCut       = 120
	FlickerAmplitude = 0.03
)

// FlickerExposure is frame n's linear-light exposure in Flicker.
func FlickerExposure(n int) float64 {
	e := 1.0
	switch {
	case n >= FlickerCut:
		e = .6
	case n >= FlickerFadeEnd:
		e = .4
	case n >= FlickerFadeStart:
		e = 1 - .6*float64(n-FlickerFadeStart)/float64(FlickerFadeEnd-FlickerFadeStart)
	}
	return e * (1 + FlickerAmplitude*float64(1-2*(n%2)))
}

// Flicker writes the Flicker clip (see the constants).
func Flicker(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	// The same exposure as FlickerExposure, applied in gamma (Y'^2.4 = light).
	e := "if(lt(N,120),if(lt(N,48),1,if(lt(N,96),1-0.6*(N-48)/48,0.4)),0.6)*(1+0.03*(1-2*mod(N,2)))"
	a := "if(between(X,W/4,W/2)*between(Y,H/4,H/2),0.9,0.2+0.5*X/W)"
	b := "if(between(X,W/2,7*W/8)*between(Y,H/2,7*H/8),0.85,0.1+0.5*Y/H)"
	mkv := filepath.Join(t.TempDir(), "flicker.mkv")
	run(t, "-f", "lavfi", "-i", "color=c=black:s=720x480:r=24000/1001:d=8,format=yuv420p10le",
		"-vf", fmt.Sprintf("geq=lum='64+876*if(lt(N,120),%s,%s)*pow(%s,1/2.4)':cb=512:cr=512,setsar=8/9,setparams=color_primaries=smpte170m:color_trc=bt709:colorspace=smpte170m:range=tv", a, b, e),
		"-frames:v", fmt.Sprint(FlickerFrames), "-c:v", "ffv1", "-color_primaries", "smpte170m", "-color_trc", "bt709", "-colorspace", "smpte170m", "-color_range", "tv", mkv)
	return mkv
}
