package main

import (
	"beamplay/internal/kmshost"
	"beamplay/internal/probe"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// exitCode is an error that leaves with its own exit code (kms-send passes
// the player's on, and has its own for "no host").
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// kmsHost is `beamplay kms-host`: run once in a logged-in text VT; plays what
// the library sends in direct mode (internal/kmshost, docs/kms.md).
func kmsHost(args []string) error {
	fs := flag.NewFlagSet("kms-host", flag.ContinueOnError)
	sock := fs.String("socket", kmshost.SocketPath(), "unix socket to listen on")
	onDemand := fs.Bool("on-demand", false, "require a registered inactive console and exit after idle")
	settle := fs.Duration("settle", 300*time.Millisecond, "pause after switching to this VT, before the player starts")
	logPath := fs.String("log", defaultHostLog(), "the host's own log (rewritten at each start)")
	binary := fs.String("binary", "", "beamplay to run (default: this program)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: beamplay kms-host [--socket PATH] [--settle 300ms] [--log PATH]")
	}
	if *binary == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		*binary = exe
	}
	console, err := kmshost.OpenConsole()
	if err != nil {
		return fmt.Errorf("kms-host: %w", err)
	}
	defer console.Close()
	if *onDemand {
		if os.Geteuid() == 0 {
			return fmt.Errorf("kms-host: the console service requires an ordinary user")
		}
		if err := kmshost.VerifyConsole(console.Number()); err != nil {
			return err
		}
		if os.Getenv("XDG_RUNTIME_DIR") != fmt.Sprintf("/run/user/%d", os.Getuid()) {
			return fmt.Errorf("kms-host: PAM did not supply the user runtime directory")
		}
	}
	ln, err := kmshost.Listen(*sock)
	if err != nil {
		return fmt.Errorf("kms-host: %w", err)
	}
	defer ln.Close() // removes the socket file
	var log io.Writer = io.Discard
	if err := os.MkdirAll(filepath.Dir(*logPath), 0o700); err == nil {
		if f, err := os.Create(*logPath); err == nil {
			defer f.Close()
			log = f
		}
	}
	h := &kmshost.Host{VT: console, Own: console.Number(), Runner: kmshost.ExecRunner{Binary: *binary}, Log: log, Settle: *settle}
	if *onDemand {
		h.EnableOnDemand()
	}
	h.Status = func(s string) {
		if s == "waiting" {
			console.Print(fmt.Sprintf("kms-host: waiting on VT %d for the library (Ctrl+C stops). Log: %q", h.Own, *logPath))
		} else {
			console.Print("kms-host: " + s)
		}
	}
	fmt.Fprintf(log, "kms-host start: VT %d, socket %s, player %s\n", h.Own, *sock, *binary)
	err = h.ServeUntilSignal(ln)
	if rerr := console.Restore(); rerr != nil {
		fmt.Fprintf(log, "restore terminal: %v\n", rerr)
	}
	fmt.Fprintln(log, "kms-host stop")
	console.Print("kms-host: stopped")
	return err
}

func defaultHostLog() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "beamplay", "logs", "kms-host.log")
}

// kmsSend is `beamplay kms-send [--socket PATH] -- PLAY ARGS`, run by the
// library in place of `beamplay play`, or `kms-send --check`.
func kmsSend(args []string) error {
	return kmsSendWith(args, probe.ForDirect, os.Stderr)
}

func kmsSendWith(args []string, readProbe func() probe.Report, stderr io.Writer) error {
	fs := flag.NewFlagSet("kms-send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sock := fs.String("socket", kmshost.SocketPath(), "the kms-host socket")
	service := fs.Bool("start-service", false, "start the installed console unit for the library")
	list := fs.Bool("list", false, "hand a playlist to the console")
	restart := fs.Bool("restart", false, "play the list from the top")
	timing := fs.String("timing-log", "", "per-present JSONL log for a list")
	check := fs.Bool("check", false, "only say whether a kms-host is listening (exit 0, or 69 if none)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *service && (*check || *sock != kmshost.SocketPath()) {
		return fmt.Errorf("--start-service needs a file or list to play and the default socket")
	}
	s := &kmshost.Sender{Socket: *sock, Stderr: stderr}
	if *check {
		busy, err := s.Ping()
		if err != nil {
			fmt.Fprintf(stderr, "kms-send: no kms-host is running (%s): %s\n", *sock, kmshost.NoHostHint)
			return exitCode(kmshost.ExitNoHost)
		}
		fmt.Fprintf(stderr, "kms-send: kms-host is listening (%s)\n", map[bool]string{true: "busy", false: "idle"}[busy])
		return nil
	}
	req := kmshost.Request{Cmd: "play"}
	if *list {
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: kms-send --list [--restart] -- FILE")
		}
		path, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		mode := "--resume"
		if *restart {
			mode = "--restart"
		}
		req.Cmd, req.Args = "list", []string{mode}
		if *timing != "" {
			log, err := filepath.Abs(*timing)
			if err != nil {
				return err
			}
			req.Args = append(req.Args, "--timing-log", log)
		}
		req.Args = append(req.Args, "--file", path)
	} else {
		if fs.NArg() == 0 || *restart || *timing != "" {
			return fmt.Errorf("usage: beamplay kms-send [--socket PATH] -- [play flags] FILE")
		}
		playArgs, err := kmsPlayArgs(fs.Args(), readProbe, stderr)
		if err != nil {
			return err
		}
		req.Args = playArgs
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt, syscall.SIGHUP)
	defer signal.Stop(sig)
	s.Signals = sig
	req.Cwd = cwd
	ctx := context.Background()
	if *service {
		// An open pipe from the library also closes if the library crashes.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		saved := make(chan struct{})
		go func() {
			defer cancel()
			var gate [1]byte
			if _, err := io.ReadFull(os.Stdin, gate[:]); err == nil && gate[0] == 'P' {
				close(saved)
				io.Copy(io.Discard, os.Stdin)
			}
		}()
		var release func()
		ctx, release, err = kmshost.WatchStartup(ctx)
		if err != nil {
			return fmt.Errorf("cannot start console playback: %w", err)
		}
		defer release()
		starting, stop := signal.NotifyContext(ctx, syscall.SIGTERM, os.Interrupt, syscall.SIGHUP)
		defer stop()
		s.RetryStart = func() error { return kmshost.StartConsole(starting, s.Ping) }
		select {
		case <-starting.Done():
			err = context.Cause(starting)
		case <-saved:
			err = s.RetryStart()
		}
		if err != nil {
			return err
		}
	}
	if code := s.RunRequestContext(ctx, req); code != 0 {
		return exitCode(code)
	}
	return nil
}

// kmsPlayArgs checks the play arguments with play's own parser (so a bad
// flag fails here, on the desktop, before the screen switches) and puts the
// desktop's brightness values in: the reference from the config or flags,
// else the desktop; the peak never above what the desktop reports.
func kmsPlayArgs(args []string, readProbe func() probe.Report, stderr io.Writer) ([]string, error) {
	o, err := parsePlay(args)
	if err != nil {
		return nil, err
	}
	var out *probe.Output
	report := readProbe()
	for i := range report.Outputs {
		if report.Outputs[i].Name == o.Config.Output {
			out = &report.Outputs[i]
		}
	}
	if out == nil || out.PeakNits <= 0 || out.ReferenceNits <= 0 {
		return nil, fmt.Errorf("kms-send: no brightness for output %s from the desktop or the monitor (see `beamplay monitors`), so direct mode cannot be bounded", o.Config.Output)
	}
	reference, peak := o.Config.ReferenceNits, o.Config.PeakNits
	if reference <= 0 {
		reference = out.ReferenceNits
	}
	if peak <= 0 || peak > out.PeakNits {
		if peak > out.PeakNits {
			fmt.Fprintf(stderr, "event=kms_send_peak_bound requested=%.1f desktop=%.1f\n", peak, out.PeakNits)
		}
		peak = out.PeakNits
	}
	if reference > peak {
		reference = peak
	}
	fmt.Fprintf(stderr, "event=kms_send output=%q reference_nits=%.1f peak_nits=%.1f desktop_reference=%.1f desktop_peak=%.1f\n", o.Config.Output, reference, peak, out.ReferenceNits, out.PeakNits)
	return kmshost.DisplayFlags(args, reference, peak), nil
}
