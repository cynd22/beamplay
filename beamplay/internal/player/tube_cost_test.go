package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/testenv"
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

// Per source frame GPU cost (wall, GPU drained) of drawPicture on the 4K
// panel for an SD look (480 lines), by source shape, RGB and S-video, and
// the per-refresh beam pass on 4K fields. The DVD tube changes only
// where the picture lands in the 720 x 480 image, so both should hold. A
// 480-line DVD on PAL's 576 lines is resampled here, per source
// frame; the refresh pass reads 4K fields whatever the line count.
func TestDVDTubeCost4K(t *testing.T) {
	testenv.RequireGPU(t)
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("set BEAMPLAY_COST_TESTS=1 to measure GPU cost")
	}
	if testing.Short() {
		t.Skip("timing")
	}
	path := phase0Clip(t, "m_scroll_23976p.mkv")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, frame := tubeCostInput(t, path)
	const w, h = 3840, 2160
	cost := func(f func() error) float64 {
		if err := f(); err != nil {
			t.Fatal(err)
		}
		d.Finish()
		const n = 40
		t0 := time.Now()
		for range n {
			if err := f(); err != nil {
				t.Fatal(err)
			}
		}
		d.Finish()
		return float64(time.Since(t0).Microseconds()) / 1000 / n
	}
	var err error
	one := media.Rate{Num: 1, Den: 1}
	for _, s := range []struct {
		name  string
		meta  media.Metadata
		lines int
	}{
		{"4:3 DVD", media.Metadata{Width: 720, Height: 480, SAR: media.Rate{Num: 8, Den: 9}}, 480},
		{"16:9 BD", media.Metadata{Width: 1920, Height: 1080, SAR: one}, 480},
		{"scope 1920x800", media.Metadata{Width: 1920, Height: 800, SAR: one}, 480},
		{"4:3 DVD on PAL 576", media.Metadata{Width: 720, Height: 480, SAR: media.Rate{Num: 8, Den: 9}}, 576},
		{"PAL 4:3 DVD", media.Metadata{Width: 720, Height: 576, SAR: media.Rate{Num: 16, Den: 15}}, 576},
	} {
		// The deflicker (rgb + deflicker) adds per source frame: the grid
		// measurement, its readback round trip and the gain pass. The
		// deband (rgb + deband) runs inside the picture render on the
		// decoded frame (this fixture is 1920x1080 8-bit whatever the
		// planned shape), so its cost is the source's size, not the tube's.
		for _, link := range []string{"rgb", "svideo", "rgb + deflicker", "rgb + deband", "rgb + deband + deflicker"} {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines, c.VideoLink, c.TubePrimaries = 240, 400, 270, s.lines, link, "trinitron"
			switch link {
			case "rgb + deflicker":
				c.VideoLink, c.Deflicker = "rgb", 1
			case "rgb + deband":
				c.VideoLink, c.Deband = "rgb", true
			case "rgb + deband + deflicker":
				c.VideoLink, c.Deband, c.Deflicker = "rgb", true, 1
			}
			c.Diffusion, c.Halation = .07, .1
			m := s.meta
			m.FrameRate, m.Color = media.Rate{Num: 24000, Den: 1001}, media.Color{Primaries: "bt709"}
			v, err := planVariant(c, m, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.setup
			var all []*gpu.Texture
			alloc := func(tw, th int) *gpu.Texture {
				x, err := d.NewTexture(tw, th, 16)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, x)
				return x
			}
			native := alloc(sp.NativeWidth(), sp.Lines)
			blur := alloc(picture.BlurWidth(sp, native.Width), native.Height)
			lk, err := picture.NewLookTextures(d, []pictureSetup{sp}, []*gpu.Texture{native}, w, h)
			if err != nil {
				t.Fatal(err)
			}
			slot := &pictureSlot{texture: alloc(w, h), halo: alloc((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample)}
			ms := cost(func() error {
				return drawPicture(context.Background(), d, slot.texture, slot.halo, lk, sp, 0, native, blur, frame.AVFrame(), nil, nil)
			})
			t.Logf("per source frame %s %s (%d lines, tube %dx%d): %.3f ms", s.name, link, sp.Lines, sp.Rect.Width, sp.Rect.Height, ms)
			d.Finish()
			lk.Close()
			for _, x := range all {
				x.Close()
			}
		}
	}
	// HD sources without scanlines (the plain path; a
	// Blu-ray source is 1440x1080; the deband rows deband the 1920x1080 fixture): with the deflicker the picture is rendered into
	// its own texture, measured, and gained into the field (which then
	// needs no clear); subtitles, when shown, are drawn after the gain.
	ov, err := d.NewOverlay()
	if err != nil {
		t.Fatal(err)
	}
	defer ov.Close()
	atlas := make([]byte, 256*32)
	for i := range atlas {
		atlas[i] = byte(i)
	}
	if err := ov.Update(atlas, 256, 32, 32, []float32{0, 0, 256, 32, 600, 1700, 2400, 1900, 1, 1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		name string
		meta media.Metadata
	}{
		{"4:3 BD 1440x1080", media.Metadata{Width: 1440, Height: 1080, SAR: one}},
		{"16:9 BD", media.Metadata{Width: 1920, Height: 1080, SAR: one}},
	} {
		for _, row := range []struct {
			name      string
			deflicker float64
			deband    bool
			subs      *gpu.Overlay
		}{{"plain", 0, false, nil}, {"plain + deflicker", 1, false, nil}, {"plain + subtitles", 0, false, ov}, {"plain + deflicker + subtitles", 1, false, ov},
			{"plain + deband", 0, true, nil}, {"plain + deband + deflicker + subtitles", 1, true, ov}} {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.Scanlines, c.Deflicker, c.Deband = 240, 400, 270, false, row.deflicker, row.deband
			m := s.meta
			m.FrameRate, m.Color = media.Rate{Num: 24000, Den: 1001}, media.Color{Primaries: "bt709"}
			v, err := planVariant(c, m, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.setup
			native, err := d.NewTexture(sp.NativeWidth(), sp.Lines, 16)
			if err != nil {
				t.Fatal(err)
			}
			lk, err := picture.NewLookTextures(d, []pictureSetup{sp}, []*gpu.Texture{native}, w, h)
			if err != nil {
				t.Fatal(err)
			}
			field, err := d.NewTexture(w, h, 16)
			if err != nil {
				t.Fatal(err)
			}
			slot := &pictureSlot{texture: field}
			ms := cost(func() error {
				return drawPicture(context.Background(), d, slot.texture, slot.halo, lk, sp, 0, native, nil, frame.AVFrame(), row.subs, nil)
			})
			t.Logf("per source frame %s %s (picture %dx%d): %.3f ms", s.name, row.name, sp.Rect.Width, sp.Rect.Height, ms)
			d.Finish()
			lk.Close()
			field.Close()
			native.Close()
		}
	}
	f := [4]*gpu.Texture{}
	for i := range f {
		if f[i], err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
		defer f[i].Close()
		f[i].Clear(.4, .4, .4, 1)
	}
	p := gpu.RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Phase: .3, Mask: true, MaskSize: 3, MaskStrength: .7, MaskCut: .7, SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true, PhosphorDecay: .25, BlackLift: .2}
	t.Logf("per refresh beam pass 4K: %.3f ms", cost(func() error { return d.Refresh(f[3], f[0], f[1], f[2], p) }))
}

// Shared by the isolated cost test and the paced soak. The caller pins its
// refresh goroutine; cleanup runs after the soak has joined its picture worker.
func tubeCostInput(t *testing.T, path string) (*gpu.Device, *media.Frame) {
	t.Helper()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	dec, err := media.Open(path)
	if err != nil {
		t.Fatalf("headless fixture: %v", err)
	}
	t.Cleanup(dec.Close)
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Finish()
		frame.Close()
	})
	return d, frame
}
