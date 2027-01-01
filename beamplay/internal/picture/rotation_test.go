package picture

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/subs"
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Compare the existing libplacebo scale pass against FFmpeg's independently
// pre-rotated pixels for every angle and both flip axes. No display is opened.
func TestRotationScale(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := mediatest.DisplayBase(t)
	for angle := 0; angle < 360; angle += 90 {
		for flips := range 4 {
			t.Run(fmt.Sprintf("angle%d/flips%d", angle, flips), func(t *testing.T) {
				path := mediatest.DisplayTagged(t, base, angle, flips&1 != 0, flips&2 != 0)
				ref := mediatest.DisplayReference(t, path)
				rotationEqual(t, rotationScale(t, d, path), rotationScale(t, d, ref))
			})
		}
	}
	t.Run("phone-h264-420", func(t *testing.T) {
		_, path, ref := mediatest.DisplayPhonePair(t, base, true)
		rotationEqualTolerance(t, rotationScale(t, d, path), rotationScale(t, d, ref), .004)
	})
	t.Run("phone-h264-left-chroma", func(t *testing.T) {
		phone, path, _ := mediatest.DisplayPhonePair(t, base, false)
		original := rotationScale(t, d, phone)
		// Rotate the original RGB readback 90 degrees counterclockwise,
		// preserving the chroma's position after it has become RGB pixels.
		want := make([]float32, len(original))
		const w, h = 96 * 2, 64 * 2
		for y := range h {
			for x := range w {
				copy(want[((w-1-x)*h+y)*4:][:4], original[(y*w+x)*4:][:4])
			}
		}
		rotationEqualTolerance(t, rotationScale(t, d, path), want, .004)
	})
	t.Run("translated-origin", func(t *testing.T) {
		path := mediatest.DisplayMatrix(t, base, [9]int32{0, 65536, 0, -65536, 0, 0, 64 * 65536, 0, 1 << 30})
		ref := mediatest.DisplayReference(t, path)
		rotationEqual(t, rotationScale(t, d, path), rotationScale(t, d, ref))
	})
	t.Run("unsupported-angle", func(t *testing.T) {
		path := mediatest.DisplayMatrix(t, base, [9]int32{46341, 46341, 0, -46341, 46341, 0, 0, 0, 1 << 30})
		rotationEqual(t, rotationScale(t, d, path), rotationScale(t, d, base))
	})
}

func rotationScale(t *testing.T, d *gpu.Device, file string) []float32 {
	t.Helper()
	dec, err := media.OpenWithOptions(file, media.OpenOptions{Mode: media.Passthrough})
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	w, h, _ := dec.Metadata().DisplayGeometry()
	target, err := d.NewTexture(w*2, h*2, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := d.RenderAVFrame(target, f.AVFrame(), 0, 0, target.Width, target.Height); err != nil {
		t.Fatal(err)
	}
	px, err := target.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return px
}

// Exercise the full still-picture path, with upright subtitles drawn after
// rotation, scanlines along the upright picture, and deflicker's separate
// subtitle composition path. Also prove filtered decoder frames carry rotation.
func TestRotationPicture(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := mediatest.DisplayBase(t)
	path := mediatest.DisplayTagged(t, base, 90, true, false)
	ref := mediatest.DisplayReference(t, path)
	filteredRef := mediatest.DisplayReference(t, mediatest.DisplayTagged(t, mediatest.DisplayFiltered(t, base), 90, true, false))
	srt := filepath.Join(t.TempDir(), "caption.ass")
	if err := os.WriteFile(srt, []byte(`[Script Info]
ScriptType: v4.00+
PlayResX: 192
PlayResY: 288
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,DejaVu Sans,18,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,2,2,10,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,Upright text
`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, lines := range []int{0, 480} {
		for _, deflicker := range []float64{0, 1} {
			for _, mode := range []media.Mode{media.Passthrough, media.Deinterlace} {
				t.Run(fmt.Sprintf("lines%d/deflicker%g/%s", lines, deflicker, mode), func(t *testing.T) {
					cfg := layerPreset(t, "sd480")
					cfg.TubeLines, cfg.Deflicker = lines, deflicker
					cfg.Halation, cfg.Diffusion = 0, 0
					got := rotationPicture(t, d, path, srt, cfg, mode)
					reference := ref
					if mode == media.Deinterlace {
						reference = filteredRef
					}
					want := rotationPicture(t, d, reference, srt, cfg, media.Passthrough)
					rotationEqual(t, got, want)
				})
			}
		}
	}
}

func rotationPicture(t *testing.T, d *gpu.Device, path, srt string, cfg config.Config, mode media.Mode) []float32 {
	t.Helper()
	const w, h = 768, 576
	dec, err := media.OpenWithOptions(path, media.OpenOptions{Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	m := dec.Metadata()
	v, err := planVariant(cfg, m, w, h)
	if err != nil {
		t.Fatal(err)
	}
	tex, err := NewTextures(d, []pictureSetup{v.Setup}, w, h)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	field, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer field.Close()
	sw, sh := subtitleSize(v.Setup)
	storageW, storageH, _ := m.DisplayGeometry()
	ps, err := subs.Open(subs.Choice{Source: "file", File: srt}, nil, subs.Config{FrameWidth: sw, FrameHeight: sh, StorageWidth: storageW, StorageHeight: storageH, VideoMatrix: m.Color.Matrix, VideoRange: m.Color.Range})
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	overlay, err := d.NewOverlay()
	if err != nil {
		t.Fatal(err)
	}
	defer overlay.Close()
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ps.Render(f.Metadata().Timestamp)
	atlas, aw, ah, rows, parts := ps.Overlay()
	if len(parts) == 0 {
		t.Fatal("fixture has no subtitle ink")
	}
	if err := overlay.Update(atlas, aw, ah, rows, parts); err != nil {
		t.Fatal(err)
	}
	tex.Looks.FrameAt(f.Metadata().Timestamp)
	if err := drawPicture(context.Background(), d, &pictureSlot{texture: field}, tex.Looks, v.Setup, 0, tex.Natives[0], tex.BlurFor(v.Setup, tex.Natives[0]), f.AVFrame(), overlay, nil); err != nil {
		t.Fatal(err)
	}
	px, err := field.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return px
}

func rotationEqual(t *testing.T, got, want []float32) {
	t.Helper()
	rotationEqualTolerance(t, got, want, .002)
}

func rotationEqualTolerance(t *testing.T, got, want []float32, tolerance float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("picture sizes differ: %d vs %d", len(got), len(want))
	}
	var maxDiff float64
	for i := range got {
		diff := math.Abs(float64(got[i] - want[i]))
		if math.IsNaN(diff) || math.IsInf(diff, 0) {
			t.Fatalf("invalid pixel at %d", i)
		}
		maxDiff = max(maxDiff, diff)
	}
	// RGBA16F roundoff from rotating the separable scaler's axes; YUV's
	// chroma upsampling and colour conversion accumulate more rounding.
	if maxDiff > tolerance {
		t.Fatalf("largest linear-light difference %g, want <= %g", maxDiff, tolerance)
	}
	t.Logf("largest linear-light difference %g", maxDiff)
}
