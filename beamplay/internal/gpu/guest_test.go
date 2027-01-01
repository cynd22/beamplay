package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"math"
	"runtime"
	"testing"
)

func TestActualGuestPresetWithLUTDiffersFromBaseline(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	dec, e := media.Open("../../../phase0/clips/t6_scanlines_480p.mkv")
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, dec)
	frame, e := dec.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, frame)
	out := texture(t, d, 1280, 960, 16)
	if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, 1280, 960); e != nil {
		t.Fatal(e)
	}
	baseline, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	text, e := signal.LoadGuest("../../testdata/upstream/crt-guest-advanced-ntsc-anime.glsl", "../../shaders/reference/crt-guest-advanced-ntsc-textures.glsl")
	if e != nil {
		t.Fatal(e)
	}
	if e = d.LoadGuest(text); e != nil {
		t.Fatal(e)
	}
	if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, 1280, 960); e != nil {
		t.Fatal(e)
	}
	runtime.KeepAlive(frame)
	with, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	difference, changed := 0.0, 0
	for i := range with {
		if i%4 == 3 {
			continue
		}
		diff := math.Abs(float64(with[i] - baseline[i]))
		difference += diff
		if diff > 1e-3 {
			changed++
		}
		if math.IsNaN(float64(with[i])) || math.IsInf(float64(with[i]), 0) {
			t.Fatal("guest generated nonfinite pixel")
		}
	}
	mean := difference / float64(1280*960*3)
	fraction := float64(changed) / float64(1280*960*3)
	t.Logf("actual guest+LUT mean_absolute_linear_difference=%g changed_channel_fraction=%g", mean, fraction)
	if mean < .005 || fraction < .1 {
		t.Fatal("actual guest preset silently skipped")
	}
}
