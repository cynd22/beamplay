package gpu

/*
#include "shim.h"
#include "priority_internal.h"
*/
import "C"
import "fmt"

// ParsePriority accepts an empty value for callers using zero-value Options.
// Config files use the explicit spelling "default".
func ParsePriority(value string) (int, error) {
	switch value {
	case "", "default":
		return int(C.BP_GPU_PRIORITY_DEFAULT), nil
	case "high":
		return int(C.BP_GPU_PRIORITY_HIGH), nil
	case "realtime":
		return int(C.BP_GPU_PRIORITY_REALTIME), nil
	default:
		return 0, fmt.Errorf("gpu_priority must be default, high or realtime (got %q)", value)
	}
}

// PriorityStatus reports startup negotiation. Vulkan has no readback API for
// an existing queue's priority. Granted high/realtime means strict acceptance
// with CAP_SYS_NICE; any unverifiable success is discarded and retried at default.
type PriorityStatus struct {
	Requested, Granted, Reason    string
	Attempted, Strict, CapSysNice bool
	VulkanResult                  int
}

func (d *Device) PriorityStatus() PriorityStatus {
	r := C.bp_gpu_priority(d.handle)
	names := [...]string{"default", "high", "realtime"}
	return PriorityStatus{Requested: names[int(r.requested)], Granted: names[int(r.granted)],
		Reason: C.GoString(r.reason), Attempted: r.attempted != 0, Strict: r.strict != 0,
		CapSysNice: r.cap_sys_nice != 0, VulkanResult: int(r.result)}
}
func HasSysNice() bool             { return C.bp_gpu_has_sys_nice() != 0 }
func testPriorityNegotiation() int { return int(C.bp_test_gpu_priority()) }

// QueuePriorityFamily is advertised support for the current process. Permission
// can affect the list: it does not prove a distinct hardware graphics pipe.
type QueuePriorityFamily struct {
	Flags, Queues uint32
	Priorities    []string
}

func (d *Device) QueuePriorities() (families []QueuePriorityFamily, strictSupported bool, err error) {
	var strict C.int
	n := C.bp_gpu_priority_families(d.handle, nil, 0, &strict)
	if n <= 0 {
		return nil, false, fmt.Errorf("cannot query GPU queue families")
	}
	native := make([]C.bp_gpu_priority_family, int(n))
	count := C.bp_gpu_priority_families(d.handle, &native[0], n, &strict)
	if count != n {
		return nil, false, fmt.Errorf("GPU queue-family query changed or failed")
	}
	for _, f := range native {
		family := QueuePriorityFamily{Flags: uint32(f.flags), Queues: uint32(f.queues)}
		for _, p := range f.priorities[:int(f.count)] {
			name := map[C.VkQueueGlobalPriorityKHR]string{
				C.VK_QUEUE_GLOBAL_PRIORITY_LOW_KHR: "low", C.VK_QUEUE_GLOBAL_PRIORITY_MEDIUM_KHR: "medium",
				C.VK_QUEUE_GLOBAL_PRIORITY_HIGH_KHR: "high", C.VK_QUEUE_GLOBAL_PRIORITY_REALTIME_KHR: "realtime",
			}[p]
			if name == "" {
				name = fmt.Sprintf("unknown(%d)", p)
			}
			family.Priorities = append(family.Priorities, name)
		}
		families = append(families, family)
	}
	return families, strict != 0, nil
}
