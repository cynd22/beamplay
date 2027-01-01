package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/testenv"
	"runtime"
	"testing"
)

// The look warm-up compiles every look pipeline without error.
func TestWarmLook(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := warmLook(d); err != nil {
		t.Fatal(err)
	}
}
