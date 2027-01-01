package kmshost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// Sender is one kms-send run.
type Sender struct {
	Socket string
	// Dial connects to the host (nil = a unix socket at Socket).
	Dial   func(path string) (net.Conn, error)
	Stderr io.Writer
	// Signals are the sender's own termination signals (SIGTERM from the
	// library): the first asks the player to stop, the second kills it.
	Signals <-chan os.Signal
	// RetryStart starts the on-demand service and waits for readiness if
	// it disappeared after the startup ping. Manual senders leave it nil.
	RetryStart func() error
}

// NoHostHint is the one line kms-send prints when no host listens.
const NoHostHint = "on a text VT (Ctrl+Alt+F3) log in and run beamplay kms-host, then play again"

func (s *Sender) dial() (net.Conn, error) {
	if s.Dial != nil {
		return s.Dial(s.Socket)
	}
	if err := checkSocketDir(s.Socket); err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", s.Socket, 2*time.Second)
}

// Run sends one play request and relays it to the end. It returns the
// player's exit code, or ExitNoHost / ExitBusy / ExitProtocol.
func (s *Sender) Run(args []string, cwd string) int {
	return s.RunRequest(Request{Cmd: "play", Args: args, Cwd: cwd})
}

func (s *Sender) RunRequest(req Request) int {
	return s.RunRequestContext(context.Background(), req)
}

func (s *Sender) RunRequestContext(ctx context.Context, req Request) int {
	if ctx.Err() != nil {
		fmt.Fprintf(s.Stderr, "kms-send: %v\n", context.Cause(ctx))
		return ExitProtocol
	}
	c, err := s.dial()
	if noHost(err) && s.RetryStart != nil {
		if err := s.RetryStart(); err != nil {
			fmt.Fprintf(s.Stderr, "kms-send: %v\n", err)
			return ExitNoHost
		}
		c, err = s.dial()
	}
	if err != nil {
		if noHost(err) {
			fmt.Fprintf(s.Stderr, "kms-send: no kms-host is running (%s): %s\n", s.Socket, NoHostHint)
		} else {
			fmt.Fprintf(s.Stderr, "kms-send: cannot reach kms-host at %s: %v\n", s.Socket, err)
		}
		return ExitNoHost
	}
	defer c.Close()
	if err := context.Cause(ctx); err != nil {
		fmt.Fprintf(s.Stderr, "kms-send: %v\n", err)
		return ExitProtocol
	}
	write := func(r Request) error {
		b, _ := json.Marshal(r)
		c.SetWriteDeadline(time.Now().Add(writeTimeout))
		_, err := c.Write(append(b, '\n'))
		return err
	}
	if err := write(req); err != nil {
		fmt.Fprintf(s.Stderr, "kms-send: kms-host did not take the request: %v\n", err)
		return ExitProtocol
	}
	events := make(chan Event)
	readErr := make(chan error, 1)
	quit := make(chan struct{})
	defer close(quit)
	go func() {
		r := bufio.NewReader(c)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				readErr <- err
				return
			}
			var ev Event
			if json.Unmarshal(line, &ev) == nil {
				select {
				case events <- ev:
				case <-quit:
					return
				}
			}
		}
	}()
	signals := 0
	canceled := ctx.Done()
	var cleanupDeadline <-chan time.Time
	for {
		select {
		case <-canceled:
			canceled = nil
			// The host performs its own independent lock and sleep check.
			// Let it report the return to the desktop before exiting the relay.
			fmt.Fprintf(s.Stderr, "kms-send: %v\n", context.Cause(ctx))
			if write(Request{Cmd: "stop"}) != nil {
				return ExitProtocol
			}
			cleanupDeadline = time.After(18 * time.Second)
		case <-cleanupDeadline:
			fmt.Fprintln(s.Stderr, "kms-send: timed out waiting for the helper to return the console")
			return ExitProtocol
		case ev := <-events:
			switch ev.Ev {
			case "stderr":
				fmt.Fprintln(s.Stderr, ev.Line)
			case "started":
				fmt.Fprintln(s.Stderr, "event=kms_send phase=started")
			case "error":
				fmt.Fprintf(s.Stderr, "kms-send: %s\n", ev.Error)
				if strings.HasPrefix(ev.Error, "busy") {
					return ExitBusy
				}
				return ExitProtocol
			case "exit":
				if ev.Error != "" {
					fmt.Fprintf(s.Stderr, "kms-send: %s\n", ev.Error)
				}
				fmt.Fprintf(s.Stderr, "event=kms_send phase=exit code=%d signal=%q\n", ev.Code, ev.Signal)
				if err := context.Cause(ctx); err != nil {
					fmt.Fprintf(s.Stderr, "kms-send: %v\n", err)
					return ExitProtocol
				}
				return ev.Code
			}
		case err := <-readErr:
			if ctx.Err() != nil {
				fmt.Fprintf(s.Stderr, "kms-send: %v\n", context.Cause(ctx))
				return ExitProtocol
			}
			fmt.Fprintf(s.Stderr, "kms-send: kms-host closed the connection before the player's exit (%v); its log: %s\n", err, HostLogHint)
			return ExitProtocol
		case <-s.Signals:
			signals++
			cmd := "stop"
			if signals > 1 {
				cmd = "kill"
			}
			fmt.Fprintf(s.Stderr, "event=kms_send phase=signal forward=%s\n", cmd)
			if write(Request{Cmd: cmd}) != nil {
				return ExitProtocol
			}
		}
	}
}

// HostLogHint is where the host writes its own log (cmd/beamplay kms-host).
const HostLogHint = "~/.local/state/beamplay/logs/kms-host.log"

// Ping asks a host whether it is there and busy.
func (s *Sender) Ping() (busy bool, err error) {
	c, err := s.dial()
	if err != nil {
		return false, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write([]byte(`{"cmd":"ping"}` + "\n")); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return false, err
	}
	var ev Event
	if err := json.Unmarshal(line, &ev); err != nil || ev.Ev != "pong" {
		return false, fmt.Errorf("unexpected answer %q", strings.TrimSpace(string(line)))
	}
	return ev.Busy, nil
}

func noHost(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist)
}

// DisplayFlags returns args with every --reference-nits / --peak-nits /
// --kms the caller gave removed and the given values put first. The file
// (the last argument) is never read as a flag. Removing them, rather than
// only adding ours, matters: Go's flag package keeps the last value, so a
// later --peak-nits would override the bound.
func DisplayFlags(args []string, reference, peak float64) []string {
	out := []string{"--reference-nits", trimFloat(reference), "--peak-nits", trimFloat(peak)}
	if len(args) == 0 {
		return out
	}
	body, file := args[:len(args)-1], args[len(args)-1]
	for i := 0; i < len(body); i++ {
		a := body[i]
		if a == "--" {
			out = append(out, body[i:]...)
			break
		}
		name, hasValue := flagName(a)
		switch name {
		case "reference-nits", "peak-nits":
			if !hasValue {
				i++ // the value is the next argument
			}
			continue
		case "kms":
			continue
		}
		out = append(out, a)
	}
	return append(out, file)
}

func flagName(a string) (name string, hasValue bool) {
	if !strings.HasPrefix(a, "-") {
		return "", false
	}
	a = strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
	name, _, hasValue = strings.Cut(a, "=")
	return name, hasValue
}

func trimFloat(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}
