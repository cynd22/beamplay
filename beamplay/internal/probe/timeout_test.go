package probe

import (
	"beamplay/internal/testenv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A failed query whose helper inherits stdout must not defeat ReadOnly's
// five-second context deadline. All three probe commands are private scripts;
// this never contacts KScreen, Wayland or D-Bus.
func TestFailedProbeCannotWaitForeverOnDescendant(t *testing.T) {
	testenv.QuietMachine(t) // wall-time deadline: runs in the check's quiet stage
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "helper.pid")
	// The script exits unsuccessfully at once; its innocent helper keeps the
	// output pipe open. The test kills that helper when its bounded check ends.
	script := "#!/bin/sh\n/bin/sleep 30 &\necho $! > '" + pidfile + "'\nexit 1\n"
	for _, name := range []string{"kscreen-doctor", "wayland-info", "busctl"} {
		body := "#!/bin/sh\nexit 1\n"
		if name == "kscreen-doctor" {
			body = script
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	done := make(chan Report, 1)
	started := time.Now()
	go func() { done <- ReadOnly() }()
	cleanupHelper := func() {
		b, err := os.ReadFile(pidfile)
		if err != nil {
			t.Errorf("helper was not launched: %v", err)
			return
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Error(err)
			return
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	select {
	case <-done:
		cleanupHelper()
	case <-time.After(7 * time.Second):
		cleanupHelper()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("probe did not stop after helper cleanup")
		}
		t.Fatalf("failed query still blocked after %s despite its five-second deadline; a descendant holding stdout defeats the timeout", time.Since(started).Round(time.Millisecond))
	}
}
