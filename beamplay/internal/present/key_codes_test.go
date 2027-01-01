package present

import "testing"

// Control socket forwarding: off queues nothing; motion coalesces, names/mods
// map, full rings drop, and captured button timestamps survive buffering.
func TestInputRingForwarding(t *testing.T) {
	if !testInputRing() {
		t.Fatal("input ring forwarding misbehaved")
	}
}

func TestWindowChangeEventsIndependentOfInputForwarding(t *testing.T) {
	if !testWindowEvents() {
		t.Fatal("window changes lost their order, time or overflow count")
	}
}
