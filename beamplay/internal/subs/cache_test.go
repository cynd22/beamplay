package subs_test

import (
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"errors"
	"os"
	"runtime/metrics"
	"testing"
	"time"
)

func heapAllocs() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// One pass over the file gives every text track (ASS and SRT alike) the
// renderer LoadTrack would build from the file: the same events, the same
// drawing at the same times, the attached font (system fonts off), and no
// duplicates when the playing decoder later feeds the same packets. After
// the pass the file is not needed: it is deleted before the loads.
func TestReadTracksMatchesLoadTrack(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	d, streams, fonts := streamsOf(t, mkv)
	tracks, err := subs.ReadTracks(context.Background(), mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer tracks.Close()
	if tracks.Bytes() <= 0 {
		t.Fatalf("cache bytes %d", tracks.Bytes())
	}
	want := make([]*subs.Renderer, len(streams))
	// ASS draws with the attached font alone; the SRT line's default style
	// needs a system font.
	cfgFor := func(i int) subs.Config {
		cfg := loadCfg
		cfg.NoSystemFonts = streams[i].ASS
		return cfg
	}
	for i, s := range streams {
		attached := fonts
		if i == 0 { // nil: LoadTrack copies the attachments itself
			attached = nil
		}
		before := heapAllocs()
		if want[i], err = subs.LoadTrack(context.Background(), mkv, s, attached, cfgFor(i)); err != nil {
			t.Fatal(err)
		}
		if i == 0 && heapAllocs()-before < 600<<10 {
			t.Fatalf("LoadTrack allocated %d bytes: the allocation check below measures nothing", heapAllocs()-before)
		}
		defer want[i].Close()
	}
	if err := os.Remove(mkv); err != nil {
		t.Fatal(err)
	}
	times := []time.Duration{0, 250 * time.Millisecond, 600 * time.Millisecond, 1500 * time.Millisecond, 2400 * time.Millisecond, 2700 * time.Millisecond}
	for i, s := range streams {
		before := heapAllocs()
		r, err := subs.LoadCached(tracks, s, cfgFor(i))
		allocated := heapAllocs() - before
		if err != nil {
			t.Fatalf("track %d: %v", i, err)
		}
		// The fonts are the cache's: a load does not copy the attachments
		// again (708 KB here, 30 MB in Blu-ray files). The count is the whole
		// process's, and the runtime's own work has reached 88 KB meanwhile.
		if allocated > 350<<10 {
			t.Errorf("track %d: a cached load allocated %d bytes", i, allocated)
		}
		if r.Events() != want[i].Events() || r.Events() != 1 {
			t.Fatalf("track %d: events %d, LoadTrack %d", i, r.Events(), want[i].Events())
		}
		drawn := false
		for _, at := range times {
			got, w := ink(r, at), ink(want[i], at)
			drawn = drawn || got.area > 0
			if got != w {
				t.Fatalf("track %d at %v: ink %+v, LoadTrack %+v", i, at, got, w)
			}
		}
		if !drawn {
			t.Fatalf("track %d: nothing drawn at %v", i, times)
		}
		fn, ctx := r.Sink()
		if err := d.SetSubtitleSink(s.Stream, fn, ctx); err != nil {
			t.Fatal(err)
		}
		for range 72 {
			frame, err := d.Next()
			if err != nil {
				break
			}
			frame.Close()
		}
		d.SetSubtitleSink(-1, nil, nil)
		if err := d.Seek(0); err != nil {
			t.Fatal(err)
		}
		if r.Events() != 1 {
			t.Fatalf("track %d: live packets duplicated cached events: %d", i, r.Events())
		}
		r.Close()
	}
}

func TestReadTracksHonoursCancel(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := subs.ReadTracks(ctx, mkv); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
	if _, err := subs.ReadTracks(context.Background(), "/nonexistent.mkv"); err == nil {
		t.Fatal("missing file read")
	}
}
