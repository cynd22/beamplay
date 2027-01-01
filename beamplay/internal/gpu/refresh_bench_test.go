package gpu

import (
	"beamplay/internal/testenv"
	"runtime"
	"syscall"
	"testing"
)

// BenchmarkTextureRebind measures only the render-thread wrapper update,
// excluding allocation, NativeHandle lookup and GPU drawing.
func BenchmarkTextureRebind(b *testing.B) {
	testenv.RequireGPU(b)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := New()
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestDevice(d)
	source, err := d.NewTexture(16, 8, 16)
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestTexture(d, source)
	handle := source.NativeHandle()
	target, err := d.WrapTexture(handle)
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestTexture(d, target)
	b.ReportAllocs()
	for b.Loop() {
		if err := target.Rebind(handle); err != nil {
			b.Fatal(err)
		}
	}
}

// Tiny targets keep GPU execution short so this measures steady dispatch
// setup, including cgo, libplacebo shader assembly and queue submission.
// It is not a 4K GPU throughput measurement.
func BenchmarkRefreshSetup(b *testing.B) {
	testenv.RequireGPU(b)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := New()
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestDevice(d)
	source, err := d.NewTexture(16, 8, 16)
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestTexture(d, source)
	target, err := d.NewTexture(16, 8, 16)
	if err != nil {
		b.Fatal(err)
	}
	defer closeTestTexture(d, target)
	source.Clear(.2, .4, .6, 1)
	p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Encode: true, SlotNits: 300, PeakNits: 1000, ReferenceNits: 203}
	for range 10 {
		if err := d.Refresh(target, source, source, source, p); err != nil {
			b.Fatal(err)
		}
	}
	d.Finish()
	b.ReportAllocs()
	cpuTime := func() int64 {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &usage); err != nil {
			b.Fatal(err)
		}
		return usage.Utime.Nano() + usage.Stime.Nano()
	}
	startCPU := cpuTime()
	for b.Loop() {
		p.Phase += .2
		if p.Phase >= 1 {
			p.Phase = 0
		}
		if err := d.Refresh(target, source, source, source, p); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(cpuTime()-startCPU)/float64(b.N), "thread-ns/op")
	d.Finish()
}
