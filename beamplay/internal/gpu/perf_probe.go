//go:build perfprobe

package gpu

/*
#cgo CFLAGS: -DBP_PERF_PROBE=1
#include <stdlib.h>
#include "perf_probe.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// PerfSample records an outermost object-lock acquisition. Holds are wall
// times including scheduling delay. The probe itself adds timing overhead.
type PerfSample struct {
	Site                    string
	BeginNS, WaitNS, HoldNS uint64
}

func PerfProbeReset() { C.bp_perf_reset() }

// PerfProbeDrain disables recording and returns all retained samples. Call
// after the measured interval; it allocates and copies outside that interval.
func PerfProbeDrain() ([]PerfSample, uint64) {
	const capacity = 200000
	buffer := C.malloc(C.size_t(capacity) * C.size_t(C.sizeof_bp_perf_sample))
	if buffer == nil {
		panic("perf probe allocation failed")
	}
	defer C.free(buffer)
	var dropped C.uint64_t
	n := C.bp_perf_drain((*C.bp_perf_sample)(buffer), capacity, &dropped)
	rows := unsafe.Slice((*C.bp_perf_sample)(buffer), int(n))
	out := make([]PerfSample, len(rows))
	for i, row := range rows {
		out[i] = PerfSample{C.GoString(row.site), uint64(row.begin_ns), uint64(row.wait_ns), uint64(row.hold_ns)}
	}
	return out, uint64(dropped)
}

func (d *Device) PerfFormats() string { return C.GoString(C.bp_perf_formats(d.NativeHandle())) }

// PerfTarget allocates a ten-bit UNORM offscreen target for cost measurements.
// It has no float Readback API and is never used by the normal player.
func (d *Device) PerfTarget(w, h int) (*Texture, error) {
	p := C.bp_perf_target(d.handle, C.int(w), C.int(h))
	if p == nil {
		return nil, errors.New("no offscreen RGB10A2 target")
	}
	return &Texture{handle: p, device: d, Width: w, Height: h, Bits: 10}, nil
}
