package gpu

import "testing"

func TestValidationClassifierWithoutGPU(t *testing.T) {
	for _, test := range []struct {
		message string
		want    bool
	}{
		{"vk vkQueueSubmit2(): WRITE_AFTER_WRITE hazard detected; no sufficient synchronization", true},
		{"vk WRITE_AFTER_READ hazard detected", true},
		{"vk READ_AFTER_WRITE hazard detected", true},
		{"vk READ_RACING_WRITE hazard detected", true},
		{"vk WRITE_RACING_READ hazard detected", true},
		{"vk WRITE_RACING_WRITE hazard detected", true},
		{"SYNC-HAZARD-WRITE-AFTER-WRITE", true},
		{"Unable to submit command buffer: VK_ERROR_VALIDATION_FAILED_EXT", true},
		{"The Vulkan spec states: VUID-vkCmdBeginVideoCodingKHR-slotIndex-07239", true},
		{"Validation Error: unknown error", true},
		{"WRITE_AFTER_WRITE shader identifier", false},
		{"ordinary shader error with no hazard code", false},
		{"[LUT hexadecimal payload]", false},
		{"", false},
	} {
		if got := validationMessage(test.message); got != test.want {
			t.Errorf("%q: got %t want %t", test.message, got, test.want)
		}
	}
}
