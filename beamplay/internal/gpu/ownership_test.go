package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"runtime"
	"testing"
	"time"
)

// Run only as a short, serial offscreen diagnostic, by hand during GPU fault
// isolation, never alongside other GPU work.
func TestValidatedRetainedFrameOwnership(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: true, DisableVideo: true})
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := media.OpenWithOptions("../../../phase0/clips/t2_checker_1px.png", media.OpenOptions{Mode: media.Passthrough})
	if err != nil {
		closeTestDevice(d)
		t.Fatal(err)
	}
	frame, err := decoder.Next()
	if err != nil {
		closeTestDecoder(d, decoder)
		closeTestDevice(d)
		t.Fatal(err)
	}
	target, err := d.NewTexture(8, 8, 16)
	if err != nil {
		closeTestFrame(d, frame)
		closeTestDecoder(d, decoder)
		closeTestDevice(d)
		t.Fatal(err)
	}
	completed := false
	defer func() {
		// Never free pools or textures after a failed/pending source mapping.
		if completed {
			closeTestFrame(d, frame)
			closeTestDecoder(d, decoder)
			closeTestTexture(d, target)
			closeTestDevice(d)
		} else {
			frame.Quarantine()
			decoder.Quarantine()
			retainTestNative(target)
			retainTestNative(d)
		}
	}()
	lease, err := d.BeginAVFrame(target, frame.AVFrame(), 0, 0, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Diagnostics().PendingFrame {
		t.Fatal("source mapping disappeared before GPU retirement")
	}
	if _, err := d.BeginAVFrame(target, frame.AVFrame(), 0, 0, 8, 8); err != ErrFramePending {
		t.Fatalf("picture upload overwrote a pending mapping: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !completed && time.Now().Before(deadline) {
		completed, err = lease.Poll()
		if err != nil {
			t.Fatal(err)
		}
		if !completed {
			time.Sleep(100 * time.Microsecond)
		}
	}
	if !completed {
		t.Fatal("source mapping did not complete within the diagnostic deadline; retained")
	}
	runtime.KeepAlive(frame)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if idle, err := target.PollIdle(); err != nil || !idle {
		t.Fatalf("completed target still in use: idle=%t err=%v", idle, err)
	}
	diagnostics := d.Diagnostics()
	if diagnostics.PendingFrame || diagnostics.ValidationErrors != 0 || !diagnostics.ValidationEnabled || d.Failed() {
		t.Fatalf("unsafe retained-frame completion: %+v", diagnostics)
	}
	if allocations := testing.AllocsPerRun(100, func() { target.PollIdle(); d.Diagnostics() }); allocations != 0 {
		t.Fatalf("idle polling allocated %g Go objects", allocations)
	}
	t.Logf("source_mapping_completed_before_unmap=true diagnostics=%+v", diagnostics)
}
