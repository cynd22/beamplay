package tubedetect

import (
	"math"
	"testing"
)

func TestOverridesAndConservativeEvidence(t *testing.T) {
	d, _ := New(1080, Options{Override: 480})
	if r := d.Result(); r.TubeLines != 480 || r.Source != "override" || !r.Scanlines {
		t.Fatal(r)
	}
	d, _ = New(1080, Options{ThresholdDB: 44, Calibrated: false})
	for i := 0; i < 12; i++ {
		_ = d.ObservePSNR((float64(i)+.5)/12, map[int]float64{240: 50, 288: 50, 480: 50, 576: 50, 720: 50})
	}
	if r := d.Result(); r.TubeLines != 1080 || r.Scanlines {
		t.Fatal("uncalibrated threshold guessed SD", r)
	}
	d, _ = New(1080, Options{ThresholdDB: 44, Calibrated: true})
	_ = d.ObservePSNR(.5, map[int]float64{240: 50, 288: 50, 480: 50, 576: 50, 720: 50})
	if d.Result().TubeLines != 1080 {
		t.Fatal("one calm HD scene called SD")
	}
}
func TestWorstFrameDefeatsCalmHDTrap(t *testing.T) {
	d, _ := New(1080, Options{ThresholdDB: 44, Calibrated: true})
	for i := 0; i < 12; i++ {
		m := map[int]float64{240: 32, 288: 35, 480: 46.5, 576: 49, 720: 51}
		if i == 10 {
			m[480] = 39
			m[576] = 41
		}
		if e := d.ObservePSNR((float64(i)+.5)/12, m); e != nil {
			t.Fatal(e)
		}
	}
	r := d.Result()
	if r.TubeLines != 720 || r.Scanlines || r.WorstPSNR[480] != 39 {
		t.Fatal("hardest HD detail ignored", r)
	}
}
func TestUpscaleDetectionAndCalibration(t *testing.T) {
	d, _ := New(1080, Options{ThresholdDB: 44, Calibrated: true})
	for i := 0; i < 12; i++ {
		_ = d.ObservePSNR((float64(i)+.5)/12, map[int]float64{240: 35, 288: 39, 480: 45 + float64(i), 576: 48, 720: 53})
	}
	if r := d.Result(); r.TubeLines != 480 || r.Source != "detected" {
		t.Fatal(r)
	}
	threshold, e := Calibrate([]CalibrationCase{{"SD", 480, map[int]float64{240: 35, 288: 39, 480: 45}}, {"HD", 1080, map[int]float64{240: 32, 288: 35, 480: 39, 576: 41, 720: 42}}}, .5)
	if e != nil || threshold != 43.5 {
		t.Fatal(threshold, e)
	}
	if _, e := Calibrate([]CalibrationCase{{"SD", 480, map[int]float64{240: 35, 288: 39, 480: 44}}, {"HD", 1080, map[int]float64{480: 46.5}}}, .5); e == nil {
		t.Fatal("overlapping evidence calibrated")
	}
}
func TestVerticalRoundTripAndSyntheticTrueHD(t *testing.T) {
	flat := Gray{8, 1080, make([]float32, 8*1080)}
	for i := range flat.Pixels {
		flat.Pixels[i] = .4
	}
	db, e := RoundTripPSNR(flat, 480)
	if e != nil || !math.IsInf(db, 1) {
		t.Fatal(db, e)
	}
	hd := Gray{8, 1080, make([]float32, 8*1080)}
	for y := 0; y < 1080; y++ {
		for x := 0; x < 8; x++ {
			hd.Pixels[y*8+x] = float32(y % 2)
		}
	}
	db, e = RoundTripPSNR(hd, 480)
	if e != nil || db > 10 {
		t.Fatal("HD fine lines survived 480 roundtrip", db, e)
	}
	sd := Gray{8, 480, make([]float32, 8*480)}
	for y := 0; y < 480; y++ {
		for x := 0; x < 8; x++ {
			sd.Pixels[y*8+x] = float32(.5 + .3*math.Sin(float64(y)*.2))
		}
	}
	upscale, e := ResampleVertical(sd, 1080)
	if e != nil {
		t.Fatal(e)
	}
	kept, e := RoundTripPSNR(upscale, 480)
	if e != nil {
		t.Fatal(e)
	}
	lost, e := RoundTripPSNR(upscale, 240)
	if e != nil {
		t.Fatal(e)
	}
	if kept < 40 || kept < lost {
		t.Fatal("roundtrip failed to preserve synthetic upscale", kept, lost)
	}
}
