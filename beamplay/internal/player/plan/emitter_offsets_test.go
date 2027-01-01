package plan

import (
	"beamplay/internal/config"
	"beamplay/internal/signal"
	"testing"
)

func TestEmitterPlanGateAndTransmission(t *testing.T) {
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 203
	c.TubeLines, c.TubeSamples = 480, 1000
	c.EmitterX, c.EmitterY = [3]float64{.25, 0, -.25}, [3]float64{.18, -.18, .18}
	meta := Metadata{Width: 720, Height: 480, FrameRate: Rate{24, 1}, SAR: Rate{8, 9}}
	build := func() Variant {
		t.Helper()
		v, err := BuildVariant(c, meta, 640, 480)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	off := build()
	if off.Setup.Emitters != (signal.EmitterOffsets{}) || off.ScanTransmission != signal.Transmission(off.Setup.Rect.Pitch, c.BeamSigma) {
		t.Fatalf("disabled offsets affected plan: %+v", off.Setup)
	}
	c.EmitterLayout = true
	on := build()
	if on.Setup.Emitters != (signal.EmitterOffsets{X: [3]float32{.25, 0, -.25}, Y: [3]float32{.18, -.18, .18}}) ||
		on.ScanTransmission == off.ScanTransmission || on.Setup.Glass.ScanTransmission != on.ScanTransmission ||
		TextureLayoutChanged([]PictureSetup{off.Setup}, []PictureSetup{on.Setup}) {
		t.Fatalf("unexpected sampling, budget or texture plan: %+v", on.Setup)
	}
	c.Scanlines = false
	noLines := build()
	if noLines.Setup.Emitters != (signal.EmitterOffsets{}) || noLines.ScanTransmission != 1 {
		t.Fatalf("offsets leaked into the scanline-free look: %+v", noLines.Setup)
	}
}
