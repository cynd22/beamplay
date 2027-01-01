package main

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
)

type nthErrorWriter struct {
	nth, calls int
	err        error
}

func (w *nthErrorWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.calls == w.nth {
		return 0, w.err
	}
	return len(p), nil
}

// Text and JSON config exports must report an output failure. Otherwise a
// full output filesystem or broken pipe produces an incomplete config while
// the command tells its caller the export succeeded.
func TestConfigTextExportReportsWriteFailure(t *testing.T) {
	injected := errors.New("injected full output device")
	for _, nth := range []int{1, 2, 10} {
		w := &nthErrorWriter{nth: nth, err: injected}
		err := configCmd([]string{"get", "--config", filepath.Join(t.TempDir(), "absent.toml")}, w, io.Discard)
		if !errors.Is(err, injected) {
			t.Errorf("write %d failed, config get made %d writes and returned %v; want the output error", nth, w.calls, err)
		}
	}
	// The JSON form already observes the same writer error.
	w := &nthErrorWriter{nth: 1, err: injected}
	if err := configCmd([]string{"get", "--json", "--config", filepath.Join(t.TempDir(), "absent.toml")}, w, io.Discard); !errors.Is(err, injected) {
		t.Fatalf("JSON baseline: %v", err)
	}
}
