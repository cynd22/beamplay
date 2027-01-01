package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"context"
	"runtime"
	"testing"
)

// drawPicture clears only what its passes leave unwritten: with every
// texture it touches pre-filled with garbage, each path (scanlines, look
// signal, glass, plain render; overscan clip; bars on all sides) gives
// exactly the image it gives on black textures, and the bars stay 0.
func TestDrawPictureClears(t *testing.T) {
	testenv.RequireGPU(t)
	sdPath := phase0Clip(t, "t6_scanlines_480p.mkv")
	testenv.SkipNumericRace(t)
	hdPath := phase0Clip(t, "m_scroll_23976p.mkv")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	open := func(path string) (*media.Frame, media.Metadata) {
		dec, err := media.Open(path)
		if err != nil {
			t.Fatalf("headless fixture %s: %v", path, err)
		}
		t.Cleanup(dec.Close)
		f, err := dec.Next()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(f.Close)
		return f, dec.Metadata()
	}
	sd, sdMeta := open(sdPath)
	hd, hdMeta := open(hdPath)
	// 16:10 output: the 16:9 HD picture is letterboxed, the 4:3 SD one
	// pillarboxed and (integer fit) letterboxed too.
	const w, h = 1920, 1200
	base := config.Default()
	base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
	type variant struct {
		name  string
		frame *media.Frame
		meta  media.Metadata
		edit  func(*config.Config)
	}
	svideo := func(c *config.Config) { c.TubePrimaries, c.VideoLink = "trinitron", "svideo" }
	glass := func(c *config.Config) { c.Diffusion, c.Halation = .07, .1 }
	deflicker := func(c *config.Config) { c.Deflicker = 1 }
	deband := func(c *config.Config) { c.Deband, c.DebandThreshold, c.DebandGrain = true, 0, 0 }
	for _, v := range []variant{
		{"scanlines", sd, sdMeta, func(c *config.Config) {}},
		{"scanlines hbeam spot", sd, sdMeta, func(c *config.Config) { c.BeamHSigma, c.BeamBloom = .6, .1 }},
		{"scanlines signal", sd, sdMeta, svideo},
		{"scanlines overscan signal glass", sd, sdMeta, func(c *config.Config) { c.ScanlineFit = "overscan"; svideo(c); glass(c) }},
		{"scanlines halation only", sd, sdMeta, func(c *config.Config) { c.Halation = .1 }},
		{"plain", hd, hdMeta, func(c *config.Config) {}},
		{"plain signal", hd, hdMeta, svideo},
		{"plain glass", hd, hdMeta, glass},
		{"plain signal glass", hd, hdMeta, func(c *config.Config) { svideo(c); glass(c) }},
		{"sd no scanlines signal", sd, sdMeta, func(c *config.Config) { c.Scanlines = false; svideo(c) }},
		// The deflicker gain fills the plain path's bars itself (no clear).
		{"scanlines deflicker", sd, sdMeta, deflicker},
		{"scanlines signal deflicker", sd, sdMeta, func(c *config.Config) { svideo(c); deflicker(c) }},
		{"plain deflicker", hd, hdMeta, deflicker},
		{"plain signal deflicker", hd, hdMeta, func(c *config.Config) { svideo(c); deflicker(c) }},
		{"plain glass deflicker", hd, hdMeta, func(c *config.Config) { glass(c); deflicker(c) }},
		{"sd no scanlines deflicker", sd, sdMeta, func(c *config.Config) { c.Scanlines = false; deflicker(c) }},
		// The deband runs inside the picture render: the bars stay its
		// border. Threshold and grain 0 run the whole deband path (its
		// hook, tiles and textures) with an output that is the source
		// exactly, so the picture compares exactly too: the deband's
		// grain and sampling are drawn anew per render, and a tolerance
		// for them would hide a small stale-content leak (a review).
		{"scanlines deband", sd, sdMeta, deband},
		{"plain deband", hd, hdMeta, deband},
		{"plain deband deflicker", hd, hdMeta, func(c *config.Config) { deband(c); deflicker(c) }},
	} {
		t.Run(v.name, func(t *testing.T) {
			c := base
			v.edit(&c)
			plan, err := planVariant(c, v.meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			spec := plan.Setup
			if c.Deband && !spec.Deband.On() {
				t.Fatal("the deband row plans no deband")
			}
			var all []*gpu.Texture
			alloc := func(tw, th int) *gpu.Texture {
				x, err := d.NewTexture(tw, th, 16)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, x)
				return x
			}
			defer func() {
				d.Finish()
				for _, x := range all {
					x.Close()
				}
			}()
			native := alloc(spec.NativeWidth(), spec.Lines)
			var blur *gpu.Texture
			if spec.Scanlines {
				blur = alloc(BlurWidth(spec, native.Width), native.Height)
			}
			lk, err := NewLookTextures(d, []pictureSetup{spec}, []*gpu.Texture{native}, w, h)
			defer lk.Close()
			if err != nil {
				t.Fatal(err)
			}
			slot := &pictureSlot{texture: alloc(w, h)}
			if spec.Glass.Halation {
				slot.halo = alloc((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample)
			}
			touched := append([]*gpu.Texture{native, slot.texture}, lk.all...)
			if blur != nil {
				touched = append(touched, blur)
			}
			if slot.halo != nil {
				touched = append(touched, slot.halo)
			}
			draw := func(fill float32) ([]float32, []float32) {
				for _, x := range touched {
					x.Clear(fill, fill/2, fill, 1)
				}
				if err := drawPicture(context.Background(), d, slot, lk, spec, 0, native, blur, v.frame.AVFrame(), nil, nil); err != nil {
					t.Fatal(err)
				}
				d.Finish()
				field, err := slot.texture.Readback()
				if err != nil {
					t.Fatal(err)
				}
				var halo []float32
				if slot.halo != nil {
					if halo, err = slot.halo.Readback(); err != nil {
						t.Fatal(err)
					}
				}
				return field, halo
			}
			want, wantHalo := draw(0)
			got, gotHalo := draw(7)
			rc := spec.Rect
			x0, y0, x1, y1 := rc.Left, rc.Top, rc.Left+rc.Width, rc.Top+rc.Height
			if spec.Scanlines {
				x0, y0, x1, y1 = max(x0, rc.ClipLeft), max(y0, rc.ClipTop), min(x1, rc.ClipLeft+rc.ClipWidth), min(y1, rc.ClipTop+rc.ClipHeight)
			}
			if x0 <= 0 && y0 <= 0 && x1 >= w && y1 >= h {
				t.Fatalf("fixture has no bars: %+v", rc)
			}
			lit := 0
			for y := range h {
				for x := range w {
					i := (y*w + x) * 4
					inside := x >= x0 && x < x1 && y >= y0 && y < y1
					for ch := range 3 {
						if got[i+ch] != want[i+ch] {
							t.Fatalf("(%d,%d) ch %d: %g on garbage, %g on black (rect %+v)", x, y, ch, got[i+ch], want[i+ch], rc)
						}
					}
					if inside {
						if got[i] > 0 || got[i+1] > 0 || got[i+2] > 0 {
							lit++
						}
					} else if spec.Glass.Diffusion == 0 && (got[i] != 0 || got[i+1] != 0 || got[i+2] != 0) {
						// Diffusion legitimately spreads light a little past the
						t.Fatalf("bar pixel (%d,%d) = %v (picture %d,%d-%d,%d)", x, y, got[i:i+3], x0, y0, x1, y1)
					}
				}
			}
			if lit == 0 {
				t.Fatal("no picture drawn")
			}
			for i := range gotHalo {
				if i%4 != 3 && gotHalo[i] != wantHalo[i] {
					t.Fatalf("halo texel %d: %g on garbage, %g on black", i/4, gotHalo[i], wantHalo[i])
				}
			}
		})
	}
}
