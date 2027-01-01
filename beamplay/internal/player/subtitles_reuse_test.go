package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/subs/subtest"
	"beamplay/internal/testenv"
	"bytes"
	"io"
	"reflect"
	"testing"
	"time"
)

func TestSubtitlePositionReuse(t *testing.T) {
	for _, effect := range subtitleEffects {
		t.Run(effect.name, func(t *testing.T) {
			r := performanceSubtitles(t, 720, effect.tags)
			full := performanceSubtitles(t, 720, effect.tags)
			reused := false
			for _, ms := range []int{0, 1000, 1042, 1250, 1500, 1750, 1999, 2000, 1500} {
				at := time.Duration(ms) * time.Millisecond
				changed := r.Render(at)
				full.Resize(720, 540) // force the original full atlas packing path
				full.Render(at)
				a, w, _, rows, parts := r.Overlay()
				want, ww, _, wr, wp := full.Overlay()
				if w != ww || rows != wr || !reflect.DeepEqual(parts, wp) || !bytes.Equal(a[:w*rows], want[:ww*wr]) {
					t.Fatalf("at %d ms: retained atlas differs from full packing", ms)
				}
				reused = reused || (changed && !r.AtlasChanged())
			}
			if effect.name == "fade" && !reused {
				t.Fatal("animation never reused its atlas")
			}
		})
	}
}

func TestSubtitlePositionReusePixels(t *testing.T) {
	testenv.RequireGPU(t)
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	mkv, _ := subtest.Fixture(t)
	decoder, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()
	frame, err := decoder.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Close()
	target, err := d.NewTexture(720, 540, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	for _, effect := range subtitleEffects {
		t.Run(effect.name, func(t *testing.T) {
			o, err := d.NewOverlay()
			if err != nil {
				t.Fatal(err)
			}
			defer o.Close()
			r := performanceSubtitles(t, 720, effect.tags)
			p := pictureSubs{renderer: r, overlay: o}
			draw := func() []float32 {
				if err := d.RenderAVFrameOverlay(target, frame.AVFrame(), 0, 0, 720, 540, o); err != nil {
					t.Fatal(err)
				}
				pixels, err := target.Readback()
				if err != nil {
					t.Fatal(err)
				}
				return pixels
			}
			for _, ms := range []int{0, 1000, 1042, 1250, 1500, 1750, 1999, 2000, 1500} {
				if _, err := p.prepare(io.Discard, time.Duration(ms)*time.Millisecond); err != nil || p.failed {
					t.Fatalf("prepare: %v (failed=%t)", err, p.failed)
				}
				got := draw()
				a, w, h, rows, parts := r.Overlay()
				if err := o.Update(a, w, h, rows, parts); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, draw()) {
					t.Fatalf("at %d ms: retained GPU atlas changed pixels", ms)
				}
			}
		})
	}
}
