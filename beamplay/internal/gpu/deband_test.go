package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// BeginAVFrameDeband: off (Iterations 0, whatever the other fields) renders
// exactly what RenderAVFrame does (master's render: no deband params reach
// libplacebo), on changes the picture, and invalid parameters are refused
// before anything is mapped.
func TestDebandOffIsTheRenderAndOnChangesIt(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	dec, err := media.Open(mediatest.Flicker(t))
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestDecoder(d, dec)
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Close()
	m := dec.Metadata()
	render := func(b Deband) []float32 {
		tex := texture(t, d, m.Width, m.Height, 16)
		lease, err := d.BeginAVFrameDeband(tex, frame.AVFrame(), 0, 0, m.Width, m.Height, nil, b)
		if err != nil {
			t.Fatal(err)
		}
		for {
			done, err := lease.Poll()
			if err != nil {
				t.Fatal(err)
			}
			if done {
				break
			}
			if err := d.IdleMark(); err != nil {
				t.Fatal(err)
			}
			if _, err := d.IdleWait(5 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
		}
		px, err := tex.Readback()
		if err != nil {
			t.Fatal(err)
		}
		return px
	}
	ref := texture(t, d, m.Width, m.Height, 16)
	if err := d.RenderAVFrame(ref, frame.AVFrame(), 0, 0, m.Width, m.Height); err != nil {
		t.Fatal(err)
	}
	want, err := ref.Readback()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []Deband{{}, {Iterations: 0, Threshold: 9, Radius: 40, Grain: 12}} {
		got := render(b)
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("deband off %+v differs from RenderAVFrame at %d: %g vs %g", b, i, got[i], want[i])
			}
		}
	}
	on := render(Deband{Iterations: 2, Threshold: 3, Radius: 16, Grain: 4})
	changed := 0
	for i := range want {
		if on[i] != want[i] {
			changed++
		}
	}
	t.Logf("deband on changed %d of %d values", changed, len(want))
	if changed == 0 {
		t.Fatal("deband on changed nothing")
	}
	tex := texture(t, d, m.Width, m.Height, 16)
	for _, b := range []Deband{{Iterations: 17, Threshold: 3, Radius: 16}, {Iterations: 1, Threshold: -1, Radius: 16}, {Iterations: 1, Threshold: 3, Radius: .5},
		{Iterations: 1, Threshold: 3, Radius: 16, Grain: -1}, {Iterations: 1, Threshold: float32(math.NaN()), Radius: 16}} {
		if _, err := d.BeginAVFrameDeband(tex, frame.AVFrame(), 0, 0, m.Width, m.Height, nil, b); err == nil {
			t.Fatalf("%+v accepted", b)
		}
	}
	if d.Diagnostics().PendingFrame {
		t.Fatal("a refused deband left a frame mapped")
	}
	runtime.KeepAlive(frame)
}

// debandClip writes a frames-long w x h FFV1 clip of ffmpeg filter vf (on a
// black pix_fmt picture; vf ends in the encoded format) with the given
// colour tags (primaries, trc, matrix, range).
func debandClip(t *testing.T, w, h, frames int, pixFmt, vf string, tags [4]string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mkv := filepath.Join(t.TempDir(), fmt.Sprintf("deband-%dx%d.mkv", w, h))
	matrix := tags[2]
	if matrix == "gbr" { // setparams' name; the encoder option calls it rgb
		matrix = "rgb"
	}
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("color=c=black:s=%dx%d:r=24000/1001:d=2,format=%s", w, h, pixFmt),
		"-vf", vf + fmt.Sprintf(",setparams=color_primaries=%s:color_trc=%s:colorspace=%s:range=%s", tags[0], tags[1], tags[2], tags[3]),
		"-frames:v", fmt.Sprint(frames), "-c:v", "ffv1", "-color_primaries", tags[0], "-color_trc", tags[1], "-colorspace", matrix, "-color_range", tags[3], mkv}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return mkv
}

var (
	debandSDR = [4]string{"bt709", "bt709", "bt709", "tv"}
	debandPQ  = [4]string{"bt2020", "smpte2084", "bt2020nc", "tv"}
)

// debandMastered is the SDR ramp with a mastering display of 100 nits.
func debandMastered(t *testing.T, w, h int) string {
	t.Helper()
	testenv.RequireEncoder(t, "libx264")
	path := filepath.Join(t.TempDir(), "mastered.mkv")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", fmt.Sprintf("color=black:s=%dx%d:r=1", w, h),
		"-vf", "geq=lum='16+24*X/W+3*sin(Y/7)':cb='128+6*sin(X/40)':cr='128+4*cos(Y/30)',format=yuv420p", "-frames:v", "1",
		"-c:v", "libx264", "-qp", "0", "-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709", "-color_range", "tv",
		"-x264-params", "mastering-display=G(15000,30000)B(7500,3000)R(32000,16500)WP(15635,16450)L(1000000,1000)", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return path
}

// debandFrame opens path and decodes its first frame (closed at cleanup).
func debandFrame(t *testing.T, d *Device, path string) (*media.Frame, media.Metadata) {
	t.Helper()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDecoder(d, dec) })
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f, dec.Metadata()
}

// debandDraw renders frame into tex (its full size) with deband b, waits
// for it and reads it back.
func debandDraw(t *testing.T, d *Device, tex *Texture, frame *media.Frame, b Deband) []float32 {
	t.Helper()
	debandWait(t, d, tex, frame, b)
	px, err := tex.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return px
}

// debandWait renders frame into tex with deband b and waits for it.
func debandWait(t *testing.T, d *Device, tex *Texture, frame *media.Frame, b Deband) {
	t.Helper()
	lease, err := d.BeginAVFrameDeband(tex, frame.AVFrame(), 0, 0, tex.Width, tex.Height, nil, b)
	if err != nil {
		t.Fatal(err)
	}
	for {
		done, err := lease.Poll()
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		if err := d.IdleMark(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.IdleWait(5 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	runtime.KeepAlive(frame)
}

// The deband is libplacebo's own, only cut into row tiles: on fresh devices
// (so the renders share libplacebo's per-frame prng seed) libplacebo's
// built-in single-dispatch deband, the hook in one tile and the hook in
// many odd-sized tiles render the same picture for 8-bit SDR and 10-bit PQ
// 4:2:0 (1:1 and scaled), 4:4:4 and planar RGB sources, with grain on.
// "Same": within 0.25 of an 8-bit code (the debanded plane is kept in fp16,
// as libplacebo's own FBOs are, where libplacebo's path sometimes samples
// it straight into the next pass: 4:4:4 chroma, up to ~0.3 codes) except where
// a sample position one float ulp apart picks the neighbouring texel: at
// most 10^-4 of the values between tiles and one tile, 10^-3 against
// libplacebo's path (4:4:4 chroma sampled inline: ~0.07 %). So the tiles
// add no seams, the grain does not repeat per tile (its seed is
// the absolute pixel: a review-fix regression, see bp_deband_hook) and the
// hook keeps libplacebo's grain scale and grain neutral exactly.
func TestDebandTilesAreLibplacebosDeband(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	const w, h = 720, 480
	for _, src := range []struct {
		name  string
		path  string
		sizes [][2]int
	}{
		{"8-bit SDR", debandClip(t, w, h, 1, "yuv420p", "geq=lum='16+24*X/W+3*sin(Y/7)':cb='128+6*sin(X/40)':cr='128+4*cos(Y/30)',format=yuv420p", debandSDR), [][2]int{{w, h}, {1440, 960}}},
		// A mastering peak on an SDR file must not change the grain: libplacebo
		// scales grain by the peak for HDR only.
		{"8-bit SDR, 100-nit mastering peak", debandMastered(t, w, h), [][2]int{{w, h}}},
		{"10-bit PQ", debandClip(t, w, h, 1, "yuv420p10le", "geq=lum='64+96*X/W+12*sin(Y/7)':cb='512+24*sin(X/40)':cr='512+16*cos(Y/30)',format=yuv420p10le", debandPQ), [][2]int{{w, h}, {1440, 960}}},
		{"8-bit 4:4:4", debandClip(t, w, h, 1, "yuv444p", "geq=lum='16+24*X/W+3*sin(Y/7)':cb='128+6*sin(X/40)':cr='128+4*cos(Y/30)',format=yuv444p", debandSDR), [][2]int{{w, h}}},
		{"8-bit planar RGB", debandClip(t, w, h, 1, "gbrp", "geq=r='20+30*X/W':g='18+24*X/W+3*sin(Y/7)':b='24+20*Y/H',format=gbrp", [4]string{"bt709", "bt709", "gbr", "pc"}), [][2]int{{w, h}}},
	} {
		for _, size := range src.sizes {
			b := Deband{Iterations: 2, Threshold: 2.9296875, Radius: 16, Grain: 3.90625}
			render := func(tilePx int, native bool) ([]float32, int) {
				d := device(t)
				frame, _ := debandFrame(t, d, src.path)
				d.debandProbe(tilePx, false, native)
				b := b
				if tilePx < 0 {
					b = Deband{}
				}
				px := debandDraw(t, d, texture(t, d, size[0], size[1], 16), frame, b)
				if f := d.DebandFailed(); f != "" {
					t.Fatalf("deband failed: %s", f)
				}
				tiles, _, _ := d.debandProbeResult()
				return px, tiles
			}
			off, _ := render(-1, false)
			native, _ := render(0, true)
			one, n1 := render(1<<30, false)
			tiled, nt := render(w*37, false) // 37-row luma tiles, 74-row chroma
			if n1 < 1 || nt <= n1 {
				t.Fatalf("tiles: one %d, tiled %d", n1, nt)
			}
			// apart counts values more than 0.25 of an 8-bit code apart
			// (on a 2.4 gamma): fp16 keeps chroma near grey to ~0.12.
			code := func(v float32) float64 { return 255 * math.Pow(max(float64(v), 0), 1/2.4) }
			apart := func(a, b []float32) (int, float64) {
				n, worst := 0, 0.0
				for i := range a {
					d := math.Abs(code(a[i]) - code(b[i]))
					worst = max(worst, d)
					if d > .25 {
						n++
					}
				}
				return n, worst
			}
			moved, _ := apart(off, native)
			for _, c := range []struct {
				name string
				a, b []float32
				bar  float64 // fraction of values allowed apart
			}{{"one tile vs libplacebo", one, native, 1e-3}, {fmt.Sprintf("%d tiles vs one", nt), tiled, one, 1e-4}} {
				n, worst := apart(c.a, c.b)
				t.Logf("%s %dx%d: %s: %d of %d values apart, worst %.2f codes (the deband itself moves %d)", src.name, size[0], size[1], c.name, n, len(native), worst, moved)
				if float64(n) > c.bar*float64(len(native)) {
					t.Errorf("%s %dx%d: %s: %d values apart", src.name, size[0], size[1], c.name, n)
				}
			}
			if moved*10 < len(native) {
				t.Fatalf("%s: the deband moved only %d values", src.name, moved)
			}
		}
	}
}

// debandSettings are the deband settings the cost test times (libplacebo
// units; mpv's defaults are 2.93 and 3.91, the validated maxima mpv 256 and
// 128 = 15.6).
var debandSettings = []struct {
	name string
	b    Deband
}{
	{"1 pass", Deband{Iterations: 1, Threshold: 2.9296875, Radius: 16, Grain: 3.90625}},
	{"defaults (2 passes, r16)", Deband{Iterations: 2, Threshold: 2.9296875, Radius: 16, Grain: 3.90625}},
	{"4 passes, r16", Deband{Iterations: 4, Threshold: 2.9296875, Radius: 16, Grain: 3.90625}},
	{"2 passes, r64", Deband{Iterations: 2, Threshold: 2.9296875, Radius: 64, Grain: 3.90625}},
	{"max (4 passes, r64, thr 256, grain 128)", Deband{Iterations: 4, Threshold: 15.625, Radius: 64, Grain: 15.625}},
}

// (d) The deband's cost per source frame, at 4K, for UHD 10-bit PQ, UHD
// 8-bit grey (luma only) and 1080p 8-bit sources at every setting shape
// the UI allows, and the bound that matters for the single GFX ring: each
// deband submission (one tile, finished alone, its GPU time from timestamp
// queries) stays under 0.4 ms at all of them. "untiled" below is our same
// hook with one tile per plane, not libplacebo's built-in renderer path
// (a review measured +6.9 ms per UHD frame at the maxima for that path).
// The GPU is shared (the desktop composites on it), so each
// figure is the best of 5 renders. Nothing here runs per refresh.
func TestDebandTileCost(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	d := device(t)
	target := texture(t, d, 3840, 2160, 16)
	for _, src := range []struct {
		name string
		path string
	}{
		{"UHD 10-bit 4:2:0 PQ", debandClip(t, 3840, 2160, 1, "yuv420p10le", "geq=lum='64+300*X/W+40*Y/H':cb='512+20*sin(X/90)':cr='512+16*cos(Y/70)',format=yuv420p10le", debandPQ)},
		{"UHD 8-bit grey", debandClip(t, 3840, 2160, 1, "gray", "geq=lum='16+40*X/W+10*Y/H',format=gray", [4]string{"bt709", "bt709", "bt709", "tv"})},
		{"1080p 8-bit 4:2:0", debandClip(t, 1920, 1080, 1, "yuv420p", "geq=lum='16+40*X/W+10*Y/H':cb=128:cr=128,format=yuv420p", debandSDR)},
	} {
		frame, _ := debandFrame(t, d, src.path)
		// whole is the best render + finish wall time; tile the best
		// worst-tile GPU time, total the deband's own GPU time.
		run := func(b Deband, tilePx int, probe bool) (whole, tile, total time.Duration, tiles int) {
			whole, tile, total = time.Hour, time.Hour, time.Hour
			for range 5 {
				d.debandProbe(tilePx, probe, false)
				start := time.Now()
				debandWait(t, d, target, frame, b)
				el := time.Since(start)
				n, mx, tot := d.debandProbeResult()
				whole, tile, total, tiles = min(whole, el), min(tile, mx), min(total, tot), n
			}
			if f := d.DebandFailed(); f != "" {
				t.Fatalf("deband failed: %s", f)
			}
			return
		}
		off, _, _, _ := run(Deband{}, 0, false)
		t.Logf("%s -> 4K: the render alone %.3f ms (wall)", src.name, ms(off))
		for _, s := range debandSettings {
			_, untiled, _, planes := run(s.b, 1<<30, true)
			_, tile, total, tiles := run(s.b, 0, true)
			t.Logf("  %-40s +%.3f ms GPU per source frame in %d tiles, worst tile %.3f ms (untiled: worst plane %.3f ms, %d planes)",
				s.name, ms(total), tiles, ms(tile), ms(untiled), planes)
			if tile > 400*time.Microsecond {
				if testenv.CostBoundsEnforced() {
					t.Errorf("%s, %s: a deband tile took %.3f ms (bound 0.4)", src.name, s.name, ms(tile))
				} else {
					t.Logf("  over the 0.4 ms tile bound (%.3f ms); not enforced without BEAMPLAY_COST_BOUNDS=1, the GPU may be busy", ms(tile))
				}
			}
		}
	}
	d.debandProbe(0, false, false)
}

func ms(d time.Duration) float64 { return float64(d) / 1e6 }

// A render with no visible destination runs no plane hooks. It must not
// latch a deband failure: the next visible picture should still be debanded
// without a look change or reset. Default, partial and flipped crops do draw.
func TestDebandEmptyCropDoesNotDisableLaterFrames(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	path := debandClip(t, 64, 48, 1, "yuv420p", "geq=lum='16+24*X/W+3*sin(Y/7)':cb=128:cr=128,format=yuv420p", debandSDR)
	frame, _ := debandFrame(t, d, path)
	tex := texture(t, d, 64, 48, 16)
	b := Deband{Iterations: 2, Threshold: 2.9296875, Radius: 16, Grain: 0}
	off := debandDraw(t, d, tex, frame, Deband{})
	for _, c := range []struct {
		name                     string
		left, top, width, height int
		visible                  bool
	}{
		{"empty crop", 4, 4, 0, 0, false},
		{"past right", 64, 0, 64, 48, false},
		{"past left", -64, 0, 64, 48, false},
		{"past bottom", 0, 48, 64, 48, false},
		{"past top", 0, -48, 64, 48, false},
		{"default crop", 0, 0, 0, 0, true},
		{"partial crop", -32, 0, 64, 48, true},
		{"flipped crop", 64, 48, -64, -48, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d.debandProbe(0, false, false)
			lease, err := d.BeginAVFrameDeband(tex, frame.AVFrame(), c.left, c.top, c.width, c.height, nil, b)
			if err != nil {
				t.Fatal(err)
			}
			for {
				done, err := lease.Poll()
				if err != nil {
					t.Fatal(err)
				}
				if done {
					break
				}
				if err := d.IdleMark(); err != nil {
					t.Fatal(err)
				}
				if _, err := d.IdleWait(5 * time.Millisecond); err != nil {
					t.Fatal(err)
				}
			}
			if f := d.DebandFailed(); f != "" {
				t.Fatalf("crop latched a deband failure: %s", f)
			}
			if tiles, _, _ := d.debandProbeResult(); (tiles > 0) != c.visible {
				t.Fatalf("crop ran %d tiles, visible=%t", tiles, c.visible)
			}
			d.debandProbe(0, false, false)
			on := debandDraw(t, d, tex, frame, b)
			if tiles, _, _ := d.debandProbeResult(); tiles == 0 || d.DebandFailed() != "" {
				t.Fatalf("later visible frame: %d tiles, failure %q", tiles, d.DebandFailed())
			}
			changed := false
			for i := range off {
				changed = changed || on[i] != off[i]
			}
			if !changed {
				t.Fatal("later visible frame was not debanded")
			}
		})
	}
}

// A deband that cannot run is reported, not silent, and costs nothing per
// frame: the picture comes out as with the deband off, DebandFailed says
// why, later renders skip the deband (no tiles) and keep reporting it, and
// ResetDeband (which the player calls when a look is applied) brings it
// back. Covers both ways it fails: its own dispatch ("shader") and
// libplacebo not handing it a plane at all ("skipped", e.g. no 4-component
// FBO format). Before the review fix libplacebo's own deband turned itself
// off for good on one failure, unseen.
func TestDebandFailureReported(t *testing.T) {
	d := device(t)
	path := debandClip(t, 720, 480, 1, "yuv420p", "geq=lum='16+24*X/W+3*sin(Y/7)':cb=128:cr=128,format=yuv420p", debandSDR)
	frame, _ := debandFrame(t, d, path)
	tex := texture(t, d, 720, 480, 16)
	b := Deband{Iterations: 2, Threshold: 2.9296875, Radius: 16, Grain: 0}
	off := debandDraw(t, d, tex, frame, Deband{})
	on := debandDraw(t, d, tex, frame, b)
	same := func(a, b []float32) bool {
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	if same(on, off) || d.DebandFailed() != "" {
		t.Fatalf("the deband did not run (failed %q)", d.DebandFailed())
	}
	for _, c := range []struct {
		mode int
		want string
	}{{1, "shader"}, {2, "skipped"}} {
		d.debandFail(c.mode)
		got := debandDraw(t, d, tex, frame, b)
		if f := d.DebandFailed(); f != c.want {
			t.Fatalf("fail mode %d: DebandFailed %q, want %q", c.mode, f, c.want)
		}
		if !same(got, off) {
			t.Fatalf("fail mode %d: the failed render is not the undebanded picture", c.mode)
		}
		d.debandFail(0) // the cause is gone; the failure stays until reset
		d.debandProbe(0, false, false)
		again := debandDraw(t, d, tex, frame, b)
		if tiles, _, _ := d.debandProbeResult(); tiles != 0 || !same(again, off) || d.DebandFailed() != c.want {
			t.Fatalf("fail mode %d: after a failure a render ran %d tiles (failed %q)", c.mode, tiles, d.DebandFailed())
		}
		d.ResetDeband()
		back := debandDraw(t, d, tex, frame, b)
		if tiles, _, _ := d.debandProbeResult(); tiles == 0 || same(back, off) || d.DebandFailed() != "" {
			t.Fatalf("fail mode %d: ResetDeband did not bring the deband back (%d tiles, failed %q)", c.mode, tiles, d.DebandFailed())
		}
	}
	if d.Failed() {
		t.Fatal("a deband failure failed the device")
	}
}
