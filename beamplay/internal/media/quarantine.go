package media

import (
	"errors"
	"runtime"
	"sync"
)

var ErrQuarantined = errors.New("media: GPU ownership unproven; decoder/frame retained until process exit")

var quarantinedNative struct {
	sync.Mutex
	objects []any
}

func retainNative(object any) {
	quarantinedNative.Lock()
	quarantinedNative.objects = append(quarantinedNative.objects, object)
	quarantinedNative.Unlock()
}

// Quarantine is fail-stop and irreversible. Call on the decoder owner only
// after a GPU fault/timeout with unresolved sampling or unmap work. Subsequent
// Close is a no-op, Next/Seek are rejected, and GC cannot free its pools.
func (d *Decoder) Quarantine() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quarantined {
		return
	}
	d.quarantined = true
	runtime.SetFinalizer(d, nil)
	retainNative(d)
}

// Quarantine preserves the original C frame in addition to libplacebo's clone
// and pool guard. It must not race Close or another owner of this Frame.
func (f *Frame) Quarantine() {
	if !f.quarantined.CompareAndSwap(false, true) {
		return
	}
	runtime.SetFinalizer(f, nil)
	retainNative(f)
}
