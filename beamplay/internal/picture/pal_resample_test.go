package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// The resample itself, on the GPU: a real 720x480 frame (white top half,
// black bottom half) drawn by the PAL 576 shader fills all 576 tube lines
// with the edge at line 288, not 240; a cropped 720x356 scope frame fills
// lines 74..500, a DAR 1.0 one samples 90..629, and the letterbox lines and
// pillarbox samples are exactly 0 in R, G and B (black signal, so PQ code 0
// at the output, TestDVDTubeBarsArePQZero).
func TestPALTubeResamplesNTSCFrame(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 3840, 2160
	c := layerPreset(t, "pal576")
	for _, s := range []struct {
		name   string
		height int
		sar    media.Rate
	}{
		{"4:3 720x480", 480, media.Rate{Num: 8, Den: 9}},
		{"scope 720x356", 356, media.Rate{Num: 32, Den: 27}},
		{"pillarbox 720x480 DAR 1", 480, media.Rate{Num: 2, Den: 3}},
	} {
		t.Run(s.name, func(t *testing.T) {
			dec, err := media.Open(halfWhiteClip(t, 720, s.height))
			if err != nil {
				t.Fatal(err)
			}
			defer dec.Close()
			frame, err := dec.Next()
			if err != nil {
				t.Fatal(err)
			}
			defer frame.Close()
			meta := media.Metadata{Width: 720, Height: s.height, FrameRate: media.Rate{Num: 24, Den: 1}, SAR: s.sar, Color: media.Color{Primaries: "smpte170m"}}
			v, err := planVariant(c, meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.Setup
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
			native := alloc(sp.NativeWidth(), sp.Lines)
			blur := alloc(BlurWidth(sp, native.Width), native.Height)
			lk, err := NewLookTextures(d, []pictureSetup{sp}, []*gpu.Texture{native}, w, h)
			defer lk.Close()
			if err != nil {
				t.Fatal(err)
			}
			slot := &pictureSlot{texture: alloc(w, h), halo: alloc((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample)}
			native.Clear(5, 5, 5, 1) // garbage: every letterbox texel must be rewritten black
			if err := drawPicture(context.Background(), d, slot, lk, sp, 0, native, blur, frame.AVFrame(), nil, nil); err != nil {
				t.Fatal(err)
			}
			d.Finish()
			img, err := native.Readback()
			if err != nil {
				t.Fatal(err)
			}
			wn := sp.Window
			// line is the R, G and B range of line y inside the window.
			line := func(y int) (lo, hi float32) {
				lo = 1e9
				for x := wn.Left; x < wn.Left+wn.Width; x++ {
					for _, px := range img[(y*native.Width+x)*4:][:3] {
						lo, hi = min(lo, px), max(hi, px)
					}
				}
				return
			}
			for y := range native.Height {
				for x := range native.Width {
					if y >= wn.Top && y < wn.Top+wn.Height && x >= wn.Left && x < wn.Left+wn.Width {
						continue
					}
					if px := img[(y*native.Width+x)*4:][:3]; px[0] != 0 || px[1] != 0 || px[2] != 0 {
						t.Fatalf("bar texel (%d,%d) = %v (window %+v)", x, y, px, wn)
					}
				}
			}
			// The edge sits halfway down the picture's lines: the file's
			// lines were scaled to the window's, not drawn 1:1.
			mid := wn.Top + wn.Height/2
			white, _ := line(wn.Top)
			_, black := line(wn.Top + wn.Height - 1)
			above, _ := line(mid - 5)
			_, below := line(mid + 5)
			if white < .9 || black > .01 || above < .9 || below > .01 {
				t.Fatalf("window %+v: top %g, bottom %g, line %d %g, line %d %g; want the edge at line %d", wn, white, black, mid-5, above, mid+5, below, mid)
			}
			// The 480-line picture drawn 1:1 would put it at line wn.Top+240.
			if s.height == 480 {
				if lo, _ := line(250); lo < .9 {
					t.Fatalf("line 250 = %g: the edge is not at 288", lo)
				}
			}
			t.Logf("%s: %d lines into window %+v of %dx%d, edge at line %d", s.name, s.height, wn, native.Width, native.Height, mid)
		})
	}
}

// layerPreset is presets/name.toml over config.Default() at peak 400 on the
// 240 Hz panel, as the player loads a shader.
func layerPreset(t *testing.T, name string) config.Config {
	t.Helper()
	text, err := os.ReadFile("../../presets/" + name + ".toml")
	if err != nil {
		t.Fatal(err)
	}
	base := config.Default()
	base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
	c, err := config.Layer(base, string(text))
	if err != nil {
		t.Fatal(name, err)
	}
	return c
}

// halfWhiteClip is a one-second w x h clip, white above line h/2, black below.
func halfWhiteClip(t *testing.T, w, h int) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	mkv := filepath.Join(t.TempDir(), "half.mkv")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c=black:s="+strconv.Itoa(w)+"x"+strconv.Itoa(h)+":r=24:d=1",
		"-vf", "drawbox=x=0:y=0:w="+strconv.Itoa(w)+":h="+strconv.Itoa(h/2)+":color=white:t=fill", "-c:v", "ffv1", "-pix_fmt", "yuv420p", mkv)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return mkv
}

// Without scanlines (tube_lines above 576, which plans on any
// file, or an HD look) drawPicture renders straight into the field, so no
// tube-line image is allocated: a 16384-line plan on a 480-line file used
// to be refused and must not cost 2880x16384 RGBA16F now. Scanline setups
// of one size still share theirs.
func TestPictureTexturesSkipUnusedNative(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 3840, 2160
	meta := media.Metadata{Width: 720, Height: 480, FrameRate: media.Rate{Num: 24, Den: 1}, SAR: media.Rate{Num: 8, Den: 9}, Color: media.Color{Primaries: "smpte170m"}}
	pal := layerPreset(t, "pal576")
	huge := pal
	huge.TubeLines = 16384
	hugeSignal := huge
	hugeSignal.VideoLink = "svideo" // the signal pass sizes its targets from the rect, not the native
	var setups []pictureSetup
	for _, c := range []config.Config{pal, huge, hugeSignal, pal} {
		v, err := planVariant(c, meta, w, h)
		if err != nil {
			t.Fatal(err)
		}
		setups = append(setups, v.Setup)
	}
	if !setups[0].Scanlines || setups[1].Scanlines || !setups[2].Signal.On {
		t.Fatalf("plans: scanlines %t %t, signal %t", setups[0].Scanlines, setups[1].Scanlines, setups[2].Signal.On)
	}
	tex, err := NewTextures(d, setups, w, h)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	n := tex.Natives
	if n[0] == nil || n[0].Width != 720 || n[0].Height != 576 || n[3] != n[0] {
		t.Fatalf("scanline natives %v %v", n[0], n[3])
	}
	if n[1] != nil || n[2] != nil {
		t.Fatalf("non-scanline natives allocated: %dx%d", n[1].Width, n[1].Height)
	}
	if sig := tex.Looks.signal[2]; sig == nil || sig.Width != setups[2].Rect.Width || sig.Height != setups[2].Rect.Height {
		t.Fatalf("signal target %v, want the %dx%d rect", sig, setups[2].Rect.Width, setups[2].Rect.Height)
	}
	if len(tex.blurs) != 1 {
		t.Fatalf("%d horizontal beam targets, want 1", len(tex.blurs))
	}
}
