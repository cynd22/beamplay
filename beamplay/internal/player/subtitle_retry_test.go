package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"io"
	"os"
	"testing"
	"time"
)

// Fail only the first attempt to open the file for its subtitle cache. The
// playing video decoder keeps its valid open descriptor throughout. Restoring
// the file must let a later explicit subtitle request try again.
func TestSubtitleSwitchRetriesAfterFileReturns(t *testing.T) {
	path := subtest.TracksFixture(t)
	d, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	streams, err := d.SubtitleStreams()
	if err != nil {
		t.Fatal(err)
	}
	sw := newSubSwitcher(context.Background(), path, &MediaTracks{Subtitles: streams}, d.Metadata(), d, subs.Options{})
	defer sw.close()
	var cur *pictureSubs
	defer func() { cur.close() }()
	var failure string
	env := subEnv{
		log: io.Discard, decoder: d, w: 320, h: 240,
		overlay: func() (*gpu.Overlay, error) { return nil, nil },
		shown:   func(int) {}, failed: func(s string) { failure = s },
	}
	switchTo := func(track int) {
		t.Helper()
		failure = ""
		cur = sw.step(cur, &subRequest{track: track}, env)
		deadline := time.Now().Add(2 * time.Second)
		for cur.shownTrack() != track && failure == "" && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			cur = sw.step(cur, nil, env)
		}
	}
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	switchTo(0)
	if failure == "" {
		t.Fatal("injected first file-open failure was not reported")
	}
	t.Logf("first request, file absent: %s", failure)
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	// Check the file really is readable again independently of the cache.
	readable, err := subs.ReadTracks(context.Background(), path)
	if err != nil {
		t.Fatalf("restored fixture is unreadable: %v", err)
	}
	readable.Close()
	switchTo(1)
	if failure != "" || cur.shownTrack() != 1 {
		t.Fatalf("second request, file restored: shown=%d failure=%q; stale first-open error must not permanently disable every embedded subtitle track", cur.shownTrack(), failure)
	}
}
