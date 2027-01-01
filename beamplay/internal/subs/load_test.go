package subs_test

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"errors"
	"testing"
	"time"
)

func streamsOf(t *testing.T, mkv string) (*media.Decoder, []media.SubtitleStream, []media.Attachment) {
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
	fonts, err := d.Attachments()
	if err != nil {
		t.Fatal(err)
	}
	return d, streams, fonts
}

var loadCfg = subs.Config{FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240}

// A switched-to track has every event at once (it was read by its own
// demuxer), renders inside its own times only, and the playing decoder's
// later packets of the same track do not duplicate them.
func TestLoadTrackReadsEveryEvent(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	d, streams, fonts := streamsOf(t, mkv)
	if len(streams) != 3 || !streams[0].ASS || streams[1].ASS || !streams[1].Text || streams[1].Codec != "subrip" {
		t.Fatalf("streams %+v", streams)
	}
	cases := []struct {
		track       int
		in, out     []time.Duration
		noSysFonts  bool
		description string
	}{
		{0, []time.Duration{1500 * time.Millisecond}, []time.Duration{250 * time.Millisecond, 2500 * time.Millisecond}, true, "ASS sign 1.0-2.0 s"},
		{1, []time.Duration{600 * time.Millisecond, 2400 * time.Millisecond}, []time.Duration{250 * time.Millisecond, 2700 * time.Millisecond}, false, "SRT line 0.5-2.5 s via FFmpeg's ASS conversion"},
		{2, []time.Duration{250 * time.Millisecond}, []time.Duration{1500 * time.Millisecond}, true, "ASS sign moved to 0.0-0.5 s"},
	}
	for _, c := range cases {
		cfg := loadCfg
		cfg.NoSystemFonts = c.noSysFonts
		attached := fonts
		if c.track == 2 { // nil: the reader's own copy of the attachments
			attached = nil
		}
		r, err := subs.LoadTrack(context.Background(), mkv, streams[c.track], attached, cfg)
		if err != nil {
			t.Fatalf("%s: %v", c.description, err)
		}
		if r.Events() != 1 {
			t.Fatalf("%s: events %d, want 1 before any playback demux", c.description, r.Events())
		}
		for _, at := range c.in {
			if len(parts(r, at)) == 0 {
				t.Fatalf("%s: nothing drawn at %v", c.description, at)
			}
		}
		for _, at := range c.out {
			if n := len(parts(r, at)); n != 0 {
				t.Fatalf("%s: %d parts at %v", c.description, n/12, at)
			}
		}
		// The playing decoder then feeds the same track's packets (after a
		// seek too): libass must see them as the same events.
		fn, ctx := r.Sink()
		if err := d.SetSubtitleSink(streams[c.track].Stream, fn, ctx); err != nil {
			t.Fatal(err)
		}
		for _, seek := range []time.Duration{0, 1200 * time.Millisecond, 0} {
			if err := d.Seek(seek); err != nil {
				t.Fatal(err)
			}
			for range 72 {
				frame, err := d.Next()
				if err != nil {
					break
				}
				frame.Close()
			}
		}
		d.SetSubtitleSink(-1, nil, nil)
		if r.Events() != 1 {
			t.Fatalf("%s: live packets duplicated events: %d", c.description, r.Events())
		}
		r.Close()
	}
}

func TestLoadTrackRefusesBitmapAndHonoursCancel(t *testing.T) {
	_, err := subs.LoadTrack(context.Background(), "/nonexistent", media.SubtitleStream{Codec: "hdmv_pgs_subtitle", Bitmap: true}, nil, loadCfg)
	if !errors.Is(err, subs.ErrBitmap) || err.Error() != "bitmap subtitles not supported" {
		t.Fatalf("bitmap: %v", err)
	}
	mkv := subtest.TracksFixture(t)
	_, streams, fonts := streamsOf(t, mkv)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := subs.LoadTrack(ctx, mkv, streams[0], fonts, loadCfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled load: %v", err)
	}
}

func TestResizeKeepsEvents(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	_, streams, fonts := streamsOf(t, mkv)
	cfg := loadCfg
	cfg.NoSystemFonts = true
	r, err := subs.LoadTrack(context.Background(), mkv, streams[0], fonts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	a := ink(r, 1500*time.Millisecond)
	r.Resize(640, 480)
	if w, h := r.FrameSize(); w != 640 || h != 480 {
		t.Fatalf("frame %dx%d", w, h)
	}
	b := ink(r, 1500*time.Millisecond)
	if r.Events() != 1 || a.area <= 0 || b.area < 3*a.area {
		t.Fatalf("after resize events %d ink %+v -> %+v", r.Events(), a, b)
	}
}
