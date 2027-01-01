package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
	"context"
	"math"
	"runtime"
	"testing"
	"time"
)

// deflickerRun draws every frame of path through drawPicture with config c
// on a w x h panel and returns each field's mean luma and deflicker gain.
// The deflicker resets at the start, as at a seek.
func deflickerRun(t *testing.T, d *gpu.Device, path string, c config.Config, w, h int) (means, gains []float64, cost time.Duration) {
	t.Helper()
	return deflickerRunWith(t, d, path, c, w, h, nil, nil)
}

// deflickerRunWith is deflickerRun with subtitles (subs, given the picture
// setup, returns the overlay drawn on every frame; nil: none) and a look at
// each drawn field (field reads back frame n's RGBA texels).
func deflickerRunWith(t *testing.T, d *gpu.Device, path string, c config.Config, w, h int, subs func(pictureSetup) *gpu.Overlay, inspect func(n int, sp pictureSetup, field func() []float32)) (means, gains []float64, cost time.Duration) {
	t.Helper()
	return deflickerRunClip(t, d, path, mediatest.FlickerFrames, c, w, h, subs, inspect, nil)
}

// deflickerRunClip is deflickerRunWith for any clip of frames frames;
// skip (nil: none) leaves frame n undrawn, a seek over it (its mean and
// gain are NaN, and the next frame drawn follows a ResetDeflicker).
func deflickerRunClip(t *testing.T, d *gpu.Device, path string, frames int, c config.Config, w, h int, subs func(pictureSetup) *gpu.Overlay, inspect func(n int, sp pictureSetup, field func() []float32), skip func(n int) bool) (means, gains []float64, cost time.Duration) {
	t.Helper()
	return deflickerRunFiles(t, d, []string{path}, frames, c, w, h, subs, inspect, skip)
}

// deflickerRunFiles plays paths one after another through one set of
// textures (one filter), loading each next file as the player does
// (ForgetDeflicker; the same picture layout); frames counts them all.
func deflickerRunFiles(t *testing.T, d *gpu.Device, paths []string, frames int, c config.Config, w, h int, subs func(pictureSetup) *gpu.Overlay, inspect func(n int, sp pictureSetup, field func() []float32), skip func(n int) bool) (means, gains []float64, cost time.Duration) {
	t.Helper()
	dec, err := media.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { dec.Close() }()
	v, err := planVariant(c, dec.Metadata(), w, h)
	if err != nil {
		t.Fatal(err)
	}
	sp := v.Setup
	tex, err := NewTextures(d, []pictureSetup{sp}, w, h)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	if (tex.Looks.dfl != nil) != (c.Deflicker > 0) || (tex.Looks.gained[0] != nil) != (c.Deflicker > 0) {
		t.Fatalf("deflicker %g: textures %v %v", c.Deflicker, tex.Looks.dfl, tex.Looks.gained)
	}
	field, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer field.Close()
	halo, err := d.NewTexture((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer halo.Close()
	slot := &pictureSlot{texture: field, halo: halo}
	// The field's mean: box means on the GPU (w and h are multiples of
	// 8 x Downsample, so every block is whole), summed here.
	low, err := d.NewTexture(w/look.Downsample, h/look.Downsample, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer low.Close()
	native := tex.Natives[0]
	var overlay *gpu.Overlay
	if subs != nil {
		overlay = subs(sp)
	}
	for next := 1; ; {
		f, err := dec.Next()
		if err != nil {
			if next == len(paths) {
				break
			}
			dec.Close()
			if dec, err = media.Open(paths[next]); err != nil {
				t.Fatal(err)
			}
			next++
			tex.Looks.ForgetDeflicker()
			continue
		}
		if skip != nil && skip(len(means)) {
			f.Close()
			tex.Looks.ResetDeflicker()
			means, gains = append(means, math.NaN()), append(gains, math.NaN())
			continue
		}
		tex.Looks.FrameAt(f.Metadata().Timestamp)
		t0 := time.Now()
		err = drawPicture(context.Background(), d, slot, tex.Looks, sp, 0, native, tex.BlurFor(sp, native), f.AVFrame(), overlay, nil)
		d.Finish()
		cost += time.Since(t0)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if inspect != nil {
			inspect(len(means), sp, func() []float32 {
				px, err := field.Readback()
				if err != nil {
					t.Fatal(err)
				}
				return px
			})
		}
		if err := d.LookDown(low, field); err != nil {
			t.Fatal(err)
		}
		px, err := low.Readback()
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		for i := 0; i < len(px); i += 4 {
			sum += .2627*float64(px[i]) + .6780*float64(px[i+1]) + .0593*float64(px[i+2])
		}
		means = append(means, sum/float64(len(px)/4))
		g := 1.0
		if tex.Looks.dfl != nil {
			g = tex.Looks.dfl.last.Gain
		}
		gains = append(gains, g)
	}
	if len(means) != frames {
		t.Fatalf("%d frames decoded", len(means))
	}
	return means, gains, cost / time.Duration(len(means))
}

// The deflicker on a synthetic film-scan clip (mediatest.Flicker: +/-3 %
// exposure alternating every frame over a hold, a fade to 40 % and a hard
// cut), end to end through drawPicture for each picture path: frame-to-
// frame variation of the field's mean drops from ~6 % to well under 1 %
// while the fade still fades and the cut still cuts; frames the filter
// passes at gain 1 (the first, the cut) are bit-identical to deflicker off.
func TestDeflickerSyntheticClip(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	path := mediatest.Flicker(t)
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 1536, 1152 // 2 panel rows per tube line for 480
	for _, tc := range []struct {
		name string
		set  func(*config.Config)
	}{
		{"SD 480 scanlines", func(c *config.Config) { c.TubeLines = 480; c.Diffusion, c.Halation = .05, .025 }},
		{"SD 480 S-video", func(c *config.Config) { c.TubeLines = 480; c.VideoLink, c.TubePrimaries = "svideo", "trinitron" }},
		{"HD plain", func(c *config.Config) { c.Scanlines = false }},
		{"HD tube colour", func(c *config.Config) { c.Scanlines, c.TubePrimaries = false, "p22" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
			tc.set(&c)
			off, _, offCost := deflickerRun(t, d, path, c, w, h)
			c.Deflicker = 1
			on, gains, onCost := deflickerRun(t, d, path, c, w, h)
			t.Logf("per source frame (drawPicture + drain, %dx%d panel): off %.3f ms, on %.3f ms", w, h, ms(offCost), ms(onCost))
			step := func(m []float64, n int) float64 { return math.Log(m[n] / m[n-1]) }
			// The holds, past a few frames after each reset and after the fade:
			// no flicker left. Settling after the fade's end is gradual. At
			// the file's start no flicker has been seen yet, so its first
			// frames pass as they are (the filter learns the flicker within
			// about 8 frames); after the cut it is known, so the cut settles.
			worst := func(m []float64, spans ...[2]int) (w float64, at int) {
				for _, span := range spans {
					for n := span[0]; n < span[1]; n++ {
						if math.Abs(step(m, n)) > w {
							w, at = math.Abs(step(m, n)), n
						}
					}
				}
				return w, at
			}
			holds := [][2]int{{8, mediatest.FlickerFadeStart}, {mediatest.FlickerFadeEnd + 12, mediatest.FlickerCut}, {mediatest.FlickerCut + 6, mediatest.FlickerFrames}}
			worstOn, worstAt := worst(on, holds...)
			settle, settleAt := worst(on, [2]int{mediatest.FlickerCut + 1, mediatest.FlickerCut + 6})
			// After the fade the picture eases to a stop: still going down
			// (no overshoot back up), never faster than half the fade's last
			// step (the 2-frame mean's half frame).
			last := step(off, mediatest.FlickerFadeEnd-1) + step(off, mediatest.FlickerFadeEnd)
			for n := mediatest.FlickerFadeEnd + 1; n < mediatest.FlickerFadeEnd+24; n++ {
				if s := step(on, n); s > .001 || s < last/4-.002 {
					t.Fatalf("after the fade, frame %d steps %.4f (the fade's last %.4f)", n, s, last/2)
				}
			}
			worstOff := 1.0
			for _, span := range holds {
				for n := span[0]; n < span[1]; n++ {
					worstOff = min(worstOff, math.Abs(step(off, n)))
				}
			}
			// Through the fade the picture keeps going down, smoothly: the
			// step changes by much less than the flicker's.
			worstBend, bendAt := 0.0, 0
			for n := mediatest.FlickerFadeStart + 2; n < mediatest.FlickerFadeEnd; n++ {
				if on[n] >= on[n-1] {
					t.Fatalf("fade frame %d: %.5f after %.5f", n, on[n], on[n-1])
				}
				if b := math.Abs(step(on, n) - step(on, n-1)); b > worstBend {
					worstBend, bendAt = b, n
				}
			}
			t.Logf("frame-to-frame |dlog mean| in the holds: off >= %.4f, on <= %.4f (frame %d); settling after a reset <= %.4f (frame %d); in the fade |change of step| <= %.4f (frame %d)",
				worstOff, worstOn, worstAt, settle, settleAt, worstBend, bendAt)
			if worstOff < .045 || worstOn > .003 || settle > .006 || worstBend > .008 {
				t.Fatalf("frame-to-frame variation off >= %.4f, on <= %.4f, settling %.4f, fade bend %.4f", worstOff, worstOn, settle, worstBend)
			}
			// The fade still fades: end over start like the source's
			// (2-frame means take the alternation out of deflicker off).
			pair := func(m []float64, n int) float64 { return (m[n] + m[n+1]) / 2 }
			fadeOff := pair(off, mediatest.FlickerFadeEnd+20) / pair(off, mediatest.FlickerFadeStart-10)
			fadeOn := on[mediatest.FlickerFadeEnd+20] / on[mediatest.FlickerFadeStart-10]
			t.Logf("fade 40 %%: off %.4f, on %.4f", fadeOff, fadeOn)
			if math.Abs(fadeOn/fadeOff-1) > .02 {
				t.Fatalf("fade ratio on %.4f vs off %.4f", fadeOn, fadeOff)
			}
			// The cut cuts: its frame passes untouched (bit-identical), and
			// the new scene settles where the source puts it.
			cut := mediatest.FlickerCut
			if on[cut] != off[cut] || gains[cut] != 1 || on[0] != off[0] || gains[0] != 1 {
				t.Fatalf("cut frame %g vs %g (gain %g), first %g vs %g", on[cut], off[cut], gains[cut], on[0], off[0])
			}
			if after, before := pair(off, cut+10)/pair(off, cut-10), on[cut+10]/on[cut-10]; math.Abs(before/after-1) > .02 {
				t.Fatalf("across the cut on %.4f, off %.4f", before, after)
			}
			for n, g := range gains {
				if g < 1/look.DeflickerMaxGain || g > look.DeflickerMaxGain {
					t.Fatalf("frame %d gain %g outside the clamp", n, g)
				}
			}
		})
	}
}

// Subtitles beamplay draws are not deflickered and don't move the
// measurement: two steady opaque boxes (white at video white, and grey) on
// the flicker clip stay exactly as with deflicker off on every frame and
// every picture path, and the frame gains are the same as with no
// subtitles at all. (The gain once went onto the subtitles too: a steady
// grey line alternated by ~5 % frame to frame.)
func TestDeflickerLeavesSubtitlesSteady(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	path := mediatest.Flicker(t)
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 1536, 1152
	// Box i covers fractions box[i] (x0, y0, x1, y1) of the picture window.
	box := [2][4]float64{{.15, .6, .45, .85}, {.55, .6, .85, .85}}
	grey := [2]float32{1, .5}
	atlas := make([]byte, 16*16)
	for i := range atlas {
		atlas[i] = 255
	}
	var overlays []*gpu.Overlay
	defer func() {
		for _, o := range overlays {
			o.Close()
		}
	}()
	subs := func(sp pictureSetup) *gpu.Overlay {
		o, err := d.NewOverlay()
		if err != nil {
			t.Fatal(err)
		}
		overlays = append(overlays, o)
		var parts []float32
		for i, b := range box {
			ww, wh := float64(sp.Window.Width), float64(sp.Window.Height)
			parts = append(parts, 0, 0, 16, 16, float32(b[0]*ww), float32(b[1]*wh), float32(b[2]*ww), float32(b[3]*wh), grey[i], grey[i], grey[i], 1)
		}
		if err := o.Update(atlas, 16, 16, 16, parts); err != nil {
			t.Fatal(err)
		}
		return o
	}
	boxMean := func(sp pictureSetup, px []float32, i int) float64 {
		return fieldBoxMean(t, sp, px, w, box[i])
	}
	for _, tc := range []struct {
		name string
		set  func(*config.Config)
	}{
		{"SD 480 scanlines", func(c *config.Config) { c.TubeLines = 480 }},
		{"SD 480 S-video", func(c *config.Config) { c.TubeLines = 480; c.VideoLink, c.TubePrimaries = "svideo", "trinitron" }},
		{"HD plain", func(c *config.Config) { c.Scanlines = false }},
		{"HD tube colour", func(c *config.Config) { c.Scanlines, c.TubePrimaries = false, "p22" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
			tc.set(&c)
			// The first hold (flicker at full swing), the fade's start and
			// the cut (read back: the slow part).
			record := func(m *[][2]float64) func(int, pictureSetup, func() []float32) {
				return func(n int, sp pictureSetup, field func() []float32) {
					if n < mediatest.FlickerFadeStart+8 || (n >= mediatest.FlickerCut-2 && n < mediatest.FlickerCut+4) {
						px := field()
						*m = append(*m, [2]float64{boxMean(sp, px, 0), boxMean(sp, px, 1)})
					}
				}
			}
			var off, on [][2]float64
			deflickerRunWith(t, d, path, c, w, h, subs, record(&off))
			c.Deflicker = 1
			_, gainsSubs, _ := deflickerRunWith(t, d, path, c, w, h, subs, record(&on))
			_, gains, _ := deflickerRun(t, d, path, c, w, h)
			worstOff, worstOn, worstStep := 0.0, 0.0, 0.0
			for n := range on {
				for i := range 2 {
					worstOn = max(worstOn, math.Abs(on[n][i]-off[n][i]))
					if n > 0 {
						worstStep = max(worstStep, math.Abs(math.Log(on[n][i]/on[n-1][i])))
						worstOff = max(worstOff, math.Abs(math.Log(off[n][i]/off[n-1][i])))
					}
				}
			}
			for n := range gains {
				if gainsSubs[n] != gains[n] {
					t.Fatalf("frame %d: gain %g with subtitles, %g without", n, gainsSubs[n], gains[n])
				}
			}
			t.Logf("boxes (white %.4f, grey %.4f): |on - off| <= %.2g, frame-to-frame |dlog| on <= %.2g (off <= %.2g); gains identical with and without subtitles",
				on[0][0], on[0][1], worstOn, worstStep, worstOff)
			if worstOn > 1e-3 || worstStep > 1e-3 || on[0][1] < .1 {
				t.Fatalf("subtitles moved by the deflicker: |on - off| %.4g, |dlog| %.4g", worstOn, worstStep)
			}
		})
	}
}

// A paused redraw (a subtitle, look or A/B switch: a seek back to the
// frame on screen) re-runs that frame's own step, so the still keeps its
// gain; a seek anywhere else starts afresh at gain 1, and a look switch
// that replaces the textures carries the history over.
func TestDeflickerRedrawKeepsGain(t *testing.T) {
	// Frame n of a steady picture with +/-3 % alternating exposure.
	show := func(f *deflicker, n int, strength float64) {
		e := float32(1 + .03*float64(1-2*(n%2)))
		for i := range f.luma {
			f.luma[i] = .2 * e * float32(1+i%7)
		}
		f.at = frame(n)
		f.step(strength, .5)
	}
	f := &deflicker{}
	for n := range 12 {
		show(f, n, 1)
	}
	shown := f.last.Gain
	if math.Abs(shown-1) < .01 {
		t.Fatalf("gain %g: the clip's flicker should be corrected", shown)
	}
	// Paused: a subtitle switch, then a strength change, both redraw frame 11.
	f.seeked = true
	show(f, 11, 1)
	if f.last.Gain != shown || f.last.Reset {
		t.Fatalf("redraw: gain %g (reset %t), shown with %g", f.last.Gain, f.last.Reset, shown)
	}
	f.seeked = true
	show(f, 11, .5)
	if want := math.Exp(math.Log(shown) / 2); math.Abs(f.last.Gain-want) > 1e-12 {
		t.Fatalf("redraw at strength .5: gain %g, want %g", f.last.Gain, want)
	}
	// A look switch with new textures, then playing on: as if never paused.
	g := &deflicker{}
	(&LookTextures{dfl: g}).AdoptDeflicker(&LookTextures{dfl: f})
	(*LookTextures)(nil).AdoptDeflicker(&LookTextures{dfl: f})
	(&LookTextures{dfl: &deflicker{}}).AdoptDeflicker(&LookTextures{})
	ref := &deflicker{}
	for n := range 14 {
		show(ref, n, 1)
	}
	show(g, 12, 1)
	show(g, 13, 1)
	if g.last.Gain != ref.last.Gain || g.last.Reset {
		t.Fatalf("after the switch: gain %g, never paused %g", g.last.Gain, ref.last.Gain)
	}
	// A real seek: another frame, no history.
	g.seeked = true
	show(g, 40, 1)
	if !g.last.Reset || g.last.Gain != 1 {
		t.Fatalf("after a seek elsewhere: %+v", g.last)
	}
}

// fieldBoxMean is the mean luma of the central half of box b (fractions
// x0, y0, x1, y1 of the picture window) in a w-wide field px.
func fieldBoxMean(t *testing.T, sp pictureSetup, px []float32, w int, b [4]float64) float64 {
	t.Helper()
	rc, wn := sp.Rect, sp.Window
	var x0, y0, x1, y1 float64
	fx := func(f float64) float64 { return float64(wn.Left) + f*float64(wn.Width) }
	fy := func(f float64) float64 { return float64(wn.Top) + f*float64(wn.Height) }
	cx0, cx1 := (3*b[0]+b[2])/4, (b[0]+3*b[2])/4
	cy0, cy1 := (3*b[1]+b[3])/4, (b[1]+3*b[3])/4
	if sp.Scanlines { // window in tube samples x lines
		sx := float64(rc.Width) / float64(sp.NativeWidth())
		x0, x1 = float64(rc.Left)+fx(cx0)*sx, float64(rc.Left)+fx(cx1)*sx
		y0, y1 = float64(rc.Top)+fy(cy0)*rc.Pitch, float64(rc.Top)+fy(cy1)*rc.Pitch
	} else {
		x0, x1 = float64(rc.Left)+fx(cx0), float64(rc.Left)+fx(cx1)
		y0, y1 = float64(rc.Top)+fy(cy0), float64(rc.Top)+fy(cy1)
	}
	var sum float64
	n := 0
	for y := int(y0); y < int(y1); y++ {
		for x := int(x0); x < int(x1); x++ {
			i := (y*w + x) * 4
			sum += .2627*float64(px[i]) + .6780*float64(px[i+1]) + .0593*float64(px[i+2])
			n++
		}
	}
	if n == 0 {
		t.Fatalf("box %v outside the field", b)
	}
	return sum / float64(n)
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// The look keys reach the picture setup; turning the deflicker on or off is
// a texture-layout change (a live look switch allocates or drops its
// textures), its strength or window alone is not; a reset forgets history.
func TestDeflickerPlanAndLayout(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 480
	meta := media.Metadata{Width: 1440, Height: 1080, FrameRate: media.Rate{Num: 24000, Den: 1001}, SAR: media.Rate{Num: 1, Den: 1}, Color: media.Color{Primaries: "bt709"}}
	plan := func(strength, window float64) pictureSetup {
		c.Deflicker, c.DeflickerWindow = strength, window
		v, err := planVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		return v.Setup
	}
	off, on, stronger := plan(0, .5), plan(.6, .5), plan(1, .3)
	if off.Deflicker != 0 || on.Deflicker != .6 || on.DeflickerWindow != .5 || stronger.DeflickerWindow != .3 {
		t.Fatalf("setups %v %v %v", off.Deflicker, on.Deflicker, stronger.DeflickerWindow)
	}
	if !textureLayoutChanged([]pictureSetup{off}, []pictureSetup{on}) || textureLayoutChanged([]pictureSetup{on}, []pictureSetup{stronger}) {
		t.Fatal("deflicker on/off must change the texture layout, its strength must not")
	}
	lk := &LookTextures{dfl: &deflicker{}}
	for i := range lk.dfl.luma {
		lk.dfl.luma[i] = .3
	}
	lk.FrameAt(0)
	lk.dfl.step(1, .5)
	lk.FrameAt(frame(1))
	lk.ResetDeflicker()
	if lk.dfl.step(1, .5); !lk.dfl.last.Reset {
		t.Fatalf("after resetDeflicker: %+v", lk.dfl.last)
	}
	(*LookTextures)(nil).ResetDeflicker() // no deflicker: nothing to do
	(&LookTextures{}).FrameAt(0)
}

func frame(n int) time.Duration { return time.Duration(n) * time.Second * 1001 / 24000 }
