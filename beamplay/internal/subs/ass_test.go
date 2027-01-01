package subs_test

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"testing"
	"time"
)

type fixture struct {
	decoder *media.Decoder
	r       *subs.Renderer
	streams []media.SubtitleStream
}

func open(t *testing.T, mkv string, attach bool, frameW, frameH int) fixture {
	t.Helper()
	d, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	streams, err := d.SubtitleStreams()
	if err != nil {
		t.Fatal(err)
	}
	choice, err := subs.Choose(streams, "", subs.Options{})
	if err != nil || choice.Source != "embedded" {
		t.Fatalf("choice %+v err %v (streams %+v)", choice, err, streams)
	}
	var fonts []media.Attachment
	if attach {
		if fonts, err = d.Attachments(); err != nil {
			t.Fatal(err)
		}
	}
	r, err := subs.Open(choice, fonts, subs.Config{FrameWidth: frameW, FrameHeight: frameH, StorageWidth: 320, StorageHeight: 240, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	fn, ctx := r.Sink()
	d.SetSubtitleSink(choice.Stream.Stream, fn, ctx)
	t.Cleanup(func() { d.SetSubtitleSink(-1, nil, nil); r.Close() })
	return fixture{d, r, streams}
}

// decodeTo decodes until the first frame at or after t (feeding the sink).
func (f fixture) decodeTo(t *testing.T, at time.Duration) time.Duration {
	t.Helper()
	for {
		frame, err := f.decoder.Next()
		if err != nil {
			t.Fatalf("decode to %v: %v", at, err)
		}
		ts := frame.Metadata().Timestamp
		frame.Close()
		if ts >= at {
			return ts
		}
	}
}

func bounds(parts []float32) (x0, y0, x1, y1 float32) {
	x0, y0 = 1e9, 1e9
	for i := 0; i+12 <= len(parts); i += 12 {
		x0, y0 = min(x0, parts[i+4]), min(y0, parts[i+5])
		x1, y1 = max(x1, parts[i+6]), max(y1, parts[i+7])
	}
	return
}

func parts(r *subs.Renderer, at time.Duration) []float32 {
	r.Render(at)
	_, _, _, _, p := r.Overlay()
	return p
}

func TestEmbeddedFixtureTracksFontsAndHeader(t *testing.T) {
	mkv, _ := subtest.Fixture(t)
	f := open(t, mkv, true, 320, 240)
	if len(f.streams) != 1 || !f.streams[0].ASS || !f.streams[0].Default || len(f.streams[0].Header) == 0 {
		t.Fatalf("streams %+v", f.streams)
	}
	if f.r.Fonts() != 1 {
		t.Fatalf("attached fonts %d, want 1", f.r.Fonts())
	}
	if f.r.Events() != 0 {
		t.Fatalf("events before demux %d: subtitles must arrive with packets, not be preloaded", f.r.Events())
	}
}

// Events arrive with demuxed packets, render only inside 1.0-2.0 s, survive a
// seek backwards (libass dedups re-read packets by ReadOrder) and are
// drawn where the script put them.
func TestEventTimingAcrossSeek(t *testing.T) {
	mkv, _ := subtest.Fixture(t)
	f := open(t, mkv, true, 320, 240)
	at := f.decodeTo(t, 1500*time.Millisecond)
	if f.r.Events() != 1 {
		t.Fatalf("events after demux to %v: %d", at, f.r.Events())
	}
	p := parts(f.r, at)
	if len(p) == 0 {
		t.Fatal("no subtitle parts inside the event")
	}
	x0, y0, x1, y1 := bounds(p)
	if !(x0 > 160 && x1 <= 320 && y0 >= 0 && y1 < 120 && x0 < 240 && x1 > 240) {
		t.Fatalf("sign drawn at [%g,%g]-[%g,%g], want around (240,60) in the upper-right quadrant", x0, y0, x1, y1)
	}
	if p[8] < .99 || p[9] > .01 || p[10] > .01 || p[11] < .99 {
		t.Fatalf("sign colour %v, want opaque red", p[8:12])
	}
	for _, outside := range []time.Duration{0, 999 * time.Millisecond, 2000 * time.Millisecond, 2500 * time.Millisecond} {
		if n := len(parts(f.r, outside)); n != 0 {
			t.Fatalf("parts at %v outside the event: %d", outside, n/12)
		}
	}
	// Seek back before the event and forward into it again: still exactly
	// one event (no duplicates), present in range, absent out of range.
	for _, seek := range []time.Duration{500 * time.Millisecond, 1250 * time.Millisecond, 2250 * time.Millisecond, 1750 * time.Millisecond} {
		if err := f.decoder.Seek(seek); err != nil {
			t.Fatal(err)
		}
		at := f.decodeTo(t, seek)
		want := at >= time.Second && at < 2*time.Second
		if got := len(parts(f.r, at)) > 0; got != want {
			t.Fatalf("after seek to %v (frame %v): visible=%t want %t", seek, at, got, want)
		}
	}
	if f.r.Events() != 1 {
		t.Fatalf("re-read packets duplicated events: %d", f.r.Events())
	}
}

// Without the attachment and without fontconfig nothing can be drawn, so the
// visible sign above proves the embedded font was used.
func TestAttachedFontIsTheOnlyFont(t *testing.T) {
	mkv, _ := subtest.Fixture(t)
	f := open(t, mkv, false, 320, 240)
	at := f.decodeTo(t, 1500*time.Millisecond)
	if n := len(parts(f.r, at)); n != 0 {
		t.Fatalf("drew %d parts with no font available", n/12)
	}
}

// Rendering at tube-line height (the scanline path) must give the same
// on-screen glyph shape once the scanline stage stretches it back: same
// widths, heights scaled by the line ratio.
func TestTubeLineFrameKeepsGlyphAspect(t *testing.T) {
	mkv, _ := subtest.Fixture(t)
	full := open(t, mkv, true, 640, 480)
	half := open(t, mkv, true, 640, 240)
	at := full.decodeTo(t, 1500*time.Millisecond)
	half.decodeTo(t, 1500*time.Millisecond)
	a, b := ink(full.r, at), ink(half.r, at)
	t.Logf("full %+v tube-height %+v", a, b)
	if a.area <= 0 || abs(a.w-b.w) > 1 || abs(a.h/2-b.h) > 1 || abs(a.cx-b.cx) > 1 || abs(a.cy/2-b.cy) > 1 {
		t.Fatalf("full frame ink %+v, tube-height ink %+v", a, b)
	}
}

type inkStats struct{ area, w, h, cx, cy float32 }

// ink measures the drawn coverage itself (bitmaps carry blur padding): its
// area, the width/height of the solid block, and its centroid.
func ink(r *subs.Renderer, at time.Duration) inkStats {
	p := parts(r, at)
	atlas, width, _, _, _ := r.Overlay()
	var s inkStats
	var x0, y0, x1, y1 float32 = 1e9, 1e9, -1, -1
	for i := 0; i+12 <= len(p); i += 12 {
		sx, sy, w, h := int(p[i]), int(p[i+1]), int(p[i+2]-p[i]), int(p[i+3]-p[i+1])
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := float32(atlas[(sy+y)*width+sx+x]) / 255
				if c == 0 {
					continue
				}
				dx, dy := p[i+4]+float32(x)+.5, p[i+5]+float32(y)+.5
				s.area += c
				s.cx += c * dx
				s.cy += c * dy
				if c > .5 {
					x0, y0, x1, y1 = min(x0, dx), min(y0, dy), max(x1, dx), max(y1, dy)
				}
			}
		}
	}
	if s.area > 0 {
		s.cx, s.cy = s.cx/s.area, s.cy/s.area
	}
	s.w, s.h = x1-x0+1, y1-y0+1
	return s
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestSidecarScript(t *testing.T) {
	mkv, ass := subtest.Fixture(t)
	if got := subs.FindSidecar(mkv); got != ass {
		t.Fatalf("sidecar %q, want %q", got, ass)
	}
	d, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	fonts, _ := d.Attachments()
	r, err := subs.Open(subs.Choice{Source: "file", File: ass}, fonts, subs.Config{FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if fn, _ := r.Sink(); fn != nil {
		t.Fatal("a file script must not take demuxed packets")
	}
	if r.Events() != 1 || len(parts(r, 1500*time.Millisecond)) == 0 || len(parts(r, 2500*time.Millisecond)) != 0 {
		t.Fatalf("sidecar events %d", r.Events())
	}
}
