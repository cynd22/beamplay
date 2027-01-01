package present

import (
	"runtime"
	"testing"
)

// Uses the real cgo call but exits before any window, swapchain or GPU work.
// The error path allocates its error text; compare the change in allocations
// to isolate the four output arguments shared with successful acquisitions.
func BenchmarkNativeBeginBoundary(b *testing.B) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := testClosingDisplay()
	b.ReportAllocs()
	for b.Loop() {
		_, err := d.BeginAt(1, 1)
		if err == nil {
			b.Fatal("closing display accepted acquisition")
		}
	}
}

func TestNativeBeginBoundaryAllocations(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := testClosingDisplay()
	if frame, err := d.BeginAt(1, 1); frame != (NativeFrame{}) || err == nil || err.Error() != "present: display is closing" {
		t.Fatalf("closing acquisition: frame=%+v err=%v", frame, err)
	}
	// Only error construction remains. Successful acquisition does not take
	// that path; this fixture deliberately does not create a real display.
	if n := testing.AllocsPerRun(1000, func() { _, _ = d.BeginAt(1, 1) }); n > 3 {
		t.Fatalf("native boundary allocated %g times, want at most three for the error", n)
	}
}
