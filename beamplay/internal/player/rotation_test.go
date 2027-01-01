package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/picture"
	"beamplay/internal/subs"
	"beamplay/internal/testenv"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// Geometry and tube lines must be exactly the same as an upright source,
// including non-square pixels, picture/black-bar bounds and subtitle size.
func TestRotationPlans(t *testing.T) {
	for turns := range 4 {
		for _, flip := range []bool{false, true} {
			m := media.Metadata{Width: 96, Height: 64, SAR: media.Rate{Num: 4, Den: 3}, FrameRate: media.Rate{Num: 24, Den: 1}, DisplayTurns: turns, DisplayFlip: flip}
			upright := m
			upright.Width, upright.Height, upright.SAR = m.DisplayGeometry()
			upright.DisplayTurns, upright.DisplayFlip = 0, false
			for _, lines := range []int{0, 480, 576} {
				c := config.Default()
				c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines = 240, 400, 270, lines
				a, err := planVariant(c, m, 3840, 2160)
				if err != nil {
					t.Fatal(err)
				}
				b, err := planVariant(c, upright, 3840, 2160)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(a.setup, b.setup) {
					t.Fatalf("turns %d flip %t lines %d: rotated %+v upright %+v", turns, flip, lines, a.setup, b.setup)
				}
				if aw, ah := subtitleSize(a.setup); aw <= 0 || ah <= 0 {
					t.Fatalf("invalid subtitle size %dx%d", aw, ah)
				}
			}
		}
	}
}

// Keep the subtitle startup and live-switch wiring covered in player. The
// numerical rotation tests also run independently in internal/picture; this
// integration test retains the original startup, subtitle-ink and storage
// assertions through the same scanline/deflicker/decode-mode combinations.
func TestRotationSubtitleSetup(t *testing.T) {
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
	tex, err := picture.NewTextures(d, []pictureSetup{v.setup}, w, h)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	field, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer field.Close()
	sw, sh := subtitleSize(v.setup)
	var log bytes.Buffer
	ps := openSubtitles(&log, d, dec, path, subs.Options{File: srt}, m, sw, sh)
	if ps == nil || ps.renderer == nil {
		t.Fatalf("no subtitle renderer: %s", log.String())
	}
	defer ps.close()
	// Live switches must use the same upright storage geometry as startup.
	switcher := newSubSwitcher(context.Background(), path, publishTracks(dec), m, dec, subs.Options{})
	defer switcher.close()
	storageW, storageH, _ := m.DisplayGeometry()
	if switcher.cfg.StorageWidth != storageW || switcher.cfg.StorageHeight != storageH {
		t.Fatalf("subtitle storage %+v, want %dx%d", switcher.cfg, storageW, storageH)
	}
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	overlay, err := ps.prepare(io.Discard, f.Metadata().Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, parts := ps.renderer.Overlay()
	if len(parts) == 0 {
		t.Fatal("fixture has no subtitle ink")
	}
	tex.Looks.FrameAt(f.Metadata().Timestamp)
	if err := drawPicture(context.Background(), d, field, nil, tex.Looks, v.setup, 0, tex.Natives[0], tex.BlurFor(v.setup, tex.Natives[0]), f.AVFrame(), overlay, nil); err != nil {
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
