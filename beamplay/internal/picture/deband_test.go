package picture

import (
	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"

	"testing"
)

// The deband (look keys deband*, libplacebo's pl_deband inside the picture
// render) on synthetic 8-bit clips, at the default settings (2 passes, mpv
// threshold 48, radius 16, grain 32). Code values below are the field's
// BT.2020 luma taken back through the SDR 2.4 gamma, x 219: 8-bit video
// codes above black, so a step of one source code is ~1.

// dbClip writes a frames-long 720x480 (SAR 8:9, 23.976p, BT.601 limited)
// clip: vf runs on a 16-bit 4:2:0 picture (lum in 16-bit codes, 256 x the
// 8-bit code) and should end in the pixel format to encode; enc are the
// encoder's options (FFV1 when empty).
func dbClip(t *testing.T, frames int, vf string, enc ...string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	if len(enc) == 0 {
		enc = []string{"-c:v", "ffv1"}
	}
	mkv := filepath.Join(t.TempDir(), "clip.mkv")
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("color=c=black:s=720x480:r=24000/1001:d=%g,format=yuv420p16le", float64(frames)/23.976+1),
		"-vf", vf + ",setsar=8/9,setparams=color_primaries=smpte170m:color_trc=bt709:colorspace=smpte170m:range=tv", "-frames:v", fmt.Sprint(frames)}
	args = append(append(args, enc...), "-color_primaries", "smpte170m", "-color_trc", "bt709", "-colorspace", "smpte170m", "-color_range", "tv", mkv)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return mkv
}

const (
	// dbStairs: an 8-bit dark grey ramp from code 16 (black) to 39 in 24
	// flat steps of 30 pixels across the frame: banding at its plainest.
	dbStairs = "geq=lum='256*(16+floor(24*X/W))':cb=32768:cr=32768,format=yuv420p"
	// dbSky: a smooth dark sky (codes 18-42, a diagonal ramp) made 8-bit;
	// encoded with heavy quantisation it turns into 8x8 blocks and bands.
	dbSky = "geq=lum='256*(18+14*X/W+10*Y/H)':cb=32768:cr=32768,format=yuv420p"
)

// dbDefault is the deband at the config defaults, on.
func dbDefault(c config.Config) config.Config {
	c.Deband = true
	return c
}

// dbRender renders the first frames frames of path 1:1 (720x480, no scaling)
// through RenderAV, the picture render every path starts with, with deband b.
func dbRender(t *testing.T, d *gpu.Device, path string, b gpu.Deband, frames int) [][]float32 {
	t.Helper()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	m := dec.Metadata()
	tex, err := d.NewTexture(m.Width, m.Height, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Close()
	var out [][]float32
	for range frames {
		f, err := dec.Next()
		if err != nil {
			t.Fatal(err)
		}
		err = RenderAV(context.Background(), d, tex, f.AVFrame(), 0, 0, m.Width, m.Height, nil, b)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		px, err := tex.Readback()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, px)
	}
	return out
}

// dbCode is pixel (x, y)'s code value (see the top of the file).
func dbCode(px []float32, w, x, y int) float64 {
	i := 4 * (y*w + x)
	l := .2627*float64(px[i]) + .6780*float64(px[i+1]) + .0593*float64(px[i+2])
	return 219 * math.Pow(max(l, 0), 1/2.4)
}

// dbProfile is the mean code of each column x0..x1-1 over rows y0..y1-1:
// along a horizontal ramp it is the ramp, with noise (grain) averaged out.
func dbProfile(px []float32, w, x0, x1, y0, y1 int) []float64 {
	p := make([]float64, x1-x0)
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			p[x-x0] += dbCode(px, w, x, y)
		}
		p[x-x0] /= float64(y1 - y0)
	}
	return p
}

// dbBanding is the banding left on a ramp profile: the RMS distance (codes)
// from its own moving average over 2 x hw + 1 samples, a smooth ramp being
// its own average. A staircase of flat steps keeps ~step/sqrt(12).
func dbBanding(p []float64, hw int) float64 {
	var sum float64
	n := 0
	for x := hw; x < len(p)-hw; x++ {
		var s float64
		for k := -hw; k <= hw; k++ {
			s += p[x+k]
		}
		sum += math.Pow(p[x]-s/float64(2*hw+1), 2)
		n++
	}
	return math.Sqrt(sum / float64(n))
}

// dbBlocking is the 8x8 blocking of a 1:1 render: the mean |code step|
// across block boundaries less the mean inside blocks, along x and y. Grain
// and noise raise both alike and cancel; 0 = no block edges.
func dbBlocking(px []float32, w, h int) float64 {
	var edge, inner float64
	var ne, ni int
	for y := 16; y < h-16; y++ {
		for x := 16; x < w-16; x++ {
			for _, dv := range [2][3]int{{1, 0, x}, {0, 1, y}} {
				v := math.Abs(dbCode(px, w, x+dv[0], y+dv[1]) - dbCode(px, w, x, y))
				if dv[2]%8 == 7 {
					edge += v
					ne++
				} else {
					inner += v
					ni++
				}
			}
		}
	}
	return edge/float64(ne) - inner/float64(ni)
}

// dbPaths are the picture paths (drawPicture's four branches, and the
// deflicker's routes through them) the deband runs on, at dflW x dflH.
var dbPaths = []struct {
	name string
	set  func(*config.Config)
}{
	{"SD 480 scanlines + glass", func(c *config.Config) { c.TubeLines = 480; c.Diffusion, c.Halation = .05, .025 }},
	{"SD 480 S-video", func(c *config.Config) { c.TubeLines = 480; c.VideoLink, c.TubePrimaries = "svideo", "trinitron" }},
	{"SD 480 scanlines + deflicker", func(c *config.Config) { c.TubeLines = 480; c.Deflicker = 1 }},
	{"plain", func(c *config.Config) { c.Scanlines = false }},
	{"plain tube colour", func(c *config.Config) { c.Scanlines, c.TubePrimaries = false, "p22" }},
	{"plain + deflicker + glass", func(c *config.Config) { c.Scanlines, c.Deflicker = false, 1; c.Diffusion = .05 }},
}

// dbFieldRect is the field's pixel box for fractions (x0, y0, x1, y1) of
// the picture window.
func dbFieldRect(sp pictureSetup, b [4]float64) (x0, y0, x1, y1 int) {
	rc, wn := sp.Rect, sp.Window
	fx := func(f float64) float64 { return float64(wn.Left) + f*float64(wn.Width) }
	fy := func(f float64) float64 { return float64(wn.Top) + f*float64(wn.Height) }
	sx, sy := 1.0, 1.0
	if sp.Scanlines { // window in tube samples x lines
		sx, sy = float64(rc.Width)/float64(sp.NativeWidth()), rc.Pitch
	}
	return rc.Left + int(fx(b[0])*sx), rc.Top + int(fy(b[1])*sy), rc.Left + int(fx(b[2])*sx), rc.Top + int(fy(b[3])*sy)
}

// dbFields draws frames of path through drawPicture with c on every
// picture path's textures and returns frame n's field (nil: every frame).
func dbFields(t *testing.T, d *gpu.Device, path string, frames int, c config.Config) (fields [][]float32, sp pictureSetup) {
	t.Helper()
	deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, func(_ int, s pictureSetup, field func() []float32) {
		fields, sp = append(fields, field()), s
	}, nil)
	return fields, sp
}

// (a) Banding drops a lot on every picture path: the stepped ramp's
// banding (dbBanding of the field's column means over the middle 80 % of
// the picture) falls to at most 45 % of deband off (measured ~25-30 %).
// (c) With deband off the field is bit-identical whatever the other
// deband keys say (off passes no deband to libplacebo: master's render),
// and with it on the field differs. Deflicker on top composes: its rows
// pass the same bar (the stairs don't flicker, so its gain stays 1).
func TestDebandBandingAllPaths(t *testing.T) {
	d := dflDevice(t)
	path := dbClip(t, 3, dbStairs)
	for _, p := range dbPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			off, sp := dbFields(t, d, path, 3, c)
			odd := c
			odd.DebandIterations, odd.DebandThreshold, odd.DebandRadius, odd.DebandGrain = 4, 200, 60, 100
			still, _ := dbFields(t, d, path, 3, odd)
			on, _ := dbFields(t, d, path, 3, dbDefault(c))
			x0, y0, x1, y1 := dbFieldRect(sp, [4]float64{.1, .1, .9, .9})
			hw := max((x1-x0)/30, 4)
			band := func(px []float32) float64 { return dbBanding(dbProfile(px, dflW, x0, x1, y0, y1), hw) }
			changed := 0
			for n := range off {
				for i := range off[n] {
					if still[n][i] != off[n][i] {
						t.Fatalf("frame %d: deband off with other deband keys differs at %d (%g vs %g)", n, i, still[n][i], off[n][i])
					}
					if on[n][i] != off[n][i] {
						changed++
					}
				}
			}
			bOff, bOn := band(off[1]), band(on[1])
			t.Logf("banding %.3f -> %.3f codes (%.0f %%); %d field values changed", bOff, bOn, 100*bOn/bOff, changed)
			if bOff < .15 || changed == 0 {
				t.Fatalf("the clip isn't banded (%.3f) or the deband didn't run (%d)", bOff, changed)
			}
			if bOn > .45*bOff {
				t.Fatalf("banding %.3f -> %.3f: not reduced enough", bOff, bOn)
			}
		})
	}
}

// (a) A blocky dark sky: a smooth dark ramp through heavy compression
// (MPEG-2 intra at qscale 16: 8x8 DCT blocks and fine bands; x264 at CRF
// 40: flat 16-pixel macroblock bands plus coarser steps of about a code
// every few macroblocks). Bars, on the 1:1 render, at the defaults: the
// 8x8 block-edge step (dbBlocking) falls to at most 25 % of off (measured
// ~0), and the banding along the ramp (column means) to at most 55 % for
// MPEG-2 (measured ~46 %). x264's coarse steps are as big as the default
// threshold (mpv's 48) lets through, so there the banding only falls to
// <= 90 % (measured ~81 %); deband_threshold 128 takes it to <= 50 %
// (~37 %; 96 gives ~52 %). These steps sit at the threshold's edge: with
// mpv's exact scale (threshold / 16.384, not / 16) the defaults measure
// 81 % instead of 74 %, and 96 52 % instead of 38 %.
func TestDebandBlockyDarkSky(t *testing.T) {
	d := dflDevice(t)
	def := dbDefault(config.Default())
	strong := def
	strong.DebandThreshold = 128
	for _, tc := range []struct {
		name       string
		enc        []string
		c          config.Config
		bandingBar float64
	}{
		{"MPEG-2 q16", []string{"-c:v", "mpeg2video", "-q:v", "16", "-g", "1"}, def, .55},
		{"x264 crf 40", []string{"-c:v", "libx264", "-crf", "40", "-preset", "medium"}, def, .9},
		{"x264 crf 40, threshold 128", []string{"-c:v", "libx264", "-crf", "40", "-preset", "medium"}, strong, .5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := dbClip(t, 3, dbSky, tc.enc...)
			off, deb := dbRender(t, d, path, gpu.Deband{}, 2)[1], dbRender(t, d, path, debandParams(tc.c), 2)[1]
			bOff, bOn := dbBlocking(off, 720, 480), dbBlocking(deb, 720, 480)
			rOff, rOn := dbBanding(dbProfile(off, 720, 16, 704, 16, 464), 24), dbBanding(dbProfile(deb, 720, 16, 704, 16, 464), 24)
			t.Logf("block edges %.4f -> %.4f codes (%.0f %%); banding %.4f -> %.4f codes (%.0f %%)", bOff, bOn, 100*bOn/bOff, rOff, rOn, 100*rOn/rOff)
			if bOff < .05 {
				t.Fatalf("the clip has no blocks (%.4f)", bOff)
			}
			if bOn > .25*bOff || rOn > tc.bandingBar*rOff {
				t.Fatalf("blocking %.4f -> %.4f, banding %.4f -> %.4f: not reduced enough", bOff, bOn, rOff, rOn)
			}
		})
	}
}

// (b) Detail is kept at the defaults, on the 1:1 render (the paths only
// scale and blur it further): a sharp edge, 1-pixel lines and small text,
// bright and faint (a few codes over a dark ground), and fine film grain
// (std ~1.6 codes on a dark grey). Bars: each feature's contrast within
// 3 % of off: for edges and lines the step or peak height of the column
// means (grain averages out), for text and the film grain the regression
// of on onto off over the region (1 = the same texture; blur lowers it,
// the deband's own grain doesn't correlate; 4 % for the film grain,
// measured ~2.5 %), and the film grain's std within 5 %.
func TestDebandKeepsDetail(t *testing.T) {
	d := dflDevice(t)
	// Left half dark (code 20), right half mid grey (120). Text at y 100;
	// lines at y 300-400; the edge at x 600 (dark 24 -> 200, rows 150-250);
	// a faint edge at x 200 (20 -> 28, rows 150-250).
	vf := "geq=lum='256*if(between(Y,150,250),if(lt(X,360),if(lt(X,200),20,28),if(lt(X,600),120,200)),if(lt(X,360),20,120))':cb=32768:cr=32768,format=yuv420p," +
		"drawtext=text='Small text 0123 abc':fontsize=12:fontcolor=0x303030:x=20:y=100," +
		"drawtext=text='Small text 0123 abc':fontsize=12:fontcolor=white:x=380:y=100," +
		"drawbox=x=60:y=300:w=1:h=100:color=0x2a2a2a:t=fill,drawbox=x=70:y=300:w=1:h=100:color=0x262626:t=fill," +
		"drawbox=x=460:y=300:w=1:h=100:color=0xffffff:t=fill,drawbox=x=470:y=300:w=1:h=100:color=0x101010:t=fill"
	path := dbClip(t, 3, vf)
	grainPath := dbClip(t, 3, "geq=lum='256*30':cb=32768:cr=32768,format=yuv420p,noise=c0s=6:c0f=u")
	on := debandParams(dbDefault(config.Default()))
	off, deb := dbRender(t, d, path, gpu.Deband{}, 2)[1], dbRender(t, d, path, on, 2)[1]
	const w = 720
	worst := 0.0
	check := func(name string, offV, onV, bar float64) {
		r := onV/offV - 1
		t.Logf("%-28s off %8.3f on %8.3f (%+.2f %%)", name, offV, onV, 100*r)
		worst = max(worst, math.Abs(r))
		if math.Abs(r) > bar {
			t.Errorf("%s: %.3f -> %.3f, more than %.0f %% off", name, offV, onV, 100*bar)
		}
	}
	// Edges: the column means' step across the edge (3 columns each side).
	edge := func(px []float32, x, y0, y1 int) float64 {
		p := dbProfile(px, w, x-4, x+4, y0, y1)
		return p[7] - p[0]
	}
	check("sharp edge 24 -> 200", edge(off, 600, 160, 240), edge(deb, 600, 160, 240), .03)
	check("faint edge 20 -> 28", edge(off, 200, 160, 240), edge(deb, 200, 160, 240), .03)
	// Lines: the column means' peak over the ground beside them.
	line := func(px []float32, x int) float64 {
		p := dbProfile(px, w, x-3, x+4, 310, 390)
		return p[3] - (p[0]+p[6])/2
	}
	check("1 px line, bright", line(off, 460), line(deb, 460), .03)
	check("1 px line, black on grey", line(off, 470), line(deb, 470), .03)
	check("1 px line, faint (+22)", line(off, 60), line(deb, 60), .03)
	check("1 px line, faint (+18)", line(off, 70), line(deb, 70), .03)
	// Texture: regression of on onto off (around off's mean) over a region.
	slope := func(a, b []float32, x0, x1, y0, y1 int) float64 {
		var ma, mb float64
		n := float64((x1 - x0) * (y1 - y0))
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				ma += dbCode(a, w, x, y) / n
				mb += dbCode(b, w, x, y) / n
			}
		}
		var sab, saa float64
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				da, db := dbCode(a, w, x, y)-ma, dbCode(b, w, x, y)-mb
				sab += da * db
				saa += da * da
			}
		}
		return sab / saa
	}
	check("small text, dim on dark", 1, slope(off, deb, 16, 340, 94, 120), .03)
	check("small text, white on grey", 1, slope(off, deb, 376, 704, 94, 120), .03)
	gOff, gOn := dbRender(t, d, grainPath, gpu.Deband{}, 2)[1], dbRender(t, d, grainPath, on, 2)[1]
	check("film grain texture", 1, slope(gOff, gOn, 16, 704, 16, 464), .04)
	std := func(px []float32) float64 {
		var s, s2, n float64
		for y := 16; y < 464; y++ {
			for x := 16; x < 704; x++ {
				v := dbCode(px, w, x, y)
				s, s2, n = s+v, s2+v*v, n+1
			}
		}
		return math.Sqrt(s2/n - (s/n)*(s/n))
	}
	check("film grain std", std(gOff), std(gOn), .05)
	if gs := std(gOff); gs < 1 {
		t.Fatalf("film grain std %.2f codes: the case isn't tested", gs)
	}
	// Logged, no bar: grain finer than the threshold (std ~0.6 codes: in
	// an 8-bit file that is mostly 1-code dither) is what the deband
	// smooths, as mpv's does.
	faint := dbClip(t, 3, "geq=lum='256*30':cb=32768:cr=32768,format=yuv420p,noise=c0s=2:c0f=u")
	fOff, fOn := dbRender(t, d, faint, gpu.Deband{}, 2)[1], dbRender(t, d, faint, on, 2)[1]
	t.Logf("faint grain (std %.2f codes): kept %.0f %% (regression), std %.2f codes with the deband's own grain", std(fOff), 100*slope(fOff, fOn, 16, 704, 16, 464), std(fOn))
	t.Logf("worst feature change %.2f %%", 100*worst)
}

// Subtitles are drawn after the deband and never debanded: two opaque
// boxes one code apart (a step the deband would smooth in the picture)
// side by side over the stepped ramp keep their exact values on every
// picture path, inside and across their shared edge.
func TestDebandLeavesSubtitles(t *testing.T) {
	d := dflDevice(t)
	path := dbClip(t, 3, dbStairs)
	box := [2][4]float64{{.2, .55, .5, .85}, {.5, .55, .8, .85}}
	grey := [2]float32{.08, .08 + 1.0/219}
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
	for _, p := range dbPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			var off, on [][]float32
			var sp pictureSetup
			grab := func(m *[][]float32) func(int, pictureSetup, func() []float32) {
				return func(_ int, s pictureSetup, field func() []float32) { *m, sp = append(*m, field()), s }
			}
			deflickerRunClip(t, d, path, 3, c, dflW, dflH, subs, grab(&off), nil)
			deflickerRunClip(t, d, path, 3, dbDefault(c), dflW, dflH, subs, grab(&on), nil)
			// The boxes' inner parts, and a band across their shared edge.
			x0, y0, x1, y1 := dbFieldRect(sp, [4]float64{.25, .62, .75, .78})
			worst := 0.0
			for n := range off {
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						i := 4 * (y*dflW + x)
						for ch := range 3 {
							worst = max(worst, math.Abs(float64(on[n][i+ch]-off[n][i+ch])))
						}
					}
				}
			}
			step := dbCode(off[1], dflW, (x0+x1)/2+8, (y0+y1)/2) - dbCode(off[1], dflW, (x0+x1)/2-8, (y0+y1)/2)
			t.Logf("subtitle boxes: |on - off| <= %.3g; their 1-code step reads %.3f codes", worst, step)
			if worst > 1e-6 {
				t.Fatalf("the deband changed the subtitles by %g", worst)
			}
		})
	}
}

// (e) The 0.95 x peak ceiling holds with the deband's grain at its
// maximum (deband_grain 128): libplacebo's grain can lift video white a
// little in the field (logged), but the beam saturates a field value at its
// slot and the halation reads a clipped field, so the refresh output (the
// same uniforms as the player, the slot at the ceiling) stays at or under
// 0.95 x peak and no higher than with the deband off, on a clip that is
// mostly video white, near-white and saturated colour.
func TestDebandKeepsCeiling(t *testing.T) {
	d := dflDevice(t)
	// Linear light: white (left third), a near-white ramp (top right), red
	// and blue (bottom right); in 8-bit 4:2:0 and in 10-bit 4:4:4.
	r, g, b := "if(lt(X,W/3),1,if(lt(Y,H/2),0.92+0.08*X/W,if(lt(X,2*W/3),1,0)))", "if(lt(X,W/3),1,if(lt(Y,H/2),0.92+0.08*X/W,0))", "if(lt(X,W/3),1,if(lt(Y,H/2),0.92+0.08*X/W,if(lt(X,2*W/3),0,1)))"
	ch := func(e string) string { return fmt.Sprintf("255*pow(clip(%s,0,1),1/2.4)", e) }
	clips := []struct{ name, path string }{
		{"8-bit", dbClip(t, 3, fmt.Sprintf("format=gbrp,geq=r='%s':g='%s':b='%s',scale=out_color_matrix=bt601:out_range=tv,format=yuv420p", ch(r), ch(g), ch(b)))},
		{"10-bit", dflClipRGB(t, 3, r, g, b)},
	}
	const w, h = dflW, dflH
	for _, p := range dbPaths {
		for _, clip := range clips {
			path := clip.path
			t.Run(p.name+" "+clip.name, func(t *testing.T) {
				c := dflConfig(p.set)
				c.WhiteNits, c.BlackLift = 1e4, .2 // the slot is at the ceiling
				if c.Halation == 0 {
					c.Halation = .025
				}
				loud := dbDefault(c)
				loud.DebandGrain = 128
				outMax := func(c config.Config) (field, nits float64) {
					slots, v, done := dbSlots(t, d, path, c, w, h)
					defer done()
					for _, sl := range slots {
						px, err := sl.texture.Readback()
						if err != nil {
							t.Fatal(err)
						}
						for _, x := range px {
							field = max(field, float64(x))
						}
					}
					out, err := d.NewTexture(w, h, 16)
					if err != nil {
						t.Fatal(err)
					}
					defer out.Close()
					halos := [3]*gpu.Texture{slots[0].halo, slots[1].halo, slots[2].halo}
					b, err := budget.Compute(budget.Request{WhiteNits: c.WhiteNits, PeakNits: c.PeakNits, Gain: c.Gain, MaskTransmission: v.MaskTransmission, ScanlineTransmission: v.ScanTransmission, WhiteLuminance: v.White,
						SteadyNits: c.BlackLift, SteadyFraction: c.Halation, HaloStrobe: c.HalationStrobe, HaloMask: c.HalationMask})
					if err != nil {
						t.Fatal(err)
					}
					sp := v.Setup
					rp := gpu.RefreshParameters{Gain: float32(c.Gain), Beam: true, FPH: 4, Mask: true, MaskSize: float32(c.MaskSize), MaskStrength: float32(c.MaskStrength), MaskCut: float32(c.EffectiveMaskCut()),
						MaskType: v.MaskType, MaskStripe: v.MaskStripe, MaskCell: v.MaskCell, SlotNits: float32(b.SlotNits), PeakNits: float32(c.PeakNits), ReferenceNits: float32(c.ReferenceNits), AbsolutePQ: true,
						Encode: true, Dither: true, PhosphorDecay: float32(c.PhosphorDecay), BlackLift: float32(c.BlackLift), Picture: sp.PictureFrame(),
						HaloNits: float32(b.ReserveNits), HaloShape: float32(c.HalationShape), HaloPeakNits: float32(b.HaloPeakNits), HaloMask: float32(c.HalationMask),
						Halos: halos, DamperRows: v.DamperRows, DamperStrength: float32(c.DamperStrength)}
					for i, phase := range []float32{0, .25, .5, .75} {
						rp.Phase, rp.TemporalSeed = phase, uint32(7+i)
						if err := d.Refresh(out, slots[i%3].texture, slots[(i+2)%3].texture, slots[(i+1)%3].texture, rp); err != nil {
							t.Fatal(err)
						}
						d.Finish()
						px, err := out.Readback()
						if err != nil {
							t.Fatal(err)
						}
						code := float32(0) // PQ codes: decode only the largest
						for j := 0; j < len(px); j += 4 {
							code = max(code, px[j], px[j+1], px[j+2])
						}
						nits = max(nits, budget.PQDecode(float64(code)))
					}
					return field, nits
				}
				fOff, nOff := outMax(c)
				fOn, nOn := outMax(loud)
				ceiling := budget.Headroom * c.PeakNits
				t.Logf("field max %.4f -> %.4f with grain 128; output max %.2f -> %.2f nits (ceiling %.0f)", fOff, fOn, nOff, nOn, ceiling)
				if nOn > ceiling || nOff > ceiling {
					t.Fatalf("output %.3f / %.3f nits over the %.0f nit ceiling", nOff, nOn, ceiling)
				}
				if nOn > nOff*(1+2e-3) {
					t.Fatalf("the grain raised the output max %.3f -> %.3f nits", nOff, nOn)
				}
			})
		}
	}
}

// dbSlots draws the first three frames of path through drawPicture with c
// into three slots (field and halo), as the picture worker does.
func dbSlots(t *testing.T, d *gpu.Device, path string, c config.Config, w, h int) (slots [3]*pictureSlot, v variantPlan, done func()) {
	t.Helper()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	if v, err = planVariant(c, dec.Metadata(), w, h); err != nil {
		t.Fatal(err)
	}
	sp := v.Setup
	tex, err := NewTextures(d, []pictureSetup{sp}, w, h)
	var all []*gpu.Texture
	done = func() {
		d.Finish()
		tex.Close()
		for _, x := range all {
			x.Close()
		}
	}
	if err != nil {
		done()
		t.Fatal(err)
	}
	alloc := func(tw, th int) *gpu.Texture {
		x, err := d.NewTexture(tw, th, 16)
		if err != nil {
			done()
			t.Fatal(err)
		}
		all = append(all, x)
		return x
	}
	for i := range slots {
		slots[i] = &pictureSlot{texture: alloc(w, h), halo: alloc((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample)}
		f, err := dec.Next()
		if err != nil {
			done()
			t.Fatal(err)
		}
		tex.Looks.FrameAt(f.Metadata().Timestamp)
		err = drawPicture(context.Background(), d, slots[i], tex.Looks, sp, 0, tex.Natives[0], tex.BlurFor(sp, tex.Natives[0]), f.AVFrame(), nil, nil)
		d.Finish()
		f.Close()
		if err != nil {
			done()
			t.Fatal(err)
		}
	}
	return slots, v, done
}

// The grain (and the deband's own random sampling) is drawn per render
// call, i.e. per source frame: the same frame drawn twice differs, frames
// never re-rendered (the refreshes in between: four per 24p frame at 96 Hz)
// don't change. Grain is small: at the default 32 the field moves by well
// under a code. Also an HDR10 (PQ) source: libplacebo scales its grain down
// itself, so the picture's light moves by < 1 %.
func TestDebandGrainPerSourceFrame(t *testing.T) {
	pq := phase0Clip(t, "m10_pq_nearblack.mkv")
	d := dflDevice(t)
	path := dbClip(t, 2, dbSky)
	on := debandParams(dbDefault(config.Default()))
	a, b := dbRender(t, d, path, on, 1)[0], dbRender(t, d, path, on, 1)[0]
	off := dbRender(t, d, path, gpu.Deband{}, 1)[0]
	moved, grain := 0.0, 0.0
	for y := 16; y < 464; y++ {
		for x := 16; x < 704; x++ {
			moved = max(moved, math.Abs(dbCode(a, 720, x, y)-dbCode(b, 720, x, y)))
			grain = max(grain, math.Abs(dbCode(a, 720, x, y)-dbCode(off, 720, x, y)))
		}
	}
	t.Logf("same frame rendered twice: up to %.3f codes apart; on vs off up to %.3f codes", moved, grain)
	if moved == 0 {
		t.Fatal("the grain didn't change between renders: per-source-frame claim untested")
	}
	if grain > 2 {
		t.Fatalf("the deband moved a pixel by %.2f codes at the defaults", grain)
	}
	hdrOff, hdrOn := dbRender(t, d, pq, gpu.Deband{}, 1)[0], dbRender(t, d, pq, on, 1)[0]
	var sOff, sOn float64
	for i := 0; i < len(hdrOff); i += 4 {
		sOff += .2627*float64(hdrOff[i]) + .6780*float64(hdrOff[i+1]) + .0593*float64(hdrOff[i+2])
		sOn += .2627*float64(hdrOn[i]) + .6780*float64(hdrOn[i+1]) + .0593*float64(hdrOn[i+2])
	}
	t.Logf("HDR10 near-black source: mean light on/off - 1 = %+.3g", sOn/sOff-1)
	if math.Abs(sOn/sOff-1) > .01 {
		t.Fatalf("the deband moved an HDR source's light by %.2g", sOn/sOff-1)
	}
}

// Deband and deflicker together on the film-scan flicker clip: the
// deflicker still removes the flicker (the field's frame-to-frame mean
// steps over the first hold stay as small as with the deband off) and its
// gains match deband off within 0.2 %: the deband changes the picture's
// mean light by much less than the flicker.
func TestDebandWithDeflicker(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testenv.SkipNumericRace(t)
	path := mediatest.Flicker(t)
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, p := range dbPaths[:4] {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			c.Deflicker = 1
			meansOff, gainsOff, _ := deflickerRun(t, d, path, c, dflW, dflH)
			meansOn, gainsOn, _ := deflickerRun(t, d, path, dbDefault(c), dflW, dflH)
			stepOff, stepOn, gain := 0.0, 0.0, 0.0
			for n := 8; n < mediatest.FlickerFadeStart; n++ {
				stepOff, stepOn = max(stepOff, dflStep(meansOff, n)), max(stepOn, dflStep(meansOn, n))
			}
			for n := range gainsOn {
				gain = max(gain, math.Abs(gainsOn[n]/gainsOff[n]-1))
			}
			t.Logf("first hold: worst frame-to-frame step %.4f (deband off) / %.4f (on); gains differ by <= %.3g", stepOff, stepOn, gain)
			if stepOn > max(2*stepOff, .002) || gain > 2e-3 {
				t.Fatalf("deband broke the deflicker: step %.4f vs %.4f, gains %.3g", stepOn, stepOff, gain)
			}
		})
	}
}

// The plan carries the deband in libplacebo's units, converted exactly as
// mpv's vo_gpu_next does (threshold / 16.384, grain / 8.192: mpv's 48 and
// 32 are libplacebo's 2.93 and 3.91, not 3 and 4; a review caught /16 and
// /8 here), zero when off, and switching it (or its settings) never
// changes the texture layout: it lives in the render call, so a live look
// switch only swaps the setup.
func TestDebandPlanAndLayout(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, 480
	meta := media.Metadata{Width: 1440, Height: 1080, FrameRate: media.Rate{Num: 24000, Den: 1001}, SAR: media.Rate{Num: 1, Den: 1}, Color: media.Color{Primaries: "bt709"}}
	plan := func(c config.Config) pictureSetup {
		v, err := planVariant(c, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		return v.Setup
	}
	off := plan(c)
	on := plan(dbDefault(c))
	strong := dbDefault(c)
	strong.DebandIterations, strong.DebandThreshold, strong.DebandRadius, strong.DebandGrain = 4, 96, 24, 0
	// mpv: pars->deband_params.threshold = threshold / 16.384; grain / 8.192.
	if gpu.Deband(off.Deband) != (gpu.Deband{}) || gpu.Deband(on.Deband) != (gpu.Deband{Iterations: 2, Threshold: 2.9296875, Radius: 16, Grain: 3.90625}) || gpu.Deband(plan(strong).Deband) != (gpu.Deband{Iterations: 4, Threshold: 5.859375, Radius: 24}) {
		t.Fatalf("setups %+v %+v %+v", off.Deband, on.Deband, plan(strong).Deband)
	}
	plain := c
	plain.Scanlines = false
	if plan(dbDefault(plain)).Deband != on.Deband {
		t.Fatal("the plain path plans another deband")
	}
	if textureLayoutChanged([]pictureSetup{off}, []pictureSetup{on}) || textureLayoutChanged([]pictureSetup{on}, []pictureSetup{plan(strong)}) {
		t.Fatal("the deband must not change the texture layout")
	}
}
