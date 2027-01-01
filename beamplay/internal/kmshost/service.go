package kmshost

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// EnableOnDemand configures the passwordless console login. The manual host
// runs in a login the owner opened and keeps its ordinary lifetime.
func (h *Host) EnableOnDemand() {
	h.watch = watchDesktop
	h.IdleTimeout = 4 * time.Second
	h.Grace = time.Second
}

// StartConsole asks PID 1 for the one installed unit authorized for this UID.
// The host owns idle shutdown, including after an abandoned or late start.
func StartConsole(ctx context.Context, ping func() (bool, error)) error {
	unit := fmt.Sprintf("beamplay-console-%d.service", os.Getuid())
	start := func(ctx context.Context) error {
		cmd := exec.CommandContext(ctx, "systemctl", "--system", "--no-ask-password", "--job-mode=fail", "start", unit)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("starting %s: %w (%s). See journalctl -b -u %s", unit, err, out, unit)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return waitConsole(ctx, ping, start, 100*time.Millisecond)
}

func waitConsole(ctx context.Context, ping func() (bool, error), start func(context.Context) error, interval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	if _, err := ping(); err == nil {
		return ctx.Err()
	} else if !noHost(err) {
		return fmt.Errorf("console helper did not answer: %w", err)
	}
	if err := start(ctx); err != nil {
		return err
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if _, err := ping(); err == nil {
			return ctx.Err()
		} else if !noHost(err) {
			return fmt.Errorf("console helper did not answer: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for the console helper socket: %w (see journalctl -b -u beamplay-console-%d.service)", context.Cause(ctx), os.Getuid())
		case <-tick.C:
		}
	}
}
