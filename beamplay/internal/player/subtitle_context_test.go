package player

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"
)

func TestSubSwitchReleasesFinishedContexts(t *testing.T) {
	for _, success := range []bool{false, true} {
		name := "failed"
		if success {
			name = "successful"
		}
		t.Run(name, func(t *testing.T) { checkFinishedSubContexts(t, success) })
	}
}

func TestSubtitleRequestNotifiesPictureOwner(t *testing.T) {
	r := &NativeRenderer{}
	r.tracks.Store(&MediaTracks{})
	p := &pictureState{wake: make(chan struct{}, 1)}
	r.pictureLive.Store(p)
	if err := r.SwitchSubtitle(-1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.wake:
	default:
		t.Fatal("subtitle request left its owner asleep")
	}
	if req := r.subRequest.Load(); req == nil || req.track != -1 {
		t.Fatal("notification preceded the request")
	}
	if err := r.SwitchSubtitle(0); err == nil {
		t.Fatal("missing track accepted")
	}
	select {
	case <-p.wake:
		t.Fatal("rejected request woke the owner")
	default:
	}
}

func checkFinishedSubContexts(t *testing.T, success bool) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	sw := newSubSwitch(parent, func(context.Context, media.SubtitleStream, subs.Config) (*subs.Renderer, error) {
		if !success {
			return nil, errors.New("subtitle source unavailable")
		}
		return subs.Open(subs.Choice{Source: "embedded"}, nil, subs.Config{
			FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240, NoSystemFonts: true,
		})
	}, []media.SubtitleStream{{Index: 0, Stream: 1}}, subs.Config{})
	notifications := make(chan struct{}, 1)
	sw.wake = func() { notifications <- struct{}{} }
	decoder := &media.Decoder{}
	env := subEnv{log: io.Discard, decoder: decoder, w: 320, h: 240, shown: func(int) {}, failed: func(string) {}}
	cur := &pictureSubs{decoder: decoder}
	defer func() { cur.close() }()
	for range 10 {
		cur = sw.step(cur, &subRequest{track: 0}, env)
		sw.wg.Wait()
		select {
		case <-notifications:
		default:
			t.Fatal("completed subtitle load left its owner asleep")
		}
		cur = sw.step(cur, nil, env) // consume the finished load, including its error
	}
	released := make(chan struct{})
	sw.release = func() { close(released) }
	sw.close()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("subtitle switcher cleanup did not finish")
	}
	// Test-only inspection of the standard library cancelCtx's retained
	// children. All loaders and cleanup have joined, so no map writer runs.
	children := reflect.ValueOf(parent).Elem().FieldByName("children")
	if !children.IsValid() {
		t.Fatal("Go context representation changed; update this test-only inspection")
	}
	if n := children.Len(); n != 0 {
		t.Fatalf("closed subtitle switcher retained %d finished load contexts in the player lifetime context, want 0", n)
	}
}
