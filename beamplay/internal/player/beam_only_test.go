package player

import (
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/testenv"
)

// The beam-only look adds nothing but the beam. A grey box on black, read
// back from the real shaders: with the beam off every pixel of the box is the
// same (no scanlines or grille) and the black around it is even (no glow). With it on, each refresh is even across a row, the band moves, and
// two whole sweeps give every row the same light.
func TestBeamOnlyLookIsOnlyTheBeam(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	const w, h, x0, x1, y0, y1 = 768, 576, 256, 512, 96, 480
	clip := filepath.Join(t.TempDir(), "box.mkv")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=768x576:r=24:d=0.5,drawbox=x=256:y=96:w=256:h=384:color=0x909090:t=fill", "-c:v", "ffv1", "-pix_fmt", "yuv444p", clip).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := config.Default()
	base.Width, base.Height = w, h
	base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
	cfg, err := lookPreset(filepath.Join("..", "..", "presets", "beam-only.toml"), base, base)
	if err != nil {
		t.Fatal(err)
	}
	nits := func(code float32) float64 {
		p := math.Pow(math.Max(float64(code), 0), 1/78.84375)
		return 10000 * math.Pow(math.Max(p-0.8359375, 0)/(18.8515625-18.6875*p), 1/0.1593017578125)
	}
	goldenPictures(t, d, cfg, clip, func(l *renderLoop) {
		draw := func(msc uint64, beam bool) []float32 {
			l.fph = clock.New(5, 2)
			s := Snapshot{Beam: beam, TimingReady: true, WhiteNits: cfg.WhiteNits}
			if _, _, _, ok := l.beam(&s, msc, &cfg, &cfg, l.scanTransmission); !ok {
				t.Fatal("beam setup")
			}
			if err := d.Refresh(l.target, l.p.slots[0].texture, l.p.slots[1].texture, l.p.slots[2].texture, l.params); err != nil {
				t.Fatal(err)
			}
			px, err := l.target.Readback()
			if err != nil {
				t.Fatal(err)
			}
			return px
		}
		const code, edge = 1.0 / 1023, 4 // one 10-bit step of dither; scaler ringing at the box edge
		steady := draw(42, false)
		ref := steady[((h/2)*w+w/2)*4]
		for y := range h {
			for x := range w {
				for c := range 3 {
					v := steady[(y*w+x)*4+c]
					inside := x >= x0+edge && x < x1-edge && y >= y0+edge && y < y1-edge
					outside := x < x0-edge || x >= x1+edge || y < y0-edge || y >= y1+edge
					if inside && math.Abs(float64(v-ref)) > 1.5*code {
						t.Fatalf("beam off, pixel (%d,%d) channel %d = %g, box centre %g", x, y, c, v, ref)
					}
					// Video black is 1/1000 of white here (the SDR conversion's
					// assumed display contrast), so even, not zero.
					if outside && (math.Abs(float64(v-steady[c])) > 1.5*code || nits(v) > cfg.WhiteNits/900) {
						t.Fatalf("beam off, black pixel (%d,%d) channel %d = %g (%.3f nits), corner %g", x, y, c, v, nits(v), steady[c])
					}
				}
			}
		}
		light, dark := make([]float64, h), 0
		for msc := range uint64(5) {
			px := draw(msc, true)
			for y := y0 + edge; y < y1-edge; y++ {
				first, sum := px[(y*w+x0+edge)*4+1], 0.0
				for x := x0 + edge; x < x1-edge; x++ {
					v := px[(y*w+x)*4+1]
					if math.Abs(float64(v-first)) > 1.5*code {
						t.Fatalf("refresh %d row %d is uneven across: %g and %g", msc, y, first, v)
					}
					sum += nits(v)
				}
				light[y] += sum / float64(x1-x0-2*edge)
				if nits(first) < 1 {
					dark++
				}
			}
		}
		if dark == 0 {
			t.Fatal("no row was ever dark: this is not a moving beam")
		}
		lo, hi := math.Inf(1), 0.0
		for y := y0 + edge; y < y1-edge; y++ {
			lo, hi = min(lo, light[y]), max(hi, light[y])
		}
		t.Logf("black %.3f nits, steady %.1f nits; beam average %.1f to %.1f nits over rows; %.0f%% of row-refreshes dark", nits(steady[0]), nits(ref), lo/5, hi/5, 100*float64(dark)/float64(5*(y1-y0-2*edge)))
		if hi/lo > 1.02 {
			t.Fatalf("rows get unequal light: %.2f to %.2f nits", lo/5, hi/5)
		}
	})
}
