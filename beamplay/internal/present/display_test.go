package present

import (
	"math"
	"testing"
)

// These tests intentionally never call OpenNative, Show, Begin, or Submit.
func TestNativeOptionsWithoutInitializingSDL(t *testing.T) {
	good := NativeOptions{Output: "DP-1", Width: 1280, Height: 720, ReferenceNits: 270, PeakNits: 400}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, priority := range []string{"", "default", "high", "realtime"} {
		o := good
		o.GPUPriority = priority
		if err := o.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		o := good
		switch i {
		case 0:
			o.Output = ""
		case 1:
			o.ReferenceNits = 0
		case 2:
			o.Width = 0
		case 4:
			o.GPUPriority = "invalid"
		case 3:
			o.PeakNits = math.NaN()
		}
		if o.Validate() == nil {
			t.Fatal("unsafe display options", o)
		}
	}
}
func TestWaylandTraceAdapter(t *testing.T) {
	w, err := NewWaylandClock(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewWaylandClock(0); err == nil {
		t.Fatal("non-monotonic clock")
	}
	const period = uint64(4166667)
	for i := uint64(1); i <= 1000; i++ {
		if i == 300 || i == 301 {
			continue
		}
		ns := i * period
		if err := w.ObserveWords(0, uint32(ns/1000000000), uint32(ns%1000000000), uint32(period), 0, uint32(i), 2); err != nil {
			t.Fatal(err)
		}
	}
	if hz, ok := w.RefreshHz(); !ok || math.Abs(hz-1e9/float64(period)) > 1e-9 || w.Missed() != 2 {
		t.Fatal(hz, ok, w.Missed())
	}
}

func TestPhysicalPixelGeometryWithoutNativeInitialization(t *testing.T) {
	if !testPixelGeometry() {
		t.Fatal("startup density or post-start change detection failed")
	}
}

func TestStartupGeometrySettlesWithoutNativeInitialization(t *testing.T) {
	if !testStartupGeometry() {
		t.Fatal("shown window and stable positive physical extent were not required")
	}
}
