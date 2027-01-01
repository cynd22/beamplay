package gpu

import (
	"beamplay/internal/testenv"
	"testing"
)

// This exercises the same C selector and accounting helpers used by dispatch;
// fake busy slots cannot reset/read mapped GPU storage or create GPU objects.
func TestClampReadbackSaturationWithoutGPU(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	if ClampReadbackSlots != 16 {
		t.Fatalf("native ring capacity=%d", ClampReadbackSlots)
	}
	var unavailable uint32
	var feedback ClampFeedback
	for i := 0; i < ClampReadbackSlots; i++ {
		slot := clampAvailableSlot(unavailable)
		if slot != i {
			t.Fatalf("slot=%d want=%d", slot, i)
		}
		feedback = clampRecordedDispatch(feedback, slot, true)
		unavailable |= 1 << slot
	}
	if feedback.Submitted != 16 || feedback.Pending != 16 || feedback.Valid || feedback.Failed || feedback.ClampsSkipped != 0 {
		t.Fatalf("filled ring: %+v", feedback)
	}
	for i := 0; i < 1000; i++ {
		slot := clampAvailableSlot(unavailable)
		if slot != -1 {
			t.Fatalf("busy ring reused slot=%d", slot)
		}
		feedback = clampRecordedDispatch(feedback, slot, true)
	}
	if feedback.Submitted != 16 || feedback.Completed != 0 || feedback.Pending != 16 || feedback.ClampsSkipped != 1000 || feedback.Valid || feedback.Failed {
		t.Fatalf("saturated ring: %+v", feedback)
	}
	for slot := 0; slot < ClampReadbackSlots; slot++ {
		mask := unavailable &^ (1 << slot)
		if got := clampAvailableSlot(mask); got != slot {
			t.Fatalf("retired slot=%d selected=%d", slot, got)
		}
	}
	// Optional measurement disabled is distinct from an exhausted requested job.
	before := feedback
	feedback = clampRecordedDispatch(feedback, -1, false)
	if feedback != before {
		t.Fatalf("disabled measurement counted as skip: %+v", feedback)
	}
	// Completing every old job cannot certify jobs that were never measured.
	feedback.Completed = feedback.Submitted
	feedback = clampRecordedDispatch(feedback, -1, false)
	if feedback.Pending != 0 || feedback.Valid || feedback.Failed || feedback.ClampsSkipped != 1000 {
		t.Fatalf("partial coverage lost: %+v", feedback)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		slot := clampAvailableSlot(unavailable)
		feedback = clampRecordedDispatch(feedback, slot, true)
	}); allocs != 0 {
		t.Fatalf("saturation policy allocated %g Go objects", allocs)
	}
}
