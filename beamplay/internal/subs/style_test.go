package subs_test

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const styleScript = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 480
YCbCr Matrix: None
ScaledBorderAndShadow: yes
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,DejaVu Sans,30,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,0,4,8,20,20,20,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,Hello there
Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{\pos(160,100)\c&H0000FF&}Sign
Dialogue: 0,0:00:02.00,0:00:03.00,Default,,0,0,0,,{\k50}Hello {\k50}there
Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,{\c&HFF0000&}Blue
`

func styleRenderer(t *testing.T, script, style, font string, attached bool, noSystem bool) *subs.Renderer {
	t.Helper()
	path := filepath.Join(t.TempDir(), "style.ass")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	var attachments []media.Attachment
	if attached {
		data, err := os.ReadFile(subtest.Font)
		if err != nil {
			t.Skip(err)
		}
		attachments = []media.Attachment{{Name: "attached.ttf", Data: data}}
	}
	r, err := subs.Open(subs.Choice{Source: "file", File: path}, attachments, subs.Config{
		FrameWidth: 640, FrameHeight: 480, StorageWidth: 640, StorageHeight: 480,
		Style: style, Font: font, NoSystemFonts: noSystem,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

type overlaySnapshot struct {
	Atlas               []byte
	Width, Height, Rows int
	Parts               []float32
}

func snapshot(r *subs.Renderer, at time.Duration) overlaySnapshot {
	r.Render(at)
	a, w, h, n, p := r.Overlay()
	return overlaySnapshot{append([]byte(nil), a...), w, h, n, append([]float32(nil), p...)}
}

// Measure solid mask pixels, excluding libass's transparent blur padding.
func checkFansubInk(t *testing.T, r *subs.Renderer, at time.Duration) {
	t.Helper()
	r.Render(at)
	a, width, _, _, p := r.Overlay()
	boxes := [2][4]int{{10000, 10000, -1, -1}, {10000, 10000, -1, -1}}
	for i := 0; i < len(p); i += 12 {
		kind := 0 // outline
		if p[i+8] > .85 && p[i+9] > .9 && p[i+10] > .5 && p[i+10] < .7 {
			kind = 1
		} else if p[i+8] != 0 || p[i+9] != 0 || p[i+10] != 0 {
			t.Fatalf("unexpected fansub colour %v", p[i+8:i+12])
		}
		b := &boxes[kind]
		for y := 0; y < int(p[i+3]-p[i+1]); y++ {
			for x := 0; x < int(p[i+2]-p[i]); x++ {
				if a[(int(p[i+1])+y)*width+int(p[i])+x] < 128 {
					continue
				}
				dx, dy := int(p[i+4])+x, int(p[i+5])+y
				b[0], b[1], b[2], b[3] = min(b[0], dx), min(b[1], dy), max(b[2], dx), max(b[3], dy)
			}
		}
	}
	outline, fill := boxes[0], boxes[1]
	if fill[2] < fill[0] || outline[2] < outline[0] {
		t.Fatalf("missing solid yellow fill or black outline: %v", boxes)
	}
	// Roughly a tenth of the ~24px visible letter height on each side,
	// allowing raster rounding and the small border blur.
	for _, rim := range []int{fill[0] - outline[0], fill[1] - outline[1], outline[2] - fill[2], outline[3] - fill[3]} {
		if rim < 1 || rim > 4 {
			t.Fatalf("outline rim %d px, want 1..4 around fill %v, outline %v", rim, fill, outline)
		}
	}
	t.Logf("solid fill %v, outline %v", fill, outline)
}

func TestFansubStyle(t *testing.T) {
	subtest.RequireFont(t)
	off := styleRenderer(t, styleScript, "file", "DejaVu Sans", false, false)
	zero := styleRenderer(t, styleScript, "", "", false, false)
	on := styleRenderer(t, styleScript, "fansub90s", "DejaVu Sans", false, false)
	for _, at := range []time.Duration{100, 1100, 2100, 2600, 3100} {
		at *= time.Millisecond
		a, b, c := snapshot(off, at), snapshot(zero, at), snapshot(on, at)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("file vs legacy at %v", at)
		}

		if len(c.Parts) == 0 {
			t.Fatalf("no text at %v", at)
		}
		if at == 1100*time.Millisecond && !reflect.DeepEqual(a, c) {
			t.Fatal("positioned sign changed")
		}
	}
	p := parts(on, 100*time.Millisecond)
	var yellow, black bool
	for i := 0; i < len(p); i += 12 {
		if p[i+8] > .85 && p[i+9] > .9 && p[i+10] > .5 && p[i+10] < .7 {
			yellow = true
		}
		if p[i+8] == 0 && p[i+9] == 0 && p[i+10] == 0 {
			black = true
		}
	}
	if !yellow || !black {
		t.Fatalf("yellow=%v outline=%v", yellow, black)
	}
	if len(p) != 24 {
		t.Fatalf("want outline and fill only, no shadow: %v", p)
	}
	checkFansubInk(t, on, 100*time.Millisecond)
	// Inline colour survives; style-only overriding does not rewrite tags.
	blue := parts(on, 3100*time.Millisecond)
	if blue[len(blue)-4] != 0 || blue[len(blue)-3] != 0 || blue[len(blue)-2] != 1 {
		t.Fatalf("inline blue lost: %v", blue)
	}
	for _, tag := range []string{`\k50`, `\kf50`} {
		karaoke := styleRenderer(t, strings.ReplaceAll(styleScript, `\k50`, tag), "fansub90s", "DejaVu Sans", false, false)
		for _, at := range []time.Duration{2100 * time.Millisecond, 2600 * time.Millisecond} {
			checkFansubInk(t, karaoke, at)
			if ink(karaoke, at).cy < 420 {
				t.Fatal("unpositioned karaoke was not restyled as dialogue")
			}
		}
	}
	for _, tag := range []string{`\move(160,100,180,120)`, `\pos(160,100)\kf50`} {
		script := strings.ReplaceAll(styleScript, `\pos(160,100)`, tag)
		a := styleRenderer(t, script, "file", "", false, false)
		b := styleRenderer(t, script, "fansub90s", "DejaVu Sans", false, false)
		if !reflect.DeepEqual(snapshot(a, 1100*time.Millisecond), snapshot(b, 1100*time.Millisecond)) {
			t.Fatalf("positioned/moving text changed: %s", tag)
		}
	}
	s := ink(on, 100*time.Millisecond)
	if abs(s.cx-320) > 5 || s.cy < 420 || s.cy > 465 || s.h < 20 || s.h > 35 {
		t.Fatalf("dialogue ink %+v", s)
	}
}

func TestFansubIgnoresAttachedFontsAndFallsBack(t *testing.T) {
	attached := styleRenderer(t, styleScript, "fansub90s", "DejaVu Sans", true, false)
	bare := styleRenderer(t, styleScript, "fansub90s", "DejaVu Sans", false, false)
	if attached.Fonts() != 0 || !reflect.DeepEqual(snapshot(attached, 100*time.Millisecond), snapshot(bare, 100*time.Millisecond)) {
		t.Fatal("attachment affected fansub face")
	}
	noFonts := styleRenderer(t, styleScript, "fansub90s", "DejaVu Sans", true, true)
	if len(parts(noFonts, 100*time.Millisecond)) != 0 {
		t.Fatal("embedded font used despite fansub mode")
	}
	fallback := styleRenderer(t, styleScript, "fansub90s", "This family does not exist", false, false)
	if len(parts(fallback, 100*time.Millisecond)) == 0 {
		t.Fatal("missing family did not fall back")
	}
	preferred := styleRenderer(t, styleScript, "fansub90s", "Missing face,DejaVu Sans,sans-serif", false, false)
	if !reflect.DeepEqual(snapshot(preferred, 100*time.Millisecond), snapshot(bare, 100*time.Millisecond)) {
		t.Fatal("family preference list not honoured")
	}
}

func TestFansubSRT(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	_, streams, fonts := streamsOf(t, mkv)
	cfg := subs.Config{FrameWidth: 640, FrameHeight: 480, StorageWidth: 320, StorageHeight: 240}
	off, err := subs.LoadTrack(context.Background(), mkv, streams[1], fonts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	cfg.Style, cfg.Font = "fansub90s", "DejaVu Sans"
	on, err := subs.LoadTrack(context.Background(), mkv, streams[1], fonts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer on.Close()
	if len(parts(off, time.Second)) == 0 || len(parts(on, time.Second)) == 0 {
		t.Fatal("SRT did not render")
	}
	if reflect.DeepEqual(snapshot(off, time.Second), snapshot(on, time.Second)) {
		t.Fatal("SRT not restyled")
	}
	checkFansubInk(t, on, time.Second)
	// Cached loads must use the same styling as the reader and initial load.
	tracks, err := subs.ReadTracks(context.Background(), mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer tracks.Close()
	cached, err := subs.LoadCached(tracks, streams[1], cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer cached.Close()
	if !reflect.DeepEqual(snapshot(on, time.Second), snapshot(cached, time.Second)) {
		t.Fatal("cached SRT styling differs")
	}
}

func TestFansubStyleScalesWithPicture(t *testing.T) {
	r := styleRenderer(t, strings.ReplaceAll(strings.ReplaceAll(styleScript, "PlayResY: 480", "PlayResY: 960"), "PlayResX: 640", "PlayResX: 1280"), "fansub90s", "DejaVu Sans", false, false)
	normal := styleRenderer(t, styleScript, "fansub90s", "DejaVu Sans", false, false)
	a, b := ink(r, 100*time.Millisecond), ink(normal, 100*time.Millisecond)
	if abs(a.w-b.w) > 6 || abs(a.h-b.h) > 1 || abs(a.cy-b.cy) > 3 {
		t.Fatalf("style depends on script resolution: %+v %+v", a, b)
	}
}
