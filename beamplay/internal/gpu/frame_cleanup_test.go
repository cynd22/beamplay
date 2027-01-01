package gpu

import (
	"beamplay/internal/media"
	"sync"
)

// Faulting GPU tests must retain original decoder owners too: skipping native
// libplacebo destruction alone leaves Go finalizers able to free their pools.
var retainedTestNative struct {
	sync.Mutex
	objects []any
}

func retainTestNative(object any) {
	retainedTestNative.Lock()
	retainedTestNative.objects = append(retainedTestNative.objects, object)
	retainedTestNative.Unlock()
}

func testGPURetained(d *Device) bool {
	// Some ownership proofs intentionally close the Go device owner first.
	// That is healthy when no mapping was pending before the explicit close.
	return d != nil && d.handle != nil && (d.Failed() || d.Diagnostics().PendingFrame)
}

func closeTestFrame(d *Device, f *media.Frame) {
	if testGPURetained(d) {
		f.Quarantine()
	} else {
		f.Close()
	}
}
func closeTestDecoder(d *Device, decoder *media.Decoder) {
	if testGPURetained(d) {
		decoder.Quarantine()
	} else {
		decoder.Close()
	}
}
func closeTestDevice(d *Device) {
	if testGPURetained(d) {
		retainTestNative(d)
	} else {
		d.Close()
	}
}
func closeTestTexture(d *Device, t *Texture) {
	if testGPURetained(d) {
		retainTestNative(t)
	} else {
		t.Close()
	}
}
