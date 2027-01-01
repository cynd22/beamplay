package gpu

import (
	"testing"
	"time"

	"beamplay/internal/testenv"
)

// Esc, a seek or a timeout leaves a completion mark unfinished, and the next
// wait marks again at once. That used to reset fences the GPU still held.
func TestMarkAfterAnUnfinishedWaitLeavesTheFencesAlone(t *testing.T) {
	testenv.RequireGPU(t)
	d, err := NewWithOptions(Options{Validation: true, DisableVideo: true})
	if err != nil {
		t.Skip(err)
	}
	defer d.Close()
	tex, err := d.NewTexture(2048, 2048, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer tex.Close()
	before := d.Diagnostics().ValidationErrors
	unfinished := 0
	for range 20 {
		for i := range 200 {
			tex.Clear(float32(i), 0, 0, 1)
		}
		if err := d.IdleMark(); err != nil {
			t.Fatal(err)
		}
		done, err := d.IdleWait(0)
		if err != nil {
			t.Fatal(err)
		}
		if !done {
			unfinished++
		}
		if err := d.IdleMark(); err != nil {
			t.Fatalf("second mark: %v (validation errors %d)", err, d.Diagnostics().ValidationErrors-before)
		}
		// The caller's loop: wait, look at the texture, mark again if busy.
		for range 1000 {
			if _, err := d.IdleWait(time.Second); err != nil {
				t.Fatal(err)
			}
			if idle, err := tex.PollIdle(); err != nil {
				t.Fatal(err)
			} else if idle {
				break
			}
			if err := d.IdleMark(); err != nil {
				t.Fatal(err)
			}
		}
		if idle, err := tex.PollIdle(); err != nil || !idle {
			t.Fatalf("never idle: %v", err)
		}
	}
	if unfinished == 0 {
		t.Skip("the GPU finished every round before the wait; nothing was tested")
	}
	if n := d.Diagnostics().ValidationErrors - before; n != 0 || d.Failed() {
		t.Fatalf("%d validation errors over %d unfinished waits, failed=%v", n, unfinished, d.Failed())
	}
}
