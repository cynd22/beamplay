package player

import (
	"beamplay/internal/config"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"io"
	"testing"
)

// Use real decoder/libass state without allocating a Vulkan overlay. This
// isolates fitSubtitles from unavailable GPU hardware. The worker state below
// is exactly swapIn's installed choice and freshly constructed subSwitcher.
func TestLoadedSubtitleChoiceSurvivesLookResize(t *testing.T) {
	path := subtest.TracksFixture(t)
	cfg := loadTestConfig()
	cfg.TubeLines = 240
	r := &NativeRenderer{Config: cfg, Subtitles: subs.Options{Disabled: true}}
	env := loadEnv{cfgs: []config.Config{cfg}, w: 640, h: 480, log: io.Discard, subs: r.subtitleOptions()}
	loaded, err := openLoad(context.Background(), LoadRequest{Path: path, SubSet: true, SubTrack: 1}, env)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.close()
	if loaded.subs == nil || loaded.subs.track != 1 {
		t.Fatal("explicit load choice did not override --no-subs")
	}
	o := &pictureWorker{r: r, ctx: context.Background(), decoder: loaded.decoder, meta: loaded.meta, path: path, tracks: loaded.tracks, subW: loaded.subW, subH: loaded.subH}
	o.subtitles = &pictureSubs{decoder: loaded.decoder, renderer: loaded.subs.renderer, track: loaded.subs.track}
	loaded.subs = nil // worker owns renderer now, as after install
	defer func() { o.subtitles.close() }()
	o.subSwitcher = newLoadedSubSwitcher(o.ctx, o.path, o.tracks, o.meta, o.decoder, r.subtitleOptions())
	defer o.subSwitcher.close()
	cfg.TubeLines = 480
	v, err := planVariant(cfg, o.meta, 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	o.spec = v.setup
	o.fitSubtitles()
	if got := o.subtitles.shownTrack(); got != 1 {
		t.Fatalf("look resize changed loaded subtitle choice from 1 to %d (--no-subs from launch reapplied)", got)
	}
}
