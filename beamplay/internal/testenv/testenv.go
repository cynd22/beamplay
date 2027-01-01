// Package testenv holds explicit resource, race and sanitizer policies for tests only.
package testenv

import (
	"os"
	"os/exec"
	"strings"
)

type test interface {
	Helper()
	Skip(...any)
}

const GPUReason = "BEAMPLAY_NO_GPU=1: GPU device required"
const SocketReason = "BEAMPLAY_NO_GPU=1: local sockets excluded from worker tier"
const NumericReason = "numeric output comparison: plain pass covers it; no concurrent owners"

// RequireGPU never probes availability: without the explicit worker switch,
// device construction and errors remain the test's responsibility.
func RequireGPU(t test) {
	t.Helper()
	if os.Getenv("BEAMPLAY_NO_GPU") == "1" {
		t.Skip(GPUReason)
	}
}

// RequireLocalSocket uses the same worker switch, since restricted workers
// cannot bind Unix sockets. Host race runs retain these concurrency tests.
func RequireLocalSocket(t test) {
	t.Helper()
	if os.Getenv("BEAMPLAY_NO_GPU") == "1" {
		t.Skip(SocketReason)
	}
}

// RequireEncoder skips where the installed FFmpeg cannot make a fixture:
// Fedora and openSUSE leave the H.264 encoder out.
func RequireEncoder(t test, name string) {
	t.Helper()
	out, _ := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if !strings.Contains(string(out), " "+name+" ") {
		t.Skip("this FFmpeg has no " + name + " encoder")
	}
}

// SkipNumericRace leaves the plain pass intact. Use only for deterministic
// output checks, never for worker ownership or communication tests.
func SkipNumericRace(t test) {
	t.Helper()
	if raceEnabled {
		t.Skip(NumericReason)
	}
}

// SkipUnderSanitizer excludes checks whose assumptions instrumentation changes.
func SkipUnderSanitizer(t test, reason string) {
	t.Helper()
	if os.Getenv("BEAMPLAY_SANITIZE") == "1" {
		t.Skip("BEAMPLAY_SANITIZE=1: " + reason)
	}
}

// CostBoundsEnforced reports whether a test should fail when a measured
// time exceeds its bound. The GPU is shared with the desktop, so such a
// bound trips at random on a busy machine; in the ordinary checks the
// figure is logged and the bound is only enforced when the measurement is
// run on purpose on an idle machine with BEAMPLAY_COST_BOUNDS=1.
func CostBoundsEnforced() bool {
	return os.Getenv("BEAMPLAY_COST_BOUNDS") == "1"
}

// QuietReason is the skip reason scripts/check.sh looks for: a test skipped
// with it in the busy stage is rerun, alone, in the gate's quiet stage.
const QuietReason = "BEAMPLAY_QUIET_LATER=1: needs a quiet machine; the check runs it in its quiet stage"

// QuietMachine marks a test whose result depends on wall-clock time (a
// deadline, a timeout, a paced display): under heavy machine load it can
// fail without a bug. Whole packages that schedule real time are listed in
// quiet_packages.txt instead; this is for single tests anywhere else, and
// quiet_guard_test.go fails if such a test is not marked. Outside the gate
// (BEAMPLAY_QUIET_LATER unset) it does nothing.
func QuietMachine(t test) {
	t.Helper()
	if os.Getenv("BEAMPLAY_QUIET_LATER") == "1" {
		t.Skip(QuietReason)
	}
}
