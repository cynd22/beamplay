package player

import (
	"strings"
	"testing"
)

type fakeDebandDevice string

func (f *fakeDebandDevice) DebandFailed() string { return string(*f) }

// A deband that stops running is logged once per cause (the device keeps
// reporting it until the worker resets it), not at all while the deband is
// off, and again after a reset if it fails again. The device side (the
// failed render is the undebanded one, renders skip it until ResetDeband)
// is gpu's TestDebandFailureReported.
func TestDebandFailureLoggedOnce(t *testing.T) {
	var log strings.Builder
	dev := fakeDebandDevice("")
	got := ""
	step := func(on bool, cause string) {
		dev = fakeDebandDevice(cause)
		got = reportDeband(&log, &dev, on, got)
	}
	step(true, "")
	step(false, "shader") // off: not its business
	step(true, "shader")
	step(true, "shader")
	step(true, "shader")
	got = "" // the worker's reset (look applied)
	step(true, "")
	step(true, "skipped")
	want := "event=deband-failed reason=shader\nevent=deband-failed reason=skipped\n"
	if log.String() != want {
		t.Fatalf("log %q, want %q", log.String(), want)
	}
}
