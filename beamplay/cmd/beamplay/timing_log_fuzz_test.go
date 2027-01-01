package main

import (
	"beamplay/internal/present"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"testing"
	"unicode/utf8"
)

// The log worker must emit exactly one JSON row preserving finite timing
// feedback and UTF-8 reason text.
func FuzzTimingLogRoundTrip(f *testing.F) {
	f.Add(int64(1000000000), int64(999000000), uint64(1), 240.0, "kernel")
	f.Add(int64(-1), int64(0), ^uint64(0), 0.0, "reason with \"quotes\" and 日本語")
	f.Fuzz(func(t *testing.T, stamp, submit int64, msc uint64, hz float64, reason string) {
		if !utf8.ValidString(reason) {
			return
		}
		if math.IsNaN(hz) || math.IsInf(hz, 0) {
			return
		}
		var b bytes.Buffer
		p := newPresentLog(nil, &b, true)
		feedback := present.Feedback{MSC: msc, TimestampNS: stamp, SubmitNS: submit, PresentID: 1}
		p.record(present.Events{Presented: true, Feedback: feedback, MeasuredHz: hz, TimingReason: reason})
		close(p.rows)
		<-p.done
		d := json.NewDecoder(&b)
		var got presentLogRow
		if err := d.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.Feedback.MSC != msc || got.Feedback.TimestampNS != stamp || got.MeasuredHz != hz || got.TimingReason != reason {
			t.Fatalf("row changed: %+v", got)
		}
		if d.Decode(&got) != io.EOF {
			t.Fatal("extra rows")
		}
	})
}
