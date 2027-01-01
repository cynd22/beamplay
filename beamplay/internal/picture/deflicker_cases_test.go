package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Deflicker cases, end to end through drawPicture on the SD
// scanline path and the HD plain path, at strength 1 and the default window,
// on synthetic clips. Each bar is stated where it is checked. Levels are the
// field's mean luma per source frame; "on/off" is that mean with the
// deflicker over without (so the source is the deflicker-off picture).

// The two picture paths the cases run on.
var deflickerPaths = []struct {
	name string
	set  func(*config.Config)
}{
	{"SD 480 scanlines", func(c *config.Config) { c.TubeLines = 480; c.Diffusion, c.Halation = .05, .025 }},
	{"HD plain", func(c *config.Config) { c.Scanlines = false }},
}

// Linear-light scenes (expressions of X, Y, W, H; N is the frame) and the
// +/-3 % frame-to-frame alternation of the film-scan flicker.
const (
	dflSceneA = "if(between(X,W/4,W/2)*between(Y,H/4,H/2),0.7,0.08+0.4*X/W)"
	dflSceneB = "if(between(X,W/2,7*W/8)*between(Y,H/2,7*H/8),0.15,0.01+0.05*Y/H)" // dark, another layout
	dflAlt    = "(1+0.03*(1-2*mod(N,2)))"
)

// dflClip writes a 720x480 (SAR 8:9, 23.976p) 10-bit FFV1 grey clip of
// frames frames whose linear light (BT.1886: Y'^2.4) is the expression lin.
func dflClip(t *testing.T, frames int, lin string) string {
	t.Helper()
	return dflEncode(t, frames, "format=yuv420p10le", fmt.Sprintf("geq=lum='64+876*pow(clip(%s,0,1),1/2.4)':cb=512:cr=512", lin))
}

// dflClipRGB is dflClip in colour: r, g, b are linear-light expressions
// (clipped to video white).
func dflClipRGB(t *testing.T, frames int, r, g, b string) string {
	t.Helper()
	ch := func(e string) string { return fmt.Sprintf("1023*pow(clip(%s,0,1),1/2.4)", e) }
	return dflEncode(t, frames, "format=gbrp10le", fmt.Sprintf("geq=r='%s':g='%s':b='%s',scale=out_color_matrix=bt601:out_range=tv,format=yuv444p10le", ch(r), ch(g), ch(b)))
}

func dflEncode(t *testing.T, frames int, format, vf string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mkv := filepath.Join(t.TempDir(), "clip.mkv")
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("color=c=black:s=720x480:r=24000/1001:d=%g,%s", float64(frames)/23.976+1, format),
		"-vf", vf + ",setsar=8/9,setparams=color_primaries=smpte170m:color_trc=bt709:colorspace=smpte170m:range=tv",
		"-frames:v", fmt.Sprint(frames), "-c:v", "ffv1", "-color_primaries", "smpte170m", "-color_trc", "bt709", "-colorspace", "smpte170m", "-color_range", "tv", mkv}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return mkv
}

// dflDevice is a headless GPU device for one test.
func dflDevice(t *testing.T) *gpu.Device {
	t.Helper()
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

const dflW, dflH = 1536, 1152

// dflConfig is the cases' config on one picture path, deflicker off.
func dflConfig(set func(*config.Config)) config.Config {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	set(&c)
	return c
}

// dflPair runs clip with the deflicker off and on (strength 1, default
// window): field means and the gains.
func dflPair(t *testing.T, d *gpu.Device, path string, frames int, c config.Config) (off, on, gains []float64) {
	t.Helper()
	off, _, _ = deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, nil, nil)
	c.Deflicker = 1
	on, gains, _ = deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, nil, nil)
	return off, on, gains
}

// dflRatio is |on/off - 1| at frame n (0 where both are black).
func dflRatio(off, on []float64, n int) float64 {
	if off[n] <= 0 {
		return math.Abs(on[n] - off[n])
	}
	return math.Abs(on[n]/off[n] - 1)
}

// dflWorst is the worst dflRatio over [from, to) and its frame.
func dflWorst(off, on []float64, from, to int) (w float64, at int) {
	for n := from; n < to; n++ {
		if r := dflRatio(off, on, n); r > w {
			w, at = r, n
		}
	}
	return w, at
}

// dflStep is |log(m[n]/m[n-1])|.
func dflStep(m []float64, n int) float64 { return math.Abs(math.Log(m[n] / m[n-1])) }

// Case 1: an intentional 2 s fade to black and back (no flicker; 2 s hold
// first) tracks the source frame by frame. Bar: |on/off - 1| <= 1 % on every
// frame, for a fade linear in light and one linear in Y' (the usual editor
// fade). Measured: 0.5 % and 0.4 %. (Before the fix: ~10 %: the fade was
// held up to 4 % behind by the smoother's fixed band plus half a step by
// the 2-frame mean, near black up to the +/-10 % gain clamp.)
func TestDeflickerFadeTracksSource(t *testing.T) {
	d := dflDevice(t)
	const frames = 204
	e := "if(lt(N,48),1,if(lt(N,96),1-(N-48)/48,if(lt(N,108),0,if(lt(N,156),(N-108)/48,1))))"
	for _, fade := range []struct {
		name string
		lin  string
		bar  float64
	}{
		{"linear light", fmt.Sprintf("%s*%s", dflSceneA, e), .01},
		{"linear Y'", fmt.Sprintf("%s*pow(%s,2.4)", dflSceneA, e), .01},
	} {
		path := dflClip(t, frames, fade.lin)
		for _, p := range deflickerPaths {
			t.Run(fade.name+"/"+p.name, func(t *testing.T) {
				off, on, _ := dflPair(t, d, path, frames, dflConfig(p.set))
				w, at := dflWorst(off, on, 0, frames)
				t.Logf("fade %s: |on/off - 1| <= %.4f (frame %d)", fade.name, w, at)
				if w > fade.bar {
					t.Fatalf("fade off the source by %.4f at frame %d (bar %.3f)", w, at, fade.bar)
				}
			})
		}
	}
}

// Case 1 without a lead-in (review of 2702d33): a fresh filter (a file
// opening) on a 2 s fade-in from black at frame 0, a file opening on a 2 s
// fade-out, the same fade-out after a cut mid-file (clean footage before
// it), and a flickering file (3 s, +/-3 %) then a clean one (a fade-in from
// black, a hold, a 10 % exposure step 1 s in) through one filter, loaded
// as the player loads a file. Bar: every frame of the clean footage within
// 1 % of the source. (Before: a 2 % evidence prior and evidence kept over
// reset frames dimmed a fade-in from black by up to 5.8 % and lifted a
// fade-out on a cut by 4.9 %.)
func TestDeflickerFadesWithoutLeadIn(t *testing.T) {
	d := dflDevice(t)
	in := "min(N/48,1)"
	out := "max(1-N/48,0)"
	fadeOutAfterCut := fmt.Sprintf("if(lt(N,48),%s,%s*pow(max(1-(N-48)/48,0),2.4))", dflSceneB, dflSceneA)
	clean := fmt.Sprintf("%s*pow(%s,2.4)*if(gte(N,72),0.9,1)", dflSceneA, in)
	cases := []struct {
		name   string
		paths  []string
		frames []int
	}{
		{"fade-in from black, linear light", []string{dflClip(t, 96, dflSceneA+"*"+in)}, []int{96}},
		{"fade-in from black, linear Y'", []string{dflClip(t, 96, fmt.Sprintf("%s*pow(%s,2.4)", dflSceneA, in))}, []int{96}},
		{"fade-out from frame 0, linear Y'", []string{dflClip(t, 72, fmt.Sprintf("%s*pow(%s,2.4)", dflSceneA, out))}, []int{72}},
		{"fade-out on a cut, linear Y'", []string{dflClip(t, 120, fadeOutAfterCut)}, []int{120}},
		{"flickering file then a clean one", []string{dflClip(t, 72, dflSceneA+"*"+dflAlt), dflClip(t, 120, clean)}, []int{72, 120}},
	}
	for _, tc := range cases {
		total := 0
		for _, n := range tc.frames {
			total += n
		}
		from := total - tc.frames[len(tc.frames)-1] // the clean file
		for _, p := range deflickerPaths {
			t.Run(tc.name+"/"+p.name, func(t *testing.T) {
				c := dflConfig(p.set)
				off, _, _ := deflickerRunFiles(t, d, tc.paths, total, c, dflW, dflH, nil, nil, nil)
				c.Deflicker = 1
				on, _, _ := deflickerRunFiles(t, d, tc.paths, total, c, dflW, dflH, nil, nil, nil)
				w, at := dflWorst(off, on, from, total)
				t.Logf("%s: |on/off - 1| <= %.4f (frame %d)", tc.name, w, at)
				if w > .01 {
					t.Fatalf("%s: off the source by %.4f at frame %d", tc.name, w, at)
				}
			})
		}
	}
}

// Within one file, a cut from flickering footage to clean footage can't be
// told from a cut within the flickering show: the evidence (the show's
// flicker) stays and fades over deflickerMemory (0.5 s), so a fade-out
// right after such a cut is corrected as if it flickered. Measured, not
// wanted: kept as the known limit's bars, about the flicker amplitude at
// first (<= 5 %), within 1 % of the source from 1 s after the cut.
func TestDeflickerCleanAfterFlickerInOneFile(t *testing.T) {
	d := dflDevice(t)
	const frames = 144
	path := dflClip(t, frames, fmt.Sprintf("if(lt(N,72),%s*%s,%s*pow(max(1-(N-72)/48,0),2.4))", dflSceneA, dflAlt, dflSceneB))
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			off, on, _ := dflPair(t, d, path, frames, dflConfig(p.set))
			first, at := dflWorst(off, on, 72, 96)
			later, at2 := dflWorst(off, on, 96, frames)
			t.Logf("clean after a cut from flicker: |on/off - 1| <= %.4f (frame %d) in the first second, <= %.4f (frame %d) after", first, at, later, at2)
			if first > .05 || later > .01 {
				t.Fatalf("clean after flicker: %.4f / %.4f", first, later)
			}
		})
	}
}

// Case 2: hard cuts bright -> dark -> bright (another layout). Clean
// footage, bar: |on/off - 1| <= 1 % on every frame (no pumping, no over- or
// undershoot) and gain exactly 1 on each cut frame. Flickering (+/-3 %)
// footage, bars: the cut frame is untouched (bit-identical, gain 1); no
// frame-to-frame step above 0.6 % in the 5 frames after it (no pump; the
// raw flicker steps 6 %), 0.3 % from then on; and the level is within 1 %
// of the source's 2-frame mean from 1 s after the cut. (The filter holds
// the cut frame's flicker phase, up to 3 % off the mean, and eases to the
// mean over the window: jumping there would be a 3 % step.)
func TestDeflickerCutsDontPump(t *testing.T) {
	d := dflDevice(t)
	const frames = 144
	cuts := []int{48, 96}
	scene := fmt.Sprintf("if(between(N,48,95),%s,%s)", dflSceneB, dflSceneA)
	clean := dflClip(t, frames, scene)
	flick := dflClip(t, frames, scene+"*"+dflAlt)
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			off, on, gains := dflPair(t, d, clean, frames, c)
			w, at := dflWorst(off, on, 0, frames)
			t.Logf("clean cuts: |on/off - 1| <= %.4f (frame %d)", w, at)
			if w > .01 {
				t.Fatalf("clean cuts: off the source by %.4f at frame %d", w, at)
			}
			for _, k := range cuts {
				if gains[k] != 1 || on[k] != off[k] {
					t.Fatalf("clean cut frame %d: gain %g, %g vs %g", k, gains[k], on[k], off[k])
				}
			}
			off, on, gains = dflPair(t, d, flick, frames, c)
			var settle, hold, level float64
			for _, k := range cuts {
				if gains[k] != 1 || on[k] != off[k] {
					t.Fatalf("flickering cut frame %d: gain %g, %g vs %g", k, gains[k], on[k], off[k])
				}
				for n := k + 1; n < k+48; n++ {
					if n < k+6 {
						settle = max(settle, dflStep(on, n))
					} else {
						hold = max(hold, dflStep(on, n))
					}
					if n >= k+24 && n+1 < frames {
						level = max(level, math.Abs(on[n]/((off[n]+off[n-1])/2)-1))
					}
				}
			}
			t.Logf("flickering cuts: steps after the cut <= %.4f (5 frames), <= %.4f (then); level vs the 2-frame mean from 1 s <= %.4f", settle, hold, level)
			if settle > .006 || hold > .003 || level > .01 {
				t.Fatalf("flickering cuts: steps %.4f / %.4f, level %.4f", settle, hold, level)
			}
		})
	}
}

// Case 3: one black frame (40) and one white flash frame (80, all video
// white) in steady footage. Bar: every frame within 1 % of deflicker off
// (so the neighbours too), and the black and flash frames bit-identical
// (gain 1: a frame too dark to measure, a jump past ~16 %: resets). On
// flickering footage the same frames and the one after each are untouched
// (the jump back resets too) and nothing after steps by more than 0.6 %.
func TestDeflickerSingleFrameFlash(t *testing.T) {
	d := dflDevice(t)
	const frames = 120
	scene := fmt.Sprintf("if(eq(N,40),0,if(eq(N,80),1,%s))", dflSceneA)
	clean := dflClip(t, frames, scene)
	flick := dflClip(t, frames, fmt.Sprintf("if(eq(N,40),0,if(eq(N,80),1,%s*%s))", dflSceneA, dflAlt))
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			off, on, gains := dflPair(t, d, clean, frames, c)
			w, at := dflWorst(off, on, 0, frames)
			t.Logf("clean: |on/off - 1| <= %.4f (frame %d); around the black frame %.4f %.4f, the flash %.4f %.4f",
				w, at, dflRatio(off, on, 39), dflRatio(off, on, 41), dflRatio(off, on, 79), dflRatio(off, on, 81))
			if w > .01 {
				t.Fatalf("clean: off by %.4f at frame %d", w, at)
			}
			for _, k := range []int{40, 80} {
				if gains[k] != 1 || on[k] != off[k] {
					t.Fatalf("frame %d mangled: gain %g, %g vs %g", k, gains[k], on[k], off[k])
				}
			}
			off, on, gains = dflPair(t, d, flick, frames, c)
			worst := 0.0
			for _, k := range []int{40, 80} {
				for _, n := range []int{k, k + 1} {
					if gains[n] != 1 || on[n] != off[n] {
						t.Fatalf("flickering: frame %d gain %g, %g vs %g", n, gains[n], on[n], off[n])
					}
				}
				for n := k + 2; n < k+40; n++ {
					worst = max(worst, dflStep(on, n))
				}
			}
			t.Logf("flickering: steps after the black and flash frames <= %.4f", worst)
			if worst > .006 {
				t.Fatalf("flickering: a step of %.4f after a single frame", worst)
			}
		})
	}
}

// Case 4: scope bars (top and bottom 19 % black) appearing mid-shot (40)
// and going (80), then a big white burned-in caption (70 % x 18 % of the
// picture at video white: part of the video, not beamplay's subtitles)
// appearing (120) and going (160). Bar: the whole-frame gain moves by
// less than 1 % (|on/off - 1| < 1 %, |gain - 1| < 1 %) on every frame: the
// light-weighted median ignores cells that changed shape while most of the
// light didn't. Past half the light that breaks down (a caption over
// half the picture is a cut: reset, gain 1, which is also fine), so
// TestDeflickerHugeCaption checks the in-between.
func TestDeflickerBarsAndCaptions(t *testing.T) {
	d := dflDevice(t)
	const frames = 200
	bars := "between(N,40,79)*(lt(Y,0.19*H)+gt(Y,0.81*H))"
	caption := "between(N,120,159)*between(X,0.15*W,0.85*W)*between(Y,0.72*H,0.9*H)"
	path := dflClip(t, frames, fmt.Sprintf("if(%s,0,if(%s,1,%s))", bars, caption, dflSceneA))
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			off, on, gains := dflPair(t, d, path, frames, dflConfig(p.set))
			w, at := dflWorst(off, on, 0, frames)
			g := 0.0
			for _, v := range gains {
				g = max(g, math.Abs(v-1))
			}
			t.Logf("bars and caption: |on/off - 1| <= %.4f (frame %d), |gain - 1| <= %.4f", w, at, g)
			if w >= .01 || g >= .01 {
				t.Fatalf("bars/caption moved the gain: %.4f at frame %d, gain %.4f", w, at, g)
			}
		})
	}
}

// Case 4 on flickering footage: a burned-in white caption (video white,
// 80 % wide, from 0.72, 0.6 or 0.45 of the height down to 0.9) that does
// not flicker (added after the scan, as fansub and BD captions are) over
// a picture that flickers +/-3 %, shown on frames 40-69. The gain is
// global, so the caption itself takes the picture's correction (it wobbles
// inversely: unavoidable without a local gain); what must hold is that the
// picture's correction isn't thrown off. Bar, measured on the picture
// above the caption (the field's mean in 10-90 % x 5-40 %): frame-to-
// frame steps <= 0.6 % from frame 8 on (the raw flicker steps 5.5 %) while
// the caption holds well under half the light (0.72: ~35 %). Near half
// (0.6) the light-weighted median swaps between the caption's step and the
// picture's (measured: steps up to 3.6 %), and past it (0.45: ~65 %) it
// follows the caption and leaves the picture uncorrected (5.3 %); for
// those the bar is only that nothing gets worse than the raw flicker.
func TestDeflickerHugeCaption(t *testing.T) {
	d := dflDevice(t)
	const frames = 96
	above := [4]float64{.1, .05, .9, .4}
	for _, tc := range []struct{ top, bar float64 }{{.72, .006}, {.6, 0}, {.45, 0}} {
		caption := fmt.Sprintf("between(N,40,69)*between(X,0.1*W,0.9*W)*between(Y,%g*H,0.9*H)", tc.top)
		path := dflClip(t, frames, fmt.Sprintf("if(%s,1,%s*%s)", caption, dflSceneA, dflAlt))
		for _, p := range deflickerPaths {
			t.Run(fmt.Sprintf("top %g/%s", tc.top, p.name), func(t *testing.T) {
				c := dflConfig(p.set)
				region := func(m *[]float64) func(int, pictureSetup, func() []float32) {
					return func(_ int, sp pictureSetup, field func() []float32) {
						*m = append(*m, fieldBoxMean(t, sp, field(), dflW, above))
					}
				}
				var offR, onR []float64
				deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, region(&offR), nil)
				c.Deflicker = 1
				_, gains, _ := deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, region(&onR), nil)
				worst, at, raw := 0.0, 0, 0.0
				for n := 8; n < frames; n++ {
					raw = max(raw, dflStep(offR, n))
					if s := dflStep(onR, n); s > worst {
						worst, at = s, n
					}
				}
				t.Logf("caption from %g H: picture steps on <= %.4f (frame %d), off <= %.4f; gains at 40/70: %.4f %.4f", tc.top, worst, at, raw, gains[40], gains[70])
				bar := tc.bar
				if bar == 0 {
					bar = raw
				}
				if worst > bar {
					t.Fatalf("caption from %g H: the picture steps %.4f at frame %d (bar %.3f)", tc.top, worst, at, bar)
				}
			})
		}
	}
}

// Case 5: a bright saturated scene (pure red, green and blue thirds, a
// white band, at video white on bright frames, ~10 % under on dim ones;
// below a quarter at half) with +/-5 % flicker, so on the dim frames the filter wants a gain above 1.
// Bar: the rendered field's max(rgb) never exceeds max(deflicker off's on
// that frame, video white's), i.e. the budget's 0.95 x peak ceiling (set
// from video white) is never passed; checked on the rendered field, not
// on the gain. Frame 0 is all video white (the reference).
func TestDeflickerGainKeepsCeiling(t *testing.T) {
	d := dflDevice(t)
	const frames = 48
	white := "lt(Y,H/4)"
	ch := func(lo, hi string) string {
		return fmt.Sprintf("if(eq(N,0),1,if(%s+between(X,%s,%s),1,0)*if(gt(Y,3*H/4),0.5,1)*(1+0.05*(1-2*mod(N,2))))", white, lo, hi)
	}
	path := dflClipRGB(t, frames, ch("0", "W/3"), ch("W/3", "2*W/3"), ch("2*W/3", "W"))
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			peak := func(m *[]float64) func(int, pictureSetup, func() []float32) {
				return func(_ int, _ pictureSetup, field func() []float32) {
					px := field()
					v := float32(0)
					for i := 0; i < len(px); i += 4 {
						v = max(v, px[i], px[i+1], px[i+2])
					}
					*m = append(*m, float64(v))
				}
			}
			var offMax, onMax []float64
			deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, peak(&offMax), nil)
			c.Deflicker = 1
			_, gains, _ := deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, peak(&onMax), nil)
			ref := offMax[0]
			lifted, over := 0.0, 0.0
			for n := 1; n < frames; n++ {
				lifted = max(lifted, gains[n])
				over = max(over, onMax[n]/max(offMax[n], ref)-1)
			}
			t.Logf("white field max %.4f; gain up to %.4f; on max over max(off, white) - 1 <= %.2g", ref, lifted, over)
			if lifted < 1.015 {
				t.Fatalf("the filter never wanted a gain above 1 (max %.4f): the case isn't tested", lifted)
			}
			if over > 1e-5 {
				t.Fatalf("rendered max passes the ceiling by %.3g", over)
			}
		})
	}
}

// Case 6: local flicker (the left 40 % of the picture +/-10 % frame to
// frame, the rest steady). The global gain must not pretend to fix it.
// Bar: the steady region's level (the right part's mean in the field)
// within 0.5 % of deflicker off on every frame, and |gain - 1| < 0.5 %.
func TestDeflickerLocalFlickerLeftAlone(t *testing.T) {
	d := dflDevice(t)
	const frames = 96
	path := dflClip(t, frames, fmt.Sprintf("%s*if(lt(X,0.4*W),1+0.1*(1-2*mod(N,2)),1)", dflSceneA))
	box := [4]float64{.6, .1, .95, .9}
	for _, p := range deflickerPaths {
		t.Run(p.name, func(t *testing.T) {
			c := dflConfig(p.set)
			region := func(m *[]float64) func(int, pictureSetup, func() []float32) {
				return func(_ int, sp pictureSetup, field func() []float32) {
					*m = append(*m, fieldBoxMean(t, sp, field(), dflW, box))
				}
			}
			var offR, onR []float64
			deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, region(&offR), nil)
			c.Deflicker = 1
			_, gains, _ := deflickerRunClip(t, d, path, frames, c, dflW, dflH, nil, region(&onR), nil)
			w, at := dflWorst(offR, onR, 0, frames)
			g, step := 0.0, 0.0
			for n, v := range gains {
				g = max(g, math.Abs(v-1))
				if n > 0 {
					step = max(step, dflStep(onR, n))
				}
			}
			t.Logf("local flicker: steady region |on/off - 1| <= %.4f (frame %d), its steps <= %.4f, |gain - 1| <= %.4f", w, at, step, g)
			if w > .005 || g > .005 || step > .005 {
				t.Fatalf("local flicker moved the steady region by %.4f (frame %d), gain %.4f", w, at, g)
			}
		})
	}
}

// Nasty cases of the tester's own.
//
//   - Slow breathing (1 Hz, +/-3 %, clean otherwise): slower than the
//     window, it is followed, not fought. Bars: the output never swings
//     more than the source and adds no frame-to-frame jitter (rms step at
//     most the source's + 0.05 %).
//   - In-scene strobe: a uniform +8 % single-frame flash every 12 frames
//     (under the ~16 % cut threshold, so no reset). No causal filter that
//     cancels alternation can tell its first frame from flicker or know it
//     won't come back, and the flashes themselves open the smoother's band
//     (they look like flicker). Measured: the flash frame is cut by ~0.24 x
//     the flash, the frame after lifted by ~0.34 x, the others moved up to
//     ~0.44 x (before the fix: the flash frame cut by 0.85 x, the others
//     ~0.1 x). Bars: 0.35 x, 0.45 x and 0.5 x the flash. Kept as a known limit.
//   - Near-black noise (mean ~0.6 % of white, per-pixel noise): no pumping.
//     Bar: |gain - 1| <= 1 %.
//   - A seek mid-flicker (frames 20-29 of the flicker clip skipped, the
//     player's ResetDeflicker): the first frame after it is untouched, and
//     the hold settles as after a cut (steps <= 0.6 % in 5 frames, then
//     <= 0.3 %).
func TestDeflickerNastyCases(t *testing.T) {
	d := dflDevice(t)
	breathe := dflClip(t, 240, dflSceneA+"*(1+0.03*sin(2*PI*N*1001/24000))")
	strobe := dflClip(t, 96, dflSceneA+"*if(eq(mod(N,12),6),1.08,1)")
	noise := dflClip(t, 96, "0.004+0.004*random(0)")
	flicker := mediatest.Flicker(t)
	for _, p := range deflickerPaths {
		c := dflConfig(p.set)
		t.Run("breathing 1 Hz/"+p.name, func(t *testing.T) {
			off, on, _ := dflPair(t, d, breathe, 240, c)
			swing := func(m []float64) (s, rms float64) {
				lo, hi := math.Inf(1), math.Inf(-1)
				for n := 48; n < len(m); n++ {
					l := math.Log(m[n])
					lo, hi = min(lo, l), max(hi, l)
					rms += dflStep(m, n) * dflStep(m, n)
				}
				return (hi - lo) / 2, math.Sqrt(rms / float64(len(m)-48))
			}
			so, ro := swing(off)
			sn, rn := swing(on)
			t.Logf("1 Hz breathing: swing off +/-%.4f on +/-%.4f; rms step off %.4f on %.4f", so, sn, ro, rn)
			if sn > so+1e-4 || rn > ro+5e-4 {
				t.Fatalf("breathing: swing %.4f (source %.4f), rms step %.4f (source %.4f)", sn, so, rn, ro)
			}
		})
		t.Run("strobe +8 %/"+p.name, func(t *testing.T) {
			off, on, _ := dflPair(t, d, strobe, 96, c)
			flash, after, rest := 0.0, 0.0, 0.0
			for n := range 96 {
				switch r := dflRatio(off, on, n); {
				case n%12 == 6:
					flash = max(flash, r)
				case n%12 == 7:
					after = max(after, r)
				default:
					rest = max(rest, r)
				}
			}
			t.Logf("strobe: flash frames off the source by <= %.4f, the frames after <= %.4f, the rest <= %.4f", flash, after, rest)
			if a := math.Log(1.08); flash > .35*a || after > .45*a || rest > .5*a {
				t.Fatalf("strobe: flash %.4f, after %.4f, rest %.4f", flash, after, rest)
			}
		})
		t.Run("near-black noise/"+p.name, func(t *testing.T) {
			_, _, gains := dflPair(t, d, noise, 96, c)
			g := 0.0
			for _, v := range gains {
				g = max(g, math.Abs(v-1))
			}
			t.Logf("near-black noise: |gain - 1| <= %.4f", g)
			if g > .01 {
				t.Fatalf("near-black noise pumps the gain by %.4f", g)
			}
		})
		t.Run("seek mid-flicker/"+p.name, func(t *testing.T) {
			skip := func(n int) bool { return n >= 20 && n < 30 }
			off, _, _ := deflickerRunClip(t, d, flicker, mediatest.FlickerFrames, c, dflW, dflH, nil, nil, skip)
			c := c
			c.Deflicker = 1
			on, gains, _ := deflickerRunClip(t, d, flicker, mediatest.FlickerFrames, c, dflW, dflH, nil, nil, skip)
			if gains[30] != 1 || on[30] != off[30] {
				t.Fatalf("first frame after the seek: gain %g, %g vs %g", gains[30], on[30], off[30])
			}
			settle, hold := 0.0, 0.0
			for n := 31; n < mediatest.FlickerFadeStart; n++ {
				if n < 36 {
					settle = max(settle, dflStep(on, n))
				} else {
					hold = max(hold, dflStep(on, n))
				}
			}
			t.Logf("seek: steps after it <= %.4f (5 frames), <= %.4f (then)", settle, hold)
			if settle > .006 || hold > .003 {
				t.Fatalf("after the seek: steps %.4f / %.4f", settle, hold)
			}
		})
	}
}
