package present

import "testing"

// This runs native feedback ingestion without constructing a window or GPU.
func TestNativeHardwareVblankQualificationKeepsRawZeroMSC(t *testing.T) {
	for _, source := range []string{"kernel-drm", "hardware-timestamp"} {
		t.Run(source, func(t *testing.T) {
			clock, err := NewVblankClock(4166701)
			if err != nil {
				t.Fatal(err)
			}
			d := NativeDisplay{Clock: clock}
			var e Events
			for i := uint64(1); i <= 40; i++ {
				f := Feedback{TimestampNS: 1000000000 + int64(i)*4166701, RefreshNS: 4166701, HardwareClock: true, VSync: true, PresentID: i}
				if source == "kernel-drm" {
					f.RecoveredMSC = 20000000 + i
				}
				e = Events{}
				d.observeFeedback(&e, f)
				d.feedbackStatus(&e, true)
				if e.Feedback.MSC != 0 || e.FeedbackFailed {
					t.Fatalf("raw feedback changed: %+v", e)
				}
			}
			if !e.TimingReady || e.TargetMSC == 0 || e.PhaseSource != source || e.Feedback.VblankIndex != e.TargetMSC-1 {
				t.Fatalf("not qualified: %+v", e)
			}
			d.observeFeedback(&e, Feedback{TimestampNS: 2000000000, RefreshNS: 16683350, HardwareClock: true, VSync: true})
			d.feedbackStatus(&e, true)
			if e.TimingReady || !e.PropertiesChanged || !e.FeedbackFailed || !clock.WrongOutput() {
				t.Fatalf("wrong output not latched: %+v", e)
			}
		})
	}
}

func TestNativeHardwareDiscontinuityIsRecoverable(t *testing.T) {
	c, _ := NewVblankClock(4166701)
	d := NativeDisplay{Clock: c}
	for i := int64(1); i <= 40; i++ {
		var e Events
		d.observeFeedback(&e, Feedback{TimestampNS: 1000000000 + i*4166701, RefreshNS: 4166701, HardwareClock: true, VSync: true})
	}
	var e Events
	d.observeFeedback(&e, Feedback{TimestampNS: 1000000000 + 41*4166701 + 2000000, RefreshNS: 4166701, HardwareClock: true, VSync: true})
	d.feedbackStatus(&e, true)
	if e.FeedbackFailed || e.TimingReady || !e.Feedback.Discontinuity || e.Discontinuities != 1 {
		t.Fatalf("fatal or hidden resync: %+v", e)
	}
}
