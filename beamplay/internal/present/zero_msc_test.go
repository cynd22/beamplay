package present

import (
	"beamplay/internal/testenv"
	"encoding/json"
	"io"
	"os"
	"testing"
)

func recordedZeroMSCTrace(t *testing.T) []Feedback {
	t.Helper()
	f, err := os.Open("testdata/kwin-zero-msc.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var trace []Feedback
	decoder := json.NewDecoder(f)
	for {
		var feedback Feedback
		if err := decoder.Decode(&feedback); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatal(err)
		}
		trace = append(trace, feedback)
	}
	if len(trace) != 2 {
		t.Fatalf("recorded trace contains %d feedbacks, want 2", len(trace))
	}
	return trace
}

// Replays the exact zero-MSC failure recorded under KWin on the reference
// setup through the production feedback ingestion and qualification
// functions. None of these functions initialize SDL/Vulkan.
func TestRecordedZeroMSCReplayPreservesBatchAndLatency(t *testing.T) {
	trace := recordedZeroMSCTrace(t)
	w, err := NewWaylandClock(1)
	if err != nil {
		t.Fatal(err)
	}
	d := NativeDisplay{Clock: w}
	var events Events
	for _, f := range trace {
		d.observeFeedback(&events, f)
	}
	d.feedbackStatus(&events, true)
	if events.FeedbackFailed || !events.Presented || events.FeedbackCount != 2 || events.TimingReady || events.MeasuredHz != 0 || events.TargetMSC != 0 || events.Missed != 0 || events.TimingReason != TimingNoMSC {
		t.Fatalf("zero MSC became fatal or invented phase: %+v", events)
	}
	for i, want := range trace {
		if events.Feedbacks[i] != want {
			t.Fatalf("raw feedback %d lost: %+v", i, events.Feedbacks[i])
		}
		latency, err := SubmissionLatency(events.Feedbacks[i])
		if err != nil || latency != want.TimestampNS-want.SubmitNS {
			t.Fatalf("matching timestamp latency lost: %d %v", latency, err)
		}
	}
}

func TestWaylandZeroMSCKeepsUnqualifiedClockWithoutAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	w, _ := NewWaylandClock(1)
	f := recordedZeroMSCTrace(t)[0]
	if n := testing.AllocsPerRun(1000, func() {
		f.TimestampNS += int64(f.RefreshNS)
		f.PresentID++
		if err := w.Observe(f); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("zero-MSC feedback allocates: %g", n)
	}
	if hz, ready := w.RefreshHz(); ready || hz != 0 || w.TargetMSC() != 0 || w.Missed() != 0 {
		t.Fatalf("prediction or IDs were used as MSC: hz=%g ready=%t target=%d missed=%d", hz, ready, w.TargetMSC(), w.Missed())
	}
}

func qualifyWaylandClock(t *testing.T, w *WaylandClock, begin uint64) {
	t.Helper()
	for i := begin; i < begin+32; i++ {
		if err := w.Observe(Feedback{MSC: i, TimestampNS: 269990000000000 + int64(i)*4166701, RefreshNS: 4166701, HardwareClock: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ready := w.RefreshHz(); !ready {
		t.Fatal("valid counter failed to qualify")
	}
}

func TestWaylandZeroMSCInvalidatesReadyClockAndCanRequalify(t *testing.T) {
	w, _ := NewWaylandClock(1)
	qualifyWaylandClock(t, w, 100)
	d := NativeDisplay{Clock: w}
	var events Events
	d.observeFeedback(&events, recordedZeroMSCTrace(t)[0])
	d.feedbackStatus(&events, true)
	if events.TimingReady || events.FeedbackFailed || events.TargetMSC != 0 || events.TimingReason != TimingNoMSC {
		t.Fatalf("old phase survived zero counter: %+v", events)
	}
	qualifyWaylandClock(t, w, 1000)
	events = Events{}
	d.feedbackStatus(&events, true)
	if !events.TimingReady || events.TimingReason != "" || events.TargetMSC != 1032 {
		t.Fatalf("real counter did not requalify: %+v", events)
	}
}

func TestWaylandMissedCountRemainsCumulativeAcrossUnavailableCounter(t *testing.T) {
	w, _ := NewWaylandClock(1)
	qualifyWaylandClock(t, w, 100)
	observe := func(msc uint64) {
		t.Helper()
		if err := w.Observe(Feedback{MSC: msc, TimestampNS: 269990000000000 + int64(msc)*4166701, HardwareClock: true}); err != nil {
			t.Fatal(err)
		}
	}
	observe(135)
	if w.Missed() != 3 {
		t.Fatal(w.Missed())
	}
	if err := w.Observe(recordedZeroMSCTrace(t)[0]); err != nil {
		t.Fatal(err)
	}
	qualifyWaylandClock(t, w, 1000)
	observe(1035)
	if w.Missed() != 6 {
		t.Fatalf("requalification hid new missed presents: %d", w.Missed())
	}
}

func TestInvalidTimingAndMissingLatencyNeverTruncateFeedbackBatch(t *testing.T) {
	for _, kind := range []string{"duplicate MSC", "reversed MSC", "duplicate timestamp", "software timestamp", "missing submit timing"} {
		t.Run(kind, func(t *testing.T) {
			w, _ := NewWaylandClock(1)
			qualifyWaylandClock(t, w, 100)
			d := NativeDisplay{Clock: w}
			bad := Feedback{MSC: 132, TimestampNS: 269990000000000 + 132*4166701, RefreshNS: 4166701, HardwareClock: true}
			switch kind {
			case "duplicate MSC":
				bad.MSC = 131
			case "reversed MSC":
				bad.MSC = 130
			case "duplicate timestamp":
				bad.TimestampNS -= 4166701
			case "software timestamp":
				bad.HardwareClock = false
			}
			var events Events
			d.observeFeedback(&events, bad)
			d.observeFeedback(&events, Feedback{Discarded: true, PresentID: 999})
			d.feedbackStatus(&events, true)
			if events.FeedbackCount != 2 || events.Feedbacks[0] != bad || events.Feedbacks[1].PresentID != 999 {
				t.Fatalf("diagnostic failure truncated batch: %+v", events)
			}
			if kind == "missing submit timing" {
				// Latency completeness has no bearing on hardware phase eligibility.
				if events.FeedbackFailed || !events.TimingReady {
					t.Fatalf("diagnostic timestamps gated rendering: %+v", events)
				}
			} else if !events.FeedbackFailed || events.TimingReady || events.TargetMSC != 0 {
				t.Fatalf("bad phase remained eligible: %+v", events)
			}
		})
	}
}
