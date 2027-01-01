package tubedetect

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInProcessTubeAnalysisAndOverride(t *testing.T) {
	path := filepath.Join("..", "..", "..", "phase0", "clips", "t6_scanlines_480p.mkv")
	if _, e := os.Stat(path); os.IsNotExist(e) {
		t.Skip("generated T6 scanline fixture unavailable; from beamplay/ run sh ../tools/phase0/make_patterns.sh ../phase0/clips")
	}
	a, e := Analyze(context.Background(), path, AnalyzeOptions{Samples: 8})
	if e != nil {
		t.Fatal(e)
	}
	if a.FileHeight != 480 || a.TubeLines != 480 || a.Source != "file-height" || a.Samples != 8 || len(a.SamplePSNR) != 8 || len(a.SampleTimesSeconds) != 8 {
		t.Fatal("uncalibrated analysis guessed resolution or lost samples", a)
	}
	for i, time := range a.SampleTimesSeconds {
		if i > 0 && time <= a.SampleTimesSeconds[i-1] {
			t.Fatal("sample seeks did not spread over source", a.SampleTimesSeconds)
		}
	}
	a, e = Analyze(context.Background(), path, AnalyzeOptions{Override: 240})
	if e != nil || a.TubeLines != 240 || a.Source != "override" || a.Samples != 0 {
		t.Fatal(a, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := Analyze(ctx, "unopened", AnalyzeOptions{}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}

func TestActualGroupedCalibrationEvidence(t *testing.T) {
	// These minima come from 180 timestamp-spread FFmpeg-null reference
	// renders; the per-clip measurements are not part of this tree.
	cases := []CalibrationCase{
		{"dvd-upscale", 480, map[int]float64{240: 36.27, 288: 39.21, 480: 49.04}},
		{"hd-film", 720, map[int]float64{240: 30.49, 288: 33.31, 480: 39.39, 576: 41.56, 720: 44.88}},
		{"hd-animation", 720, map[int]float64{240: 26.96, 288: 29.09, 480: 36.32, 576: 39.63, 720: 44.26}},
	}
	threshold, e := Calibrate(cases, .5)
	if e != nil || threshold != 45.3 {
		t.Fatal(threshold, e)
	}
	for _, c := range cases {
		height := 1080
		want := 1080
		if c.Name == "dvd-upscale" {
			height, want = 576, 480
		}
		if c.Name == "hd-film" {
			height, want = 1040, 1040
		}
		d, _ := New(height, Options{ThresholdDB: threshold, Calibrated: true})
		for i := 0; i < 12; i++ {
			if e := d.ObservePSNR((float64(i)+.5)/12, c.WorstPSNR); e != nil {
				t.Fatal(e)
			}
		}
		if r := d.Result(); r.TubeLines != want {
			t.Fatal(c.Name, r)
		}
	}
}
