package gpu

/*
#include "shim.h"
*/
import "C"
import "runtime/cgo"

// SetSourceGate installs a picture-owner admission hook, before workers start.
// Clear it only after both workers join. No hook is installed in ordinary mode.
func (d *Device) SetSourceGate(gate func(int64) error) func() {
	h := cgo.NewHandle(gate)
	d.sourceGate = gate
	C.bp_set_source_gate(d.handle, C.uintptr_t(h))
	return func() { C.bp_set_source_gate(d.handle, 0); d.sourceGate = nil; h.Delete() }
}

//export bp_go_source_gate
func bp_go_source_gate(h C.uintptr_t) C.int {
	if cgo.Handle(h).Value().(func(int64) error)(300_000) != nil {
		return 0
	}
	return 1
}

// PacedRefreshSubmitNS is the timestamp immediately before the beam flush.
func (d *Device) PacedRefreshSubmitNS() int64 { return int64(C.bp_paced_refresh_submit_ns(d.handle)) }
