package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"math"
	"runtime"
	"testing"
	"time"
)

// A styled ASS sign (red, 1.0-2.0 s, centred at script (240,60) of 320x240)
// is composited by the picture render into the field image at the right
// place and time, in linear light no brighter than video white, and is
// absent outside its time range; it also survives the scanline stage.
func TestSubtitleOverlayPlaceTimeAndScanlines(t *testing.T) {
	d := device(t)
	mkv, ass := subtest.Fixture(t)
	decoder, err := media.Open(mkv)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestDecoder(d, decoder)
	streams, err := decoder.SubtitleStreams()
	if err != nil {
		t.Fatal(err)
	}
	choice, err := subs.Choose(streams, "", subs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := decoder.Attachments()
	if err != nil {
		t.Fatal(err)
	}
	meta := decoder.Metadata()
	// Picture rectangle offset inside a larger field image, as in playback.
	const fieldW, fieldH, left, top, w, h = 400, 300, 40, 30, 320, 240
	full, err := subs.Open(choice, fonts, subs.Config{FrameWidth: w, FrameHeight: h, StorageWidth: meta.Width, StorageHeight: meta.Height, VideoMatrix: meta.Color.Matrix, VideoRange: meta.Color.Range, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	// Scanline path: drawn at tube-line height (120 lines, pitch 2), here
	// from the same script as a sidecar file so it needs no demux feed.
	tube, err := subs.Open(subs.Choice{Source: "file", File: ass}, fonts, subs.Config{FrameWidth: w, FrameHeight: h / 2, StorageWidth: meta.Width, StorageHeight: meta.Height, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tube.Close()
	fn, ctx := full.Sink()
	decoder.SetSubtitleSink(choice.Stream.Stream, fn, ctx)
	defer decoder.SetSubtitleSink(-1, nil, nil)
	overlay, err := d.NewOverlay()
	if err != nil {
		t.Fatal(err)
	}
	defer overlay.Close()
	field := texture(t, d, fieldW, fieldH, 16)
	native := texture(t, d, w, h/2, 16)
	scan := texture(t, d, w, h, 16)

	upload := func(r *subs.Renderer, at time.Duration) {
		t.Helper()
		r.Render(at)
		atlas, aw, ah, rows, parts := r.Overlay()
		if err := overlay.Update(atlas, aw, ah, rows, parts); err != nil {
			t.Fatal(err)
		}
	}
	pixel := func(p []float32, width, x, y int) [3]float32 {
		i := (y*width + x) * 4
		return [3]float32{p[i], p[i+1], p[i+2]}
	}
	checked := map[time.Duration]bool{}
	for len(checked) < 3 {
		frame, err := decoder.Next()
		if err != nil {
			t.Fatal(err)
		}
		at := frame.Metadata().Timestamp
		var want time.Duration
		switch {
		case at >= 500*time.Millisecond && !checked[500*time.Millisecond]:
			want = 500 * time.Millisecond
		case at >= 1500*time.Millisecond && !checked[1500*time.Millisecond]:
			want = 1500 * time.Millisecond
		case at >= 2500*time.Millisecond && !checked[2500*time.Millisecond]:
			want = 2500 * time.Millisecond
		default:
			closeTestFrame(d, frame)
			continue
		}
		checked[want] = true
		inside := want == 1500*time.Millisecond
		upload(full, at)
		if (overlay.Parts() > 0) != inside {
			t.Fatalf("%v: %d overlay parts, inside=%t", at, overlay.Parts(), inside)
		}
		field.Clear(0, 0, 0, 1)
		if err := d.RenderAVFrameOverlay(field, frame.AVFrame(), left, top, w, h, overlay); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(frame)
		px, err := field.Readback()
		if err != nil {
			t.Fatal(err)
		}
		var peak float32
		lit := 0
		for y := 0; y < fieldH; y++ {
			for x := 0; x < fieldW; x++ {
				c := pixel(px, fieldW, x, y)
				m := max(c[0], c[1], c[2])
				peak = max(peak, m)
				if m > .01 {
					lit++
					// Only inside the sign's box in the picture's upper right.
					if x < left+w/2 || x >= left+w || y < top || y >= top+h/2 {
						t.Fatalf("%v: light at (%d,%d) %v outside the sign", at, x, y, c)
					}
				}
			}
		}
		if !inside {
			if lit != 0 {
				t.Fatalf("%v: %d lit pixels outside the event", at, lit)
			}
			closeTestFrame(d, frame)
			continue
		}
		centre := pixel(px, fieldW, left+240, top+60)
		if centre[0] < .5 || centre[0] < 5*centre[1] || centre[0] < 10*centre[2] {
			t.Fatalf("sign centre %v, want linear red", centre)
		}
		if peak > 1.001 {
			t.Fatalf("subtitle peak %g exceeds video white", peak)
		}
		t.Logf("sign: %d lit pixels, centre %v, peak %g", lit, centre, peak)

		// The same sign drawn on its own after the picture (DrawOverlay, the
		// deflicker's route: picture, gain, then subtitles) lands on the
		// same pixels with the same colour, and touches nothing else.
		apart := texture(t, d, fieldW, fieldH, 16)
		if err := d.RenderAVFrame(apart, frame.AVFrame(), left, top, w, h); err != nil {
			t.Fatal(err)
		}
		if err := d.DrawOverlay(apart, frame.AVFrame(), left, top, w, h, overlay); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(frame)
		ap, err := apart.Readback()
		if err != nil {
			t.Fatal(err)
		}
		worst := 0.0
		for i := range px {
			if i%4 != 3 {
				worst = max(worst, math.Abs(float64(ap[i]-px[i])))
			}
		}
		t.Logf("sign drawn apart: worst |difference| from the one-pass render %g", worst)
		if worst > 2e-3 {
			t.Fatalf("DrawOverlay differs from the in-render subtitles by %g", worst)
		}
		if err := d.DrawOverlay(apart, nil, left, top, w, h, overlay); err == nil {
			t.Fatal("DrawOverlay without a frame accepted")
		}
		if err := d.DrawOverlay(apart, frame.AVFrame(), left, top, w, h, nil); err != nil {
			t.Fatal(err)
		}

		// Scanline path: overlay into the tube-line image, then scanlines.
		upload(tube, at)
		if err := d.RenderAVFrameOverlay(native, frame.AVFrame(), 0, 0, w, h/2, overlay); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(frame)
		if err := d.ScanlineRect(scan, native, 0, 0, w, 2, .32); err != nil {
			t.Fatal(err)
		}
		sp, err := scan.Readback()
		if err != nil {
			t.Fatal(err)
		}
		centre = pixel(sp, w, 240, 60)
		if centre[0] < .3 || centre[0] < 5*centre[1] {
			t.Fatalf("scanline sign centre %v, want red", centre)
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if c := pixel(sp, w, x, y); max(c[0], c[1], c[2]) > .01 && (x < w/2 || y >= h/2) {
					t.Fatalf("scanline light at (%d,%d) %v outside the sign", x, y, c)
				}
			}
		}
		closeTestFrame(d, frame)
	}
	if diag := d.Diagnostics(); d.Failed() || diag.ValidationErrors != 0 {
		t.Fatalf("device failed=%t validation errors=%d (validation enabled=%t)", d.Failed(), diag.ValidationErrors, diag.ValidationEnabled)
	} else {
		t.Logf("validation enabled=%t errors=0", diag.ValidationEnabled)
	}
}
