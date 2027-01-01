package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestControlSidecarSelection(t *testing.T) {
	var req control.Request
	if err := json.Unmarshal([]byte(`{"cmd":"sub_track","index":"sidecar"}`), &req); err != nil {
		t.Fatal(err)
	}
	tr := &fakeTracks{tracks: &MediaTracks{}}
	m := NewModel(config.Default())
	env := controlEnv{tracks: tr}
	if _, err := m.controlCommand(&req, &env); err != nil {
		t.Fatal(err)
	}
	if len(tr.request) != 1 || tr.request[0] != -2 {
		t.Fatalf("requests %v", tr.request)
	}
	tr.shown = -2
	s := m.Snapshot()
	raw, err := json.Marshal(m.controlStatus(&s, &env, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	json.Unmarshal(raw, &st)
	if st["sub_track"] != "sidecar" {
		t.Fatalf("status %s", raw)
	}
}

func TestChosenExternalSubtitleHasSelectableIdentity(t *testing.T) {
	mkv, script := subtest.Fixture(t)
	d, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, opts := range []subs.Options{{}, {File: script}} {
		c := chooseSubtitles(context.Background(), io.Discard, d, mkv, opts, d.Metadata(), 320, 240)
		if c == nil {
			t.Fatal("no external subtitles")
		}
		defer c.close()
		if c.track != -2 {
			t.Errorf("external track = %d, want selectable sidecar", c.track)
		}
	}
}

// Exercise the production loader with real libass events, including a --sub
// path that differs from the discovered sidecar. Neither path needs a GPU.
func TestExternalSubtitleCanBeReselected(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			mkv, script := subtest.Fixture(t)
			opts := subs.Options{}
			if explicit {
				opts.File = filepath.Join(filepath.Dir(mkv), "custom.ass")
				if err := os.WriteFile(opts.File, []byte(subtest.Script), 0600); err != nil {
					t.Fatal(err)
				}
				script = opts.File
			}
			decoder, err := media.Open(mkv)
			if err != nil {
				t.Fatal(err)
			}
			defer decoder.Close()
			tracks := publishTracks(decoder)
			tracks.SidecarSubtitle = subs.ExternalFile(mkv, opts)
			if tracks.SidecarSubtitle != script {
				t.Fatalf("external file %q, want %q", tracks.SidecarSubtitle, script)
			}
			r := &NativeRenderer{}
			r.tracks.Store(tracks)
			sw := newSubSwitcher(context.Background(), mkv, tracks, decoder.Metadata(), decoder, subs.Options{})
			defer sw.close()
			chosen := chooseSubtitles(context.Background(), io.Discard, decoder, mkv, opts, decoder.Metadata(), 320, 240)
			if chosen == nil {
				t.Fatal("no launch subtitles")
			}
			cur := &pictureSubs{decoder: decoder, renderer: chosen.renderer, track: chosen.track}
			defer func() {
				if cur.renderer != nil {
					cur.renderer.Close()
				}
			}()
			var failure string
			env := subEnv{log: io.Discard, decoder: decoder, w: 320, h: 240,
				overlay: func() (*gpu.Overlay, error) { t.Fatal("existing overlay should be reused"); return nil, nil },
				shown:   func(track int) { r.subTrack.Store(int32(track + 1)) },
				failed:  func(msg string) { failure = msg }}
			for _, track := range []int{0, subs.SidecarTrack, -1, subs.SidecarTrack} {
				if err := r.SwitchSubtitle(track); err != nil {
					t.Fatal(err)
				}
				cur = sw.step(cur, r.subRequest.Swap(nil), env)
				deadline := time.Now().Add(5 * time.Second)
				for cur.shownTrack() != track {
					if time.Now().After(deadline) || failure != "" {
						t.Fatalf("switch to %d failed: %s", track, failure)
					}
					time.Sleep(time.Millisecond)
					cur = sw.step(cur, nil, env)
				}
				if track != -1 && !hasParts(cur.renderer, 1500*time.Millisecond) {
					t.Fatalf("track %d draws no text", track)
				}
				if r.SubtitleTrack() != track {
					t.Fatalf("status track %d, want %d", r.SubtitleTrack(), track)
				}
			}
			// A missing external script reports failure and leaves the old track up.
			if err := os.Remove(script); err != nil {
				t.Fatal(err)
			}
			cur = sw.step(cur, &subRequest{track: subs.SidecarTrack}, env)
			deadline := time.Now().Add(5 * time.Second)
			for failure == "" {
				if time.Now().After(deadline) {
					t.Fatal("missing sidecar did not fail")
				}
				time.Sleep(time.Millisecond)
				cur = sw.step(cur, nil, env)
			}
			if cur.shownTrack() != subs.SidecarTrack || !hasParts(cur.renderer, 1500*time.Millisecond) {
				t.Fatal("failed switch discarded current subtitles")
			}
		})
	}
}

func TestLoadSidecarSelection(t *testing.T) {
	var req control.Request
	if err := json.Unmarshal([]byte(`{"cmd":"load","path":"/episode.mkv","sub_track":"sidecar"}`), &req); err != nil {
		t.Fatal(err)
	}
	lr, err := parseLoad(&req)
	if err != nil || !lr.SubSet || lr.SubTrack != subs.SidecarTrack {
		t.Fatalf("request %+v, error %v", lr, err)
	}
	for _, path := range []string{"", "/episode.ass"} {
		opts := loadSubOptions(subs.Options{Disabled: true, File: "/launch.ass"}, lr, &MediaTracks{SidecarSubtitle: path}, io.Discard)
		if opts.Disabled || opts.File != "" || opts.HasTrack != (path != "") {
			t.Fatalf("load options %+v", opts)
		}
	}
	r := &NativeRenderer{}
	r.tracks.Store(&MediaTracks{})
	if err := r.SwitchSubtitle(subs.SidecarTrack); err == nil || r.subRequest.Load() != nil {
		t.Fatal("missing sidecar accepted")
	}
}
