package gpu

import (
	"beamplay/shaders"
	"image"
	"image/color"
	"math"
	"os"
	"syscall"
	"testing"
	"time"
)

// Compare every bounded pass with pl_dispatch using the exact same shader.
// The second target format must fall back safely without replacing the first.
func TestBeamPassMatchesDispatch(t *testing.T) {
	d := device(t)
	s := specialFixture(t, d, 96, 64, true)
	patterns := [][3]int{{0, 1, 2}, {0, 0, 2}, {0, 1, 0}, {0, 1, 1}, {0, 0, 0}}
	for program, header := range []string{shaders.Header(), shaders.CommonBeamHeader(), shaders.DefaultGrilleHeader()} {
		baseline, err := NewBorrowedWithHeader(d.NativeHandle(), header)
		if err != nil {
			t.Fatal(err)
		}
		defer baseline.Close()
		for variant, indices := range patterns {
			q := s
			for i, j := range indices {
				q.fields[i] = s.fields[j]
				q.p.Halos[i] = s.halos[j]
			}
			for _, bits := range []int{32, 16} {
				q.out = texture(t, d, 96, 64, bits)
				for phase := range 10 {
					p := q.p
					p.Phase = float32(phase%5) / 5
					p.TemporalSeed = uint32(phase)
					if program == 0 && phase >= 5 {
						p.Beam = false
						p.Mask = false
						p.Encode = false
						p.HaloNits, p.HaloPeakNits = 0, 0
						p.Halos = [3]*Texture{}
					}
					if err := baseline.Refresh(q.out, q.fields[0], q.fields[1], q.fields[2], p); err != nil {
						t.Fatal(err)
					}
					a, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					if err := d.refresh(q.out, q.fields[0], q.fields[1], q.fields[2], p, program); err != nil {
						t.Fatal(err)
					}
					b, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					count := 0
					max := float64(0)
					for i := range a {
						if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
							count++
							max = math.Max(max, math.Abs(float64(a[i]-b[i])))
						}
					}
					if count > 0 {
						t.Fatalf("program=%d alias=%d bits=%d phase=%d changed=%d max=%g", program, variant, bits, phase, count, max)
					}
				}
			}
		}
		baseline.Close()
	}
}

// The usual interface fixtures use the generic beam. Exercise both
// specialized programs with the interface visible and with a live cursor.
func TestSpecializedBeamWithInterface(t *testing.T) {
	d := device(t)
	s := specialFixture(t, d, 96, 64, true)
	generic, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	defer generic.Close()
	draw := func(dev *Device, p RefreshParameters) []float32 {
		t.Helper()
		if err := dev.Refresh(s.out, s.fields[0], s.fields[1], s.fields[2], p); err != nil {
			t.Fatal(err)
		}
		pixels, err := s.out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		return pixels
	}
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, color.RGBA{64, 64, 64, 128})
	toggle := func(frame *image.RGBA) {
		t.Helper()
		for _, dev := range []*Device{d, generic} {
			if err := dev.SetInterface(frame); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, width := range []float32{3, 4} {
		p := s.p
		p.MaskSize = width
		for i, cursor := range []image.Point{{2, 8}, {32, 16}} {
			toggle(img)
			for _, dev := range []*Device{d, generic} {
				dev.SetInterfaceCursor(cursor, 2)
			}
			p.Phase, p.TemporalSeed = float32(i)*.4, uint32(i)
			compare := func(shown bool) {
				t.Helper()
				want, got := draw(generic, p), draw(d, p)
				for j := range want {
					if math.Float32bits(got[j]) != math.Float32bits(want[j]) {
						t.Fatalf("width=%g shown=%t cursor=%v component=%d: got %g want %g",
							width, shown, cursor, j, got[j], want[j])
					}
				}
			}
			compare(true)
			toggle(nil)
			compare(false)
		}
	}
}

func TestBeamPassCPUCost(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional compiled-pass cost")
	}
	d := device(t)
	s := specialFixture(t, d, 16, 8, false)
	baseline, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.DefaultGrilleHeader())
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Close()
	normal := func(i int) error { return s.draw(baseline, i) }
	direct := func(i int) error { return s.draw(d, i) }
	measure := func(draw func(int) error) float64 {
		for i := range 10 {
			if err := draw(i); err != nil {
				t.Fatal(err)
			}
		}
		d.Finish()
		var a, b syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &a); err != nil {
			t.Fatal(err)
		}
		for i := range 3000 {
			if err := draw(i); err != nil {
				t.Fatal(err)
			}
		}
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &b); err != nil {
			t.Fatal(err)
		}
		d.Finish()
		return float64(b.Utime.Nano()+b.Stime.Nano()-a.Utime.Nano()-a.Stime.Nano()) / 3000 / 1e3
	}
	measure(normal)
	measure(direct)
	for pair := range 5 {
		a, b := measure(normal), measure(direct)
		t.Logf("pair=%d dispatch/direct=%.3f/%.3f thread-us", pair+1, a, b)
	}
	for _, draw := range []func(int) error{normal, direct} {
		t.Logf("Go allocations %.0f", testing.AllocsPerRun(100, func() {
			if err := draw(0); err != nil {
				t.Fatal(err)
			}
		}))
	}
}

func TestBeamPassGPUCost(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional compiled-pass GPU cost")
	}
	d := device(t)
	baseline, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.DefaultGrilleHeader())
	if err != nil {
		t.Fatal(err)
	}
	defer baseline.Close()
	s := specialFixture(t, d, 3840, 2160, false)
	for _, history := range []struct {
		name    string
		indices [3]int
	}{{"distinct", [3]int{0, 1, 2}}, {"shared", [3]int{0, 0, 0}}, {"new-new-old", [3]int{0, 0, 1}}, {"new-old-old", [3]int{0, 1, 1}}} {
		q := s
		for i, j := range history.indices {
			q.fields[i] = s.fields[j]
			q.p.Halos[i] = s.halos[j]
		}
		for range 3 {
			specialCost(t, baseline, q)
			specialCost(t, d, q)
		}
		for pair := range 5 {
			a, ag := specialCost(t, baseline, q)
			b, bg := specialCost(t, d, q)
			t.Logf("history=%s pair=%d wall=%.6f/%.6f gpu=%.6f/%.6f ms", history.name, pair+1, a, b, ag, bg)
		}
	}
}

// One cold warmup per invocation; alternate before/after test binaries five
// times to measure compilation without confusing it with per-refresh CPU.
func TestBeamPassWarmupCost(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional compiled-pass warmup cost")
	}
	d := device(t)
	s := specialFixture(t, d, 48, 32, false)
	warm := func() time.Duration {
		start := time.Now()
		for _, count := range []bool{true, false} {
			for _, idx := range [][3]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}} {
				p := s.p
				p.CountClamps = count
				for i, j := range idx {
					p.Halos[i] = s.halos[j]
				}
				if err := d.WarmRefresh(s.out, s.fields[idx[0]], s.fields[idx[1]], s.fields[idx[2]], p); err != nil {
					t.Fatal(err)
				}
			}
		}
		d.Finish()
		return time.Since(start)
	}
	t.Logf("cold=%v repeated=%v", warm(), warm())
}

func TestBeamWarmOnlyRequestedCost(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional startup warm selection cost")
	}
	d := device(t)
	s := specialFixture(t, d, 48, 32, false)
	warm := func(dev *Device, counting bool) time.Duration {
		start := time.Now()
		for _, count := range []bool{true, false} {
			if count && !counting {
				continue
			}
			for _, idx := range [][3]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}} {
				p := s.p
				p.CountClamps = count
				for i, j := range idx {
					p.Halos[i] = s.halos[j]
				}
				if err := dev.WarmRefresh(s.out, s.fields[idx[0]], s.fields[idx[1]], s.fields[idx[2]], p); err != nil {
					t.Fatal(err)
				}
			}
		}
		dev.Finish()
		return time.Since(start)
	}
	// Prime process-wide compiler/driver initialization outside the paired
	// context warmups. Neither measured context has compiled a pass yet.
	warm(d, true)
	for pair := range 5 {
		var before *Device
		var err error
		if os.Getenv("BEAMPLAY_COST_ORIGINAL_WARM") == "1" {
			before, err = NewBorrowedWithHeader(d.NativeHandle(), shaders.Header())
		} else {
			before, err = NewBorrowed(d.NativeHandle())
		}
		if err != nil {
			t.Fatal(err)
		}
		after, err := NewBorrowed(d.NativeHandle())
		if err != nil {
			t.Fatal(err)
		}
		a, b := warm(before, true), warm(after, false)
		before.Close()
		after.Close()
		t.Logf("pair=%d original10=%t baseline/requested15=%v/%v", pair+1, os.Getenv("BEAMPLAY_COST_ORIGINAL_WARM") == "1", a, b)
	}
}
