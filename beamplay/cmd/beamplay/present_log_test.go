package main

import (
	"beamplay/internal/player"
	"beamplay/internal/present"
	"bytes"
	"encoding/json"
	"testing"
)

func TestPresentLogRetainsEveryMatchedFeedbackInBatch(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, true)
	first := present.Feedback{PresentID: 1, MSC: 700, HardwareClock: true, SubmitNS: 10_000_000, SubmitReturnNS: 10_010_000, PresentCallNS: 10_100_000, TimestampNS: 16_000_000}
	second := first
	second.PresentID = 2
	second.MSC++
	second.SubmitNS = 17_000_000
	second.SubmitReturnNS = 17_010_000
	second.PresentCallNS = 17_100_000
	second.TimestampNS = 18_000_000
	e := present.Events{Presented: true, FeedbackCount: 2}
	e.Feedbacks[0], e.Feedbacks[1] = first, second
	p.record(e)
	close(p.rows)
	<-p.done
	decoder := json.NewDecoder(&buffer)
	for i, wanted := range []int64{6_000_000, 1_000_000} {
		var row presentLogRow
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row.Feedback.PresentID != uint64(i+1) || !row.LatencyAvailable || row.SubmissionToPresentNS != wanted || row.MaxSubmissionToPresentNS != 6_000_000 {
			t.Fatal(row)
		}
	}
}

func TestPresentLogKeepsLatencyWhenRefreshCounterUnavailable(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, true)
	f := present.Feedback{MSC: 0, PresentID: 1, HardwareClock: true, SubmitNS: 10_000_000, SubmitReturnNS: 10_010_000, PresentCallNS: 10_100_000, TimestampNS: 23_000_000, RefreshNS: 4166701}
	p.record(present.Events{Presented: true, Feedback: f, TimingReason: present.TimingNoMSC})
	close(p.rows)
	<-p.done
	var row presentLogRow
	if err := json.NewDecoder(&buffer).Decode(&row); err != nil {
		t.Fatal(err)
	}
	if !row.LatencyAvailable || row.SubmissionToPresentNS != 13_000_000 || row.TimingReady || row.TargetMSC != 0 || row.MeasuredHz != 0 || row.TimingReason != present.TimingNoMSC {
		t.Fatalf("missing MSC masked latency or phase qualification: %+v", row)
	}
}

func TestPhaseSourceAndBeamStateLogging(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, false)
	s := player.Snapshot{PhaseSource: "kernel-drm", TimingReady: true, WhiteNits: 40, MSC: 123}
	p.StateChanged(s)
	p.StateChanged(s)
	s.Beam = true
	p.StateChanged(s)
	f := present.Feedback{TimestampNS: 1000000000, HardwareClock: true, VSync: true, Discontinuity: true, PhaseSource: "hardware-timestamp", VblankIndex: 124}
	p.record(present.Events{Presented: true, Feedback: f, PhaseSource: "hardware-timestamp", Discontinuities: 1})
	close(p.rows)
	<-p.done
	decoder := json.NewDecoder(&buffer)
	for i := 0; i < 3; i++ {
		var row presentLogRow
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if row.Event != "display_state" || row.Beam != (i == 1) || row.WhiteNits != 40 || row.PhaseSource != "kernel-drm" {
				t.Fatal(row)
			}
		} else if !row.Feedback.Discontinuity || row.Discontinuities != 1 || !row.Beam || row.WhiteNits != 40 {
			t.Fatal(row)
		}
	}
}

func TestPresentLogPauseOnlyOnStateChanges(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, true)
	s := player.Snapshot{Beam: true, TimingReady: true}
	p.StateChanged(s)
	if allocs := testing.AllocsPerRun(100, func() { p.StateChanged(s) }); allocs != 0 {
		t.Fatalf("unchanged state allocated %g times", allocs)
	}
	s.Paused = true
	p.StateChanged(s)
	p.StateChanged(s)
	s.Paused = false
	p.StateChanged(s)
	p.record(present.Events{Presented: true, Feedback: present.Feedback{TimestampNS: present.MonotonicNS()}})
	close(p.rows)
	<-p.done
	decoder := json.NewDecoder(&buffer)
	var events []string
	var previousNS int64
	for decoder.More() {
		var row map[string]any
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		event := row["event"].(string)
		if event == "display_state" {
			paused, ok := row["Paused"].(bool)
			if !ok || paused != (len(events) == 1) {
				t.Fatalf("pause/resume state missing: %v", row)
			}
			ns := int64(row["StateTimestampNS"].(float64))
			if ns <= 0 || ns < previousNS {
				t.Fatalf("state time %d after %d", ns, previousNS)
			}
			previousNS = ns
		} else if _, ok := row["Paused"]; ok {
			t.Fatalf("pause field on per-present row: %v", row)
		} else if _, ok := row["StateTimestampNS"]; ok {
			t.Fatalf("state time on per-present row: %v", row)
		}
		events = append(events, event)
	}
	if len(events) != 4 || events[3] != "present" {
		t.Fatalf("expected initial/pause/resume and one present, got %v", events)
	}
}

func TestPlanLoggedOnceAndOnPresentRows(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, true)
	info := &player.PlanInfo{Source: "24000/1001", TargetCRTHz: 120, CRTHz: 119.99, FPH: "2", Flashes: 5, Speed: 1.001, Beam: true}
	p.plan = func() *player.PlanInfo { return info }
	f := present.Feedback{TimestampNS: 1e9, HardwareClock: true, VSync: true}
	p.record(present.Events{Presented: true, Feedback: f})
	f.TimestampNS += 4e6
	p.record(present.Events{Presented: true, Feedback: f})
	close(p.rows)
	<-p.done
	decoder := json.NewDecoder(&buffer)
	var events []string
	for decoder.More() {
		var row presentLogRow
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row.Plan == nil || row.Plan.CRTHz != 119.99 || row.Plan.Flashes != 5 {
			t.Fatalf("row without plan: %+v", row)
		}
		events = append(events, row.Event)
	}
	if len(events) != 3 || events[0] != "plan" || events[1] != "present" || events[2] != "present" {
		t.Fatalf("events %v", events)
	}
}

func TestLatencyHistogramPercentiles(t *testing.T) {
	var h latencyHistogram
	if s := h.stats(); s.Count != 0 || s.P50NS != 0 || s.MaxNS != 0 {
		t.Fatal(s)
	}
	for i := 1; i <= 100; i++ {
		h.add(int64(i) * 100_000) // 0.1 ms .. 10 ms
	}
	s := h.stats()
	if s.Count != 100 || s.MaxNS != 10_000_000 || s.P50NS != 5_010_000 || s.P99NS != 9_910_000 {
		t.Fatal(s)
	}
	// Past the last bucket the exact max is reported; negatives are counted.
	h.add(80_000_000)
	h.add(-5)
	if s := h.stats(); s.MaxNS != 80_000_000 || s.Negative != 1 || h.percentile(1) != 80_000_000 {
		t.Fatal(s)
	}
	var one latencyHistogram
	one.add(3)
	if one.percentile(.5) != 3 || one.percentile(.99) != 3 {
		t.Fatal(one.stats())
	}
}

func TestPresentLogWakeLatencyFieldsAndSummary(t *testing.T) {
	var buffer bytes.Buffer
	p := newPresentLog(nil, &buffer, true)
	woken := present.Feedback{PresentID: 4, HardwareClock: true, TimestampNS: 30_000_000, WakePresentID: 1, WakeScanoutNS: 10_000_000, WakeDispatchNS: 10_200_000, WakeByRender: true, RenderBeginNS: 10_250_000, PresentReturnNS: 10_700_000, SwapReturnNS: 10_800_000}
	unknown := present.Feedback{PresentID: 5, Discarded: true}
	e := present.Events{Presented: true, FeedbackCount: 2}
	e.Feedbacks[0], e.Feedbacks[1] = woken, unknown
	p.record(e)
	var stderr bytes.Buffer
	p.writeSummary(&stderr)
	close(p.rows)
	<-p.done
	decoder := json.NewDecoder(&buffer)
	var row presentLogRow
	if err := decoder.Decode(&row); err != nil {
		t.Fatal(err)
	}
	if !row.WakeLatencyAvailable || row.WakeToBeginNS != 250_000 || row.WakeToPresentReturnNS != 700_000 || !row.Feedback.WakeByRender || row.Feedback.SwapReturnNS != 10_800_000 {
		t.Fatalf("%+v", row)
	}
	row = presentLogRow{}
	if err := decoder.Decode(&row); err != nil {
		t.Fatal(err)
	}
	if row.WakeLatencyAvailable || row.WakeToBeginNS != 0 {
		t.Fatalf("discarded wake must be unavailable: %+v", row)
	}
	row = presentLogRow{}
	if err := decoder.Decode(&row); err != nil {
		t.Fatal(err)
	}
	if row.Event != "wake_latency_summary" || row.WakeSummary == nil || row.WakeSummary.ScanoutToBegin.Count != 1 || row.WakeSummary.ScanoutToBegin.MaxNS != 250_000 || row.WakeSummary.ScanoutToPresentReturn.P99NS != 700_000 {
		t.Fatalf("%+v", row)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("event=wake_latency_summary samples=1 negative=0 begin_p50_ms=0.250")) {
		t.Fatal(stderr.String())
	}
}

func TestWindowChangesLoggedOnceWithMonotonicTime(t *testing.T) {
	var timing, stderr bytes.Buffer
	p := newPresentLog(nil, &timing, true)
	for i, c := range []present.WindowChange{{On: true, TimestampNS: 10}, {On: false, TimestampNS: 11}, {Fullscreen: true, On: false, TimestampNS: 12}} {
		p.recordWindowChange(c, uint64(i), &stderr)
	}
	close(p.rows)
	<-p.done
	td, sd := json.NewDecoder(&timing), json.NewDecoder(&stderr)
	for i, event := range []string{"window_focus", "window_focus", "window_fullscreen"} {
		var tr presentLogRow
		var sr map[string]any
		if err := td.Decode(&tr); err != nil {
			t.Fatal(err)
		}
		if err := sd.Decode(&sr); err != nil {
			t.Fatal(err)
		}
		if tr.Event != event || sr["event"] != event || tr.Window == nil || tr.Window.MonotonicNS != int64(i+10) || sr["monotonic_ns"] != float64(i+10) || tr.Window.Timestamp == "" || tr.Window.On != (i == 0) {
			t.Fatalf("timing %+v stderr %+v", tr, sr)
		}
	}
	if td.More() || sd.More() {
		t.Fatal("extra window rows")
	}
}

func TestPresentLogStartupReadinessDistinctFromHardware(t *testing.T) {
	var timing bytes.Buffer
	p := newPresentLog(nil, &timing, true)
	p.StateChanged(player.Snapshot{TimingReason: "waiting for steady startup presents"})
	p.record(present.Events{TimingReady: true, Presented: true, Feedback: present.Feedback{TimestampNS: 100}})
	close(p.rows)
	<-p.done
	d := json.NewDecoder(&timing)
	var state, frame presentLogRow
	if err := d.Decode(&state); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.TimingReady || !frame.HardwareTimingReady || frame.TimingReason != "waiting for steady startup presents" {
		t.Fatalf("startup readiness %+v", frame)
	}
}
