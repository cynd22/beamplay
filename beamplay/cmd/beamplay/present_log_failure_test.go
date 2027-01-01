package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

type onceErrorLogWriter struct {
	bytes.Buffer
	calls int
}

func (w *onceErrorLogWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == 2 {
		return 0, errors.New("injected transient timing-log write failure")
	}
	return w.Buffer.Write(p)
}

// Only the asynchronous log encoder is used, with no native display. If it
// cannot continue after a transient write error, it must at least report that
// logging has stopped; successful later rows must not silently disappear.
func TestTimingLogWriteFailureReportsLostRows(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	old := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = old }()
	w := &onceErrorLogWriter{}
	p := newPresentLog(nil, w, true)
	for _, event := range []string{"before-failure", "failed-write", "after-failure"} {
		p.rows <- presentLogRow{Event: event}
	}
	close(p.rows)
	<-p.done
	output, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(output), "event=timing_log_error") != 1 || !strings.Contains(string(output), "recording=stopped") {
		t.Fatalf("want one recording-stopped warning, got %q", output)
	}
	if w.calls != 2 || p.dropped.Load() != 2 {
		t.Fatalf("writer calls=%d dropped=%d; want 2 calls and 2 lost rows", w.calls, p.dropped.Load())
	}
}
