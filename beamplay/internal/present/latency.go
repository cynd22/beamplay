package present

import "errors"

// SubmissionLatency uses matching native frame IDs and CLOCK_MONOTONIC
// timestamps. QueuePresent return may follow hardware presentation; it is
// recorded separately and cannot replace the visible-stage timestamp.
func SubmissionLatency(f Feedback) (int64, error) {
	if f.Discarded || !f.HardwareClock || f.PresentID == 0 || f.SubmitNS <= 0 || f.SubmitReturnNS < f.SubmitNS || f.PresentCallNS < f.SubmitNS || f.TimestampNS < f.PresentCallNS {
		return 0, errors.New("present: matched hardware submission latency unavailable")
	}
	return f.TimestampNS - f.SubmitNS, nil
}

// WakeLatency is the wake chain of the refresh that rendered f: from the
// hardware scanout of the feedback that freed its slot to the render loop's
// begin, and to its vkQueuePresentKHR return. ok is false when any end is
// unknown (discarded/first-use slot, non-monotonic clock, fixture rows).
func WakeLatency(f Feedback) (toBegin, toPresent int64, ok bool) {
	if f.WakeScanoutNS <= 0 || f.RenderBeginNS <= 0 || f.PresentReturnNS < f.RenderBeginNS {
		return 0, 0, false
	}
	return f.RenderBeginNS - f.WakeScanoutNS, f.PresentReturnNS - f.WakeScanoutNS, true
}
