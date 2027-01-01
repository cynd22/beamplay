package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The track reader runs once for every switch of a file, on a thread of
// its own at idle I/O priority and nice 19; a get whose switch is
// superseded returns at once without stopping the read; close waits for
// the read to end after the store's ctx is cancelled.
func TestTrackStoreReadsOnceAtIdlePriority(t *testing.T) {
	if _, nice, err := threadPriority(); err == nil && nice >= workerNice {
		t.Skip("run under nice: there is no lower priority to tell apart")
	}
	var reads atomic.Int32
	release := make(chan struct{})
	type prio struct{ class, nice int }
	seen := make(chan prio, 1)
	ctx, stop := context.WithCancel(context.Background())
	s := newTrackStore(ctx, func(ctx context.Context) (*subs.Tracks, error) {
		reads.Add(1)
		class, nice, err := threadPriority()
		if err != nil {
			t.Error(err)
		}
		seen <- prio{class, nice}
		select {
		case <-release:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	superseded, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.get(superseded); !errors.Is(err, context.Canceled) {
		t.Fatalf("superseded get: %v", err)
	}
	p := <-seen
	if p.class != ioprioClassIdle || p.nice != workerNice {
		t.Fatalf("reader thread: I/O class %d nice %d, want %d and %d", p.class, p.nice, ioprioClassIdle, workerNice)
	}
	// This test's own thread keeps its priority.
	if class, nice, err := threadPriority(); err != nil || class == ioprioClassIdle || nice == workerNice {
		t.Fatalf("caller thread lowered: class %d nice %d err %v", class, nice, err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.get(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads, want 1", n)
	}
	stop()
	s.close()

	// A store closed while its read runs: the read sees the cancel and
	// close returns once it has.
	ctx, stop = context.WithCancel(context.Background())
	s = newTrackStore(ctx, func(ctx context.Context) (*subs.Tracks, error) { <-ctx.Done(); return nil, ctx.Err() })
	short, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	s.get(short)
	stop()
	s.close()
}

// The production switcher on a real file: the first switch reads it, and
// every later switch (another track, or back) builds from memory, so they
// work with the file gone.
func TestSubSwitcherReadsTheFileOnce(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	decoder, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	streams, err := decoder.SubtitleStreams()
	if err != nil {
		t.Fatal(err)
	}
	sw := newSubSwitcher(context.Background(), mkv, &MediaTracks{Subtitles: streams}, decoder.Metadata(), decoder, subs.Options{})
	defer sw.close()
	var failures []string
	env := subEnv{log: io.Discard, decoder: decoder, w: 320, h: 240,
		overlay: func() (*gpu.Overlay, error) { return nil, nil },
		shown:   func(int) {},
		failed:  func(m string) { failures = append(failures, m) }}
	var cur *pictureSubs
	// The switcher's close releases pending loads only; the installed
	// subtitles hold a native renderer and must be closed here.
	defer func() {
		if cur != nil {
			cur.close()
		}
	}()
	show := func(track int) {
		t.Helper()
		cur = sw.step(cur, &subRequest{track: track}, env)
		deadline := time.Now().Add(5 * time.Second)
		for cur.shownTrack() != track {
			if time.Now().After(deadline) || len(failures) > 0 {
				t.Fatalf("track %d not shown; failures %v", track, failures)
			}
			time.Sleep(2 * time.Millisecond)
			cur = sw.step(cur, nil, env)
		}
		if cur.renderer.Events() != 1 {
			t.Fatalf("track %d: %d events", track, cur.renderer.Events())
		}
	}
	show(1)
	if err := os.Remove(mkv); err != nil {
		t.Fatal(err)
	}
	for _, track := range []int{0, 2, 1} {
		show(track)
	}
}
