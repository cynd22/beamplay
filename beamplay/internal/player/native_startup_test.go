package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"errors"
	"fmt"
	"runtime"
	"testing"
)

// Exercise partial startup using actual headless textures and the same cleanup
// as Run; no window or compositor is needed. Safe closure proves every texture
// retired before the borrowed device was released.
func TestRenderStartupFailuresReleaseGPU(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	parent, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	for _, tc := range []struct {
		name              string
		beginErr, flipped bool
		failAllocation    int
	}{
		{name: "begin", beginErr: true},
		{name: "flipped", flipped: true},
		{name: "slot 0", failAllocation: 1},
		{name: "slot 1", failAllocation: 2},
		{name: "slot 2", failAllocation: 3},
		{name: "halo 0", failAllocation: 4},
		{name: "halo 1", failAllocation: 5},
		{name: "halo 2", failAllocation: 6},
		{name: "wrap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := gpu.NewBorrowed(parent.NativeHandle())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			c := config.Default()
			c.Halation = .025
			r := &NativeRenderer{Config: c}
			status := make(chan Status, 8)
			l := renderLoop{r: r, status: status}
			allocations, aborts := 0, 0
			begin := func() (present.NativeFrame, error) {
				if tc.beginErr {
					return present.NativeFrame{}, errors.New("begin failed")
				}
				// Nil target fails WrapTexture after all six allocations.
				return present.NativeFrame{Width: 8, Height: 8, Flipped: tc.flipped}, nil
			}
			abort := func() error {
				aborts++
				// Device/allocated textures must still be alive when abort runs.
				x, e := d.NewTexture(1, 1, 16)
				if e != nil {
					t.Fatalf("device closed before abort: %v", e)
				}
				x.Close()
				for i := range l.p.slots {
					if x := l.p.slots[i].texture; x != nil {
						if _, e := x.PollIdle(); e != nil {
							t.Fatalf("slot closed before abort: %v", e)
						}
					}
				}
				return nil
			}
			alloc := func(w, h, bits int) (*gpu.Texture, error) {
				allocations++
				if allocations == tc.failAllocation {
					return nil, fmt.Errorf("allocation %d failed", allocations)
				}
				return d.NewTexture(w, h, bits)
			}
			if l.openGPU(d, begin, abort, alloc) {
				t.Fatal("startup succeeded")
			}
			if !r.SafeToClose() || !d.CloseSafely() {
				t.Fatal("startup leaked GPU resources")
			}
			wantAborts := 1
			if tc.beginErr {
				wantAborts = 0
			}
			if aborts != wantAborts {
				t.Fatalf("aborts=%d want=%d", aborts, wantAborts)
			}
			select {
			case s := <-status:
				if !s.Fatal {
					t.Fatalf("not fatal: %+v", s)
				}
			default:
				t.Fatal("startup failure was not reported")
			}
		})
	}
}

func TestRenderStartupAbortFailureRetainsGPU(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := &NativeRenderer{Config: config.Default()}
	l := renderLoop{r: r, status: make(chan Status, 8)}
	begin := func() (present.NativeFrame, error) { return present.NativeFrame{Width: 8, Height: 8}, nil }
	if l.openGPU(d, begin, func() error { return errors.New("abort failed") }, d.NewTexture) {
		t.Fatal("nil target accepted")
	}
	if r.SafeToClose() || d.CloseSafely() {
		t.Fatal("failed abort authorized teardown")
	}
	// A later successful abort can release the retained resources.
	l.closeGPU(func() error { return nil })
	if !r.SafeToClose() {
		t.Fatal("retry did not release retained textures")
	}
}

func TestRenderStartupSuccessKeepsResourcesUntilClose(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	parent, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	target, err := parent.NewTexture(8, 8, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	d, err := gpu.NewBorrowed(parent.NativeHandle())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := &NativeRenderer{Config: config.Default()}
	l := renderLoop{r: r, status: make(chan Status, 8)}
	aborts := 0
	begin := func() (present.NativeFrame, error) {
		return present.NativeFrame{Width: 8, Height: 8, Texture: target.NativeHandle()}, nil
	}
	abort := func() error { aborts++; return nil }
	if !l.openGPU(d, begin, abort, d.NewTexture) {
		t.Fatal("startup failed")
	}
	if aborts != 0 || r.SafeToClose() || d.CloseSafely() {
		t.Fatal("successful startup released resources before Run could use them")
	}
	l.closeGPU(abort)
	if aborts != 1 || !r.SafeToClose() {
		t.Fatal("normal teardown did not release startup resources")
	}
}
