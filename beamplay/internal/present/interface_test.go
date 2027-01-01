package present

import (
	"beamplay/internal/testenv"
	"testing"
	"time"
)

// dispatchDisplay isolates Go dispatch from native/GPU work. The embedded
// interface supplies the unused cold methods; every method exercised below
// has a concrete implementation with no allocations of its own.
type dispatchDisplay struct {
	Display
	frame NativeFrame
	calls uint64
}

func (d *dispatchDisplay) BeginAt(int64, uint64) (NativeFrame, error)       { d.calls++; return d.frame, nil }
func (d *dispatchDisplay) Submit() error                                    { d.calls++; return nil }
func (d *dispatchDisplay) AbortFrame() error                                { d.calls++; return nil }
func (d *dispatchDisplay) WaitFeedback(time.Duration) (bool, error)         { d.calls++; return true, nil }
func (d *dispatchDisplay) Overlay(NativeFrame, *[192]uint32, float32) error { d.calls++; return nil }
func (d *dispatchDisplay) EndRenderThread()                                 { d.calls++ }

// Keep the interface argument opaque to the compiler: the production
// renderer receives a Display at runtime too, so devirtualizing a local
// concrete stub would not measure the dispatch this change introduces.
//
//go:noinline
func displayRefreshCalls(d Display, glyphs *[192]uint32) {
	frame, _ := d.BeginAt(1, 1)
	d.Overlay(frame, glyphs, .1)
	d.Submit()
	d.WaitFeedback(FeedbackWait)
	d.AbortFrame()
	d.EndRenderThread()
}
func TestDisplayDispatchDoesNotAllocate(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := &dispatchDisplay{}
	glyphs := new([192]uint32)
	if n := testing.AllocsPerRun(1000, func() { displayRefreshCalls(d, glyphs) }); n != 0 {
		t.Fatalf("Display calls allocated %g times per refresh", n)
	}
	if d.calls != 6*1001 {
		t.Fatalf("exercised %d calls, want %d", d.calls, 6*1001)
	}
}
func BenchmarkDisplayDispatch(b *testing.B) {
	d := &dispatchDisplay{}
	glyphs := new([192]uint32)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		displayRefreshCalls(d, glyphs)
	}
}
