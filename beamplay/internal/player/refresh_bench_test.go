package player

import (
	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"context"
	"runtime"
	"syscall"
	"testing"
)

// A submit sink excludes window creation, presentation waits and pixel
// readback. The real renderLoop.present still records the beam pass.
type benchmarkSubmit struct{ present.Display }

func (*benchmarkSubmit) Submit() error { return nil }

func BenchmarkPresentHiddenOverlay(b *testing.B) {
	testenv.RequireGPU(b)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	source, err := d.NewTexture(16, 8, 16)
	if err != nil {
		b.Fatal(err)
	}
	defer source.Close()
	target, err := d.NewTexture(16, 8, 16)
	if err != nil {
		b.Fatal(err)
	}
	defer target.Close()
	source.Clear(.2, .4, .6, 1)
	r := &NativeRenderer{Config: config.Default(), Display: &benchmarkSubmit{}}
	r.Config.ReferenceNits, r.Config.PeakNits = 203, 1000
	p := &pictureState{}
	p.slots[0].texture = source
	l := renderLoop{r: r, d: d, p: p, target: target, ctx: context.Background(), params: gpu.RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Encode: true, SlotNits: 300, PeakNits: 1000, ReferenceNits: 203}}
	s := &Snapshot{}
	light := budget.Result{CeilingNits: 950}
	for range 10 {
		if _, _, ok := l.present(s, false, light); !ok {
			b.Fatal("present failed")
		}
	}
	d.Finish()
	cpuTime := func() int64 {
		var r syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &r); err != nil {
			b.Fatal(err)
		}
		return r.Utime.Nano() + r.Stime.Nano()
	}
	b.ReportAllocs()
	start := cpuTime()
	for b.Loop() {
		if _, _, ok := l.present(s, false, light); !ok {
			b.Fatal("present failed")
		}
	}
	b.ReportMetric(float64(cpuTime()-start)/float64(b.N), "thread-ns/op")
	d.Finish()
}
