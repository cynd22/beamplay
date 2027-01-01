package picture

import (
	"beamplay/internal/gpu"
	"context"
	"errors"
	"time"
	"unsafe"
)

// RenderAV maps and renders one source frame into target and returns once
// the GPU has finished with it. It waits on completion fences (Wait,
// outside the GPU-object lock) instead of the C compatibility loop, which
// polled under that lock every 250 us for up to 5 s and ignored Esc. The
// 5 s bound stays; on Esc the in-flight render gets LeaseDrain to retire
// so its mapping is released before the device closes.
//
// deband (zero: off) debands the source inside the same render.
func RenderAV(ctx context.Context, d *gpu.Device, target *gpu.Texture, frame unsafe.Pointer, left, top, width, height int, overlay *gpu.Overlay, deband gpu.Deband) error {
	lease, err := d.BeginAVFrameDeband(target, frame, left, top, width, height, overlay, deband)
	if err != nil {
		return err
	}
	wait, stop := context.WithTimeout(ctx, leaseTimeout)
	defer stop()
	if err = Wait(wait, d, lease.Poll); err == nil || !errors.Is(err, wait.Err()) {
		return err
	}
	if ctx.Err() == nil {
		return gpu.ErrGPUCompletionTimeout
	}
	drain, stopDrain := context.WithTimeout(context.Background(), LeaseDrain)
	defer stopDrain()
	Wait(drain, d, lease.Poll)
	return ctx.Err()
}

// Wait returns once poll reports idle. While it isn't, the worker
// blocks in the driver on a completion fence (IdleMark/IdleWait, outside
// the GPU-object lock) in slices of idleSlice, so Esc stays prompt.
//
// A cancelled ctx is checked before each poll, so a cancelled wait always
// reports the cancellation, even when the GPU has already finished (checking
// after the poll made RenderAV's result depend on GPU speed).
// RenderAV's drain runs on its own uncancelled context, so the lease is
// still retired.
func Wait(ctx context.Context, d *gpu.Device, poll func() (bool, error)) error {
	for marks := 0; ; marks++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		ready, err := poll()
		if err != nil || ready {
			return err
		}
		if marks > 0 {
			// Still busy after everything submitted before the last mark
			// completed: not expected (only this worker writes the slot);
			// fall back to the old 1 ms poll rather than spin.
			time.Sleep(time.Millisecond)
		}
		if err := d.IdleMark(); err != nil {
			return err
		}
		for {
			done, err := d.IdleWait(idleSlice)
			if err != nil {
				return err
			}
			if done {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
}

const (
	// idleSlice bounds one blocking GPU-completion wait (cancellation).
	idleSlice = 5 * time.Millisecond
	// leaseTimeout is RenderAV's completion bound (the C path's 5 s);
	// LeaseDrain is how long Esc lets an in-flight render retire.
	leaseTimeout = 5 * time.Second
	LeaseDrain   = 500 * time.Millisecond
)
