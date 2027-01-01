package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"io"
	"testing"
	"time"
)

func TestFansubPreferencesReachEverySubtitleLoader(t *testing.T) {
	mkv := subtest.TracksFixture(t)
	decoder, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	c := config.Default()
	c.SubtitleStyle, c.SubtitleFont = "fansub90s", "DejaVu Sans"
	player := &NativeRenderer{Config: c, Subtitles: subs.Options{HasTrack: true, Track: 1}}
	options := player.subtitleOptions()
	if options.Style != "fansub90s" || options.Font != "DejaVu Sans" || !options.HasTrack || options.Track != 1 {
		t.Fatalf("options %+v", options)
	}
	check := func(r *subs.Renderer) {
		t.Helper()
		if r == nil {
			t.Fatal("no renderer")
		}
		r.Render(time.Second)
		_, _, _, _, parts := r.Overlay()
		for i := 0; i < len(parts); i += 12 {
			if parts[i+8] > .85 && parts[i+9] > .9 && parts[i+10] > .5 && parts[i+10] < .7 {
				return
			}
		}
		t.Fatalf("no yellow fill: %v", parts)
	}
	chosen := chooseSubtitles(context.Background(), io.Discard, decoder, mkv, options, decoder.Metadata(), 640, 480)
	if chosen == nil {
		t.Fatal("no launch subtitles")
	}
	defer chosen.close()
	check(chosen.renderer)
	tracks := publishTracks(decoder)
	sw := newSubSwitcher(context.Background(), mkv, tracks, decoder.Metadata(), decoder, options)
	defer sw.close()
	cfg := sw.cfg
	cfg.FrameWidth, cfg.FrameHeight = 640, 480
	switched, err := sw.load(context.Background(), tracks.Subtitles[1], cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer switched.Close()
	check(switched)
	env := loadEnv{cfgs: []config.Config{loadTestConfig()}, w: 640, h: 480, log: io.Discard, subs: options}
	loaded, err := openLoad(context.Background(), LoadRequest{Path: mkv, AudioTrack: -1, SubSet: true, SubTrack: 1}, env)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.close()
	if loaded.subs == nil {
		t.Fatal("no loaded subtitles")
	}
	check(loaded.subs.renderer)
}
