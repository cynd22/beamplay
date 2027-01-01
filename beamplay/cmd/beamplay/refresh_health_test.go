package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"beamplay/internal/present"
	"beamplay/internal/report"
)

// A two-hour film at 240 Hz with a bad spell: the log says when, how many
// and how little time was left, and stays small enough to attach.
func TestOrdinaryLogExplainsMissesAndStaysSmall(t *testing.T) {
	var out bytes.Buffer
	h := healthLog{w: &out}
	const hz, hours = 240, 2
	period := int64(time.Second / hz)
	missed := uint64(0)
	for i := int64(0); i < hz*3600*hours; i++ {
		f := present.Feedback{TimestampNS: 1e9 + i*period, RenderBeginNS: i * period, PresentReturnNS: i*period + 200_000}
		lead := 3 * period
		if s := i / hz; s == 90 && i%hz == 0 { // one late picture in the second minute
			lead, missed = period/2, missed+2
		} else if s > 3600 && s < 4200 && i%hz == 0 { // then one a second for ten minutes
			missed++
		}
		h.refresh(f, lead, true, true)
		h.total(missed, f, lead, true)
	}
	h.endMinute()
	log := out.String()
	for _, want := range []string{
		"event=missed_refresh at_s=90.0 missed=2 total=2 beam=true lead_ms=2.08 draw_ms=0.20\n",
		"event=minute n=1 refreshes=14401 missed=0 beam=true usual_lead_ms=12.50 shortest_lead_ms=12.50",
		"event=minute n=2 refreshes=14401 missed=2 beam=true usual_lead_ms=12.50 shortest_lead_ms=2.08",
		"more=counted_by_the_minute_only",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q", want)
		}
	}
	if t.Failed() {
		t.Log(log[:min(len(log), 1500)])
	}
	if len(log) > 40_000 {
		t.Errorf("%d bytes for a two-hour film", len(log))
	}
	shared := report.Redact(log, report.Options{})
	if !strings.Contains(shared, "missed_refresh at_s=90.0 missed=2 total=2 beam=true lead_ms=2.08") || strings.Contains(shared, "withheld") {
		t.Errorf("the report loses the explanation:\n%s", shared[:min(len(shared), 800)])
	}
}

func TestTimingLogNamedGzIsCompressedAndReadableAfterAKill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timing.jsonl.gz")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, got, err := createTimingLog(path, time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))
	if err != nil || !strings.HasSuffix(got, "timing-20270101-120000.jsonl.gz") {
		t.Fatal(got, err)
	}
	w := newTimingWriter(f, true)
	row := []byte(`{"event":"present","feedback":{"MSC":128069123,"PhaseSource":"kernel-drm"}}` + "\n")
	for i := range 2000 {
		if i == 1000 {
			w.flushed = time.Time{} // a second has passed: everything so far reaches the file
		}
		if _, err := w.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	read := func() int {
		r, err := os.Open(got)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		z, err := gzip.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(z) // an unfinished file ends in an error after its data
		return bytes.Count(data, row)
	}
	if n := read(); n < 1000 {
		t.Errorf("%d rows readable before the end, want at least 1000", n)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != 2000 {
		t.Errorf("%d rows after closing", n)
	}
	if s, _ := os.Stat(got); s.Size() > int64(len(row)*2000/10) {
		t.Errorf("%d bytes for %d", s.Size(), len(row)*2000)
	}
}
