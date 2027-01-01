package gpu

import (
	"beamplay/internal/testenv"
	"testing"
)

func TestSafeCloseDoesNotCertifyAnUnprovenNilHandle(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	var empty Device
	if !empty.CloseSafely() {
		t.Fatal("never-created device retained a parent")
	}
	retained := &Device{unprovenClose: true}
	retained.Close()
	if retained.CloseSafely() {
		t.Fatal("nil Go handle incorrectly certified quarantined native owners")
	}
	if allocs := testing.AllocsPerRun(1000, func() { retained.CloseSafely() }); allocs != 0 {
		t.Fatalf("retained close allocated %g", allocs)
	}
}

// Run this offscreen only after the serial hang soak. No display owner is
// created; an owned headless Vulkan context stands in for the borrowed parent.
func TestBorrowedSafeCloseRequiresExposedTextureRetirement(t *testing.T) {
	if testing.Short() {
		t.Skip("serial headless GPU retirement proof")
	}
	testenv.RequireGPU(t)
	parent, err := NewWithOptions(Options{Validation: true, DisableVideo: true})
	if err != nil {
		t.Fatal(err)
	}
	completed := false
	defer func() {
		if completed && !parent.Failed() {
			closeTestDevice(parent)
		} else {
			retainTestNative(parent)
		}
	}()
	leaf, err := NewBorrowed(parent.NativeHandle())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if leaf.handle != nil {
			closeTestDevice(leaf)
		}
	}()
	texture, err := leaf.NewTexture(16, 16, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if texture.handle != nil {
			closeTestTexture(leaf, texture)
		}
	}()
	if leaf.CloseSafely() || leaf.handle == nil {
		t.Fatal("live texture authorized parent teardown or lost its leaf owner")
	}
	texture.Clear(.25, .25, .25, 1)
	pixels, err := texture.Readback()
	if err != nil || pixels[0] != .25 {
		t.Fatal("rejected close invalidated the texture:", err)
	}
	texture.Close()
	if !leaf.CloseSafely() || leaf.handle != nil || !leaf.CloseSafely() {
		t.Fatal("healthy native retirement was not reported or was not idempotent")
	}
	if parent.Failed() || parent.Diagnostics().ValidationErrors != 0 {
		t.Fatal("borrowed leaf retirement damaged its Vulkan parent")
	}
	completed = true
}
