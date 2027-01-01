package gpu

import (
	"beamplay/internal/testenv"
	"testing"
	"unsafe"
)

// No Vulkan device is created. Closed handles exercise the same early failure
// gates that prevent a lost device from dereferencing textures or frames.
func TestFailedDeviceStopsWithoutGPUOrGoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := &Device{}
	target := &Texture{Width: 8, Height: 8, Bits: 16}
	source := &Texture{Width: 8, Height: 8, Bits: 16}
	params := RefreshParameters{Gain: 1, SlotNits: 100, PeakNits: 400, CountClamps: true}
	if !d.Failed() || d.ResetClamps() {
		t.Fatal("closed/failed device did not reject reset")
	}
	feedback := d.PollClamps()
	if !feedback.Failed || feedback.Valid {
		t.Fatalf("failed feedback is trusted: %+v", feedback)
	}
	var sentinel byte
	if err := d.RenderAVFrame(target, unsafe.Pointer(&sentinel), 0, 0, 8, 8); err != ErrDeviceLost {
		t.Fatalf("failed picture render returned %v", err)
	}
	if err := d.ScanlineRect(target, source, 0, 0, 8, 1, .32); err != ErrDeviceLost {
		t.Fatalf("failed scanline render returned %v", err)
	}
	var err error
	allocs := testing.AllocsPerRun(1000, func() {
		err = d.Refresh(target, source, source, source, params)
		d.PollClamps()
		d.Failed()
		d.Finish()
		d.GPUTimeNS()
		d.Diagnostics()
		d.FrameLeasePhase()
		d.LastRefreshObjectWaitNS()
	})
	if err != ErrDeviceLost || allocs != 0 || d.GPUTimeNS() != 0 {
		t.Fatalf("failure did not terminate allocation-free: err=%v allocs=%g", err, allocs)
	}
	if f := d.PollClamps(); !f.Failed || f.Valid || f.Submitted != 0 {
		t.Fatalf("failed device trusted/submitted work: %+v", f)
	}
	if d.FrameLeasePhase() != FrameLeaseNone {
		t.Fatal("closed device exposed native frame ownership")
	}
}
