package present

import (
	"testing"

	"beamplay/internal/testenv"
)

// Every other offscreen test draws without the display's queue hooks. When
// libplacebo 7.387 began fetching queues with vkGetDeviceQueue2, the hooks
// refused its first submit and no film could play, while all of them passed.
func TestLibplaceboDrawsThroughQueueHooks(t *testing.T) {
	testenv.RequireGPU(t)
	switch testHookedDevice() {
	case -1:
		t.Fatal("no Vulkan device")
	case 0:
		t.Fatal("libplacebo's work was refused by the display's queue hooks")
	}
}
