package gpu

import (
	"beamplay/internal/testenv"
	"runtime"
	"testing"
)

// Exceed the native calibration upload's 31 MB, crossing the old backend's
// 1 MB transfer-queue threshold and many 64 kB CmdUpdateBuffer chunks.
func TestLargeImmutableHostStagingUpload(t *testing.T) {
	if testing.Short() {
		t.Skip("serial offscreen Vulkan upload proof; run it on its own")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(d) })
	if !d.Diagnostics().ValidationEnabled {
		t.Fatal("core/sync validation unavailable")
	}
	const w, h = 3840, 2160
	tex := texture(t, d, w, h, 32)
	pixels := make([]float32, w*h*4)
	for i := range pixels {
		pixels[i] = float32(i%1024) / 1024
	}
	for repeat := 0; repeat < 2; repeat++ {
		for i := range pixels {
			pixels[i] = float32((i+repeat*37)%1024) / 1024
		}
		if err := tex.UploadRGBA(pixels); err != nil {
			t.Fatal(err)
		}
		got, err := tex.Readback()
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range got {
			if v != pixels[i] {
				t.Fatalf("upload %d component %d: %g != %g", repeat, i, v, pixels[i])
			}
		}
	}
	if d.Failed() || d.Diagnostics().ValidationErrors != 0 {
		t.Fatal("upload validation/device failure", d.Diagnostics())
	}
}
