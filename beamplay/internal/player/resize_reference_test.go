package player

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/testenv"
	"math"
	"path/filepath"
	"runtime"
	"testing"
)

// Measure the actual default look's beam-off 4K output, rather than treating
// a synthetic PQ stripe as a substitute for scanlines, grille and glass.
func TestWindowScaleSD480Reference(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := config.Default()
	base.Width, base.Height = 3840, 2160
	base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
	cfg, err := lookPreset(filepath.Join("..", "..", "presets", "sd480.toml"), base, base)
	if err != nil {
		t.Fatal(err)
	}
	goldenPictures(t, d, cfg, goldenSources(t)[0].path, func(l *renderLoop) {
		s := Snapshot{TimingReady: true, WhiteNits: cfg.WhiteNits}
		if _, _, _, ok := l.beam(&s, 42, &cfg, &cfg, l.scanTransmission); !ok || l.params.Beam {
			t.Fatal("invalid beam-off setup")
		}
		if err := d.Refresh(l.target, l.p.slots[0].texture, l.p.slots[1].texture, l.p.slots[2].texture, l.params); err != nil {
			t.Fatal(err)
		}
		pixels, err := l.target.Readback()
		if err != nil {
			t.Fatal(err)
		}
		im := beamref.Image{Width: cfg.Width, Height: cfg.Height, Pixels: make([]beamref.RGB, cfg.Width*cfg.Height)}
		for i := range im.Pixels {
			for c := range 3 {
				im.Pixels[i][c] = float64(pixels[i*4+c])
			}
		}
		for _, size := range [][2]int{{1920, 1080}, {1280, 720}, {960, 540}, {192, 108}, {120, 67}} {
			out, err := d.NewTexture(size[0], size[1], 32)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.ScaleEncoded(out, l.target); err != nil {
				t.Fatal(err)
			}
			got, err := out.Readback()
			out.Close()
			if err != nil {
				t.Fatal(err)
			}
			want := beamref.AreaScalePQ(im, size[0], size[1])
			var meanGPU, meanCPU, worst float64
			for i, p := range want.Pixels {
				for c, v := range p {
					g, r := budget.PQDecode(float64(got[i*4+c])), budget.PQDecode(v)
					meanGPU += g
					meanCPU += r
					worst = math.Max(worst, math.Abs(g-r))
				}
			}
			n := float64(len(want.Pixels) * 3)
			meanGPU, meanCPU = meanGPU/n, meanCPU/n
			t.Logf("3840x2160 -> %dx%d: mean GPU %.9f CPU %.9f nits; mean error %+.9f nits (%+.6f%%), worst channel error %.9f nits", size[0], size[1], meanGPU, meanCPU, meanGPU-meanCPU, 100*(meanGPU/meanCPU-1), worst)
			if math.Abs(meanGPU-meanCPU) > .01 || worst > .05 {
				t.Errorf("%v: reduced default look differs from exact area reference", size)
			}
		}
	})
}
