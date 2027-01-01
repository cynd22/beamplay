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
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// VT is the console: which VT is in front, and bringing one forward. The
// real one (Console) uses the ioctls on the host's controlling terminal;
// tests use a fake.
type VT interface {
	// Active is the number of the VT in front (1-based, as in /dev/ttyN).
	Active() (int, error)
	// Activate asks the kernel to bring VT n forward (VT_ACTIVATE). It
	// returns at once; the switch finishes when the VT in front lets go.
	Activate(n int) error
	// Restore puts the host's own terminal back as the host found it:
	// automatic VT switching and the saved terminal settings. The player does
	// this itself when it closes cleanly; this covers a player that was
	// killed or crashed.
	Restore() error
}

// Runner starts the requested player command on the host's terminal.
type Runner interface {
	Start(args []string, dir string) (Process, error)
}

// Process is one running player.
type Process interface {
	// Stderr is owned by the caller, which closes it after draining or timing out.
	Stderr() io.ReadCloser
	Signal(sig os.Signal) error
	// Wait returns once the player has exited: its exit code, or the
	// signal that ended it ("" when it exited by itself).
	Wait() (code int, signal string)
}

// Host serves requests one at a time. Zero values get the defaults below.
type Host struct {
	VT     VT
	Own    int // the host's own VT number
	Runner Runner
	// Log gets the host's own lines (requests, switches, exits) and the
	// last lines of each player's stderr. nil = discard.
	Log io.Writer
	// Grace is how long the player gets after SIGTERM before SIGKILL.
	Grace time.Duration
	// SwitchTimeout bounds each VT switch; Settle is a pause after the
	// switch to the host's VT, before the player starts, so the desktop has
	// let go of the display (guessed; see docs/kms.md).
	SwitchTimeout, Settle time.Duration
	// Poll is how often a VT switch is checked (VT_GETSTATE).
	Poll time.Duration
	// Status is the text shown on the host's own terminal ("waiting",
	// "playing"), nil = none.
	Status func(string)
	// watch binds a real socket peer to its unlocked foreground graphical login.
	watch func(context.Context, peerIdentity, int) (context.Context, func(), error)
	// IdleTimeout closes an on-demand session once no request holds it.
	IdleTimeout time.Duration
	idleSince   time.Time

	mu      sync.Mutex
	playing string // the file name of the request in progress, "" = idle
	desktop int    // last non-host VT; only the serialized play request uses it
	logMu   sync.Mutex
}

const (
	defaultGrace         = 5 * time.Second
	defaultSwitchTimeout = 5 * time.Second
	defaultSettle        = 300 * time.Millisecond
	defaultPoll          = 20 * time.Millisecond
	tailLines            = 12
	maxRequestLine       = 64 * 1024 // including the newline
	requestTimeout       = 5 * time.Second
	writeTimeout         = 2 * time.Second
)

func (h *Host) grace() time.Duration         { return orDefault(h.Grace, defaultGrace) }
func (h *Host) switchTimeout() time.Duration { return orDefault(h.SwitchTimeout, defaultSwitchTimeout) }
func (h *Host) poll() time.Duration          { return orDefault(h.Poll, defaultPoll) }
func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func (h *Host) logf(format string, args ...any) {
	if h.Log == nil {
		return
	}
	h.logMu.Lock()
	defer h.logMu.Unlock()
	fmt.Fprintf(h.Log, "%s "+format+"\n", append([]any{time.Now().Format("15:04:05.000")}, args...)...)
}

func (h *Host) status(s string) {
	if h.Status != nil {
		h.Status(s)
	}
}

// ServeUntilSignal routes service termination through normal child and VT cleanup.
func (h *Host) ServeUntilSignal(ln net.Listener) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	return h.Serve(ctx, ln)
}

// Serve accepts connections until ctx ends or ln fails. When ctx ends while a
// player runs, or the listener fails, the player is stopped and the screen switched back before
// Serve returns.
func (h *Host) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel() // stop handlers and the listener watcher before waiting
	go func() { <-ctx.Done(); ln.Close() }()
	h.status("waiting")
	if h.IdleTimeout > 0 {
		h.idleSince = time.Now()
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(h.IdleTimeout / 2)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					h.mu.Lock()
					if h.playing == "" && time.Since(h.idleSince) >= h.IdleTimeout {
						cancel()
					}
					h.mu.Unlock()
				}
			}
		}()
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.handle(ctx, conn)
		}()
	}
}

// conn wraps a client connection: writes never block the host for long, and
// after the first failed write the client counts as gone (the player's
// stderr is still drained).
type conn struct {
	c    net.Conn
	mu   sync.Mutex
	gone bool
}

func (c *conn) send(ev Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return
	}
	b, _ := json.Marshal(ev)
	c.c.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.c.Write(append(b, '\n')); err != nil {
		c.gone = true
	}
}

func (h *Host) handle(ctx context.Context, nc net.Conn) {
	defer nc.Close()
	peer, err := checkPeer(nc, h.watch != nil)
	if err != nil {
		h.logf("refused connection: %v", err)
		return
	}
	if peer.pidfd >= 0 {
		defer syscall.Close(peer.pidfd)
	}
	c := &conn{c: nc}
	r := bufio.NewReaderSize(nc, maxRequestLine)
	nc.SetReadDeadline(time.Now().Add(requestTimeout))
	line, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		c.send(Event{Ev: "error", Error: "bad request: line exceeds 64 KiB"})
		return
	}
	if err != nil {
		return // a liveness check (the library connects and closes) or a dead client
	}
	nc.SetReadDeadline(time.Time{})
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		c.send(Event{Ev: "error", Error: "bad request: " + err.Error()})
		return
	}
	switch req.Cmd {
	case "ping":
		h.mu.Lock()
		busy := h.playing != ""
		h.mu.Unlock()
		c.send(Event{Ev: "pong", Busy: busy})
		return
	case "play", "list":
	default:
		c.send(Event{Ev: "error", Error: fmt.Sprintf("bad request: unknown cmd %q", req.Cmd)})
		return
	}
	if len(req.Args) == 0 || req.Args[len(req.Args)-1] == "" {
		c.send(Event{Ev: "error", Error: "bad request: no play arguments"})
		return
	}
	if req.Cwd == "" || !strings.HasPrefix(req.Cwd, "/") {
		c.send(Event{Ev: "error", Error: "bad request: cwd must be an absolute path"})
		return
	}
	if req.Cmd == "list" && !validListArgs(req.Args) {
		c.send(Event{Ev: "error", Error: "bad request: expected list mode and --file PATH"})
		return
	}
	name := req.Args[len(req.Args)-1]
	h.mu.Lock()
	if h.playing != "" {
		busy := h.playing
		h.mu.Unlock()
		h.logf("refused %q: busy with %q", name, busy)
		c.send(Event{Ev: "error", Error: "busy: kms-host is already playing " + busy})
		return
	}
	h.playing = name
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.playing = ""
		h.idleSince = time.Now()
		h.mu.Unlock()
		h.status("waiting")
	}()
	h.play(ctx, c, r, req, peer)
}

// play runs one request. Whatever happens after the first switch, the screen
// goes back to the VT that was in front before.
func (h *Host) play(ctx context.Context, c *conn, r *bufio.Reader, req Request, peer peerIdentity) {
	startupCtx, cancelStartup := context.WithCancel(ctx)
	defer cancelStartup()
	// Watch the sender before switching: EOF or stop cancels startup too.
	cmds := make(chan string, 4)
	go func() {
		for {
			// A quiet connection is normal throughout a film. Once a command
			// begins, bound both its size and the time to finish it.
			_, err := r.Peek(1)
			var line []byte
			if err == nil {
				c.c.SetReadDeadline(time.Now().Add(requestTimeout))
				line, err = r.ReadSlice('\n')
				c.c.SetReadDeadline(time.Time{})
			}
			cmd := "stop"
			if err == nil {
				var q Request
				if json.Unmarshal(line, &q) != nil || (q.Cmd != "stop" && q.Cmd != "kill") {
					continue
				}
				cmd = q.Cmd
			}
			cancelStartup()
			select { // never blocks: after the exit nobody reads
			case cmds <- cmd:
			default:
			}
			if err != nil {
				return
			}
		}
	}()

	name := req.Args[len(req.Args)-1]
	prev, err := h.VT.Active()
	if err != nil {
		h.logf("request %q: cannot read the active VT: %v", name, err)
		c.send(Event{Ev: "error", Error: "kms-host: cannot read the active VT: " + err.Error()})
		return
	}
	// Check before touching either terminal. The watch survives the normal
	// loss of foreground and is released after the VT has been restored.
	if h.watch != nil {
		var release func()
		ctx, release, err = h.watch(ctx, peer, prev)
		if err != nil {
			h.logf("handover refused: %v", err)
			c.send(Event{Ev: "error", Error: "kms-host: " + err.Error()})
			return
		}
		defer release()
		stopWatch := context.AfterFunc(ctx, cancelStartup)
		defer stopWatch()
		// Admission can block on the bus. The VT and sender still have to
		// match when it returns.
		current, err := h.VT.Active()
		if current != prev || err != nil || startupCtx.Err() != nil || ctx.Err() != nil {
			c.send(Event{Ev: "error", Error: "kms-host: sender, desktop or foreground console changed during admission"})
			return
		}
	}
	// A switch may complete even after the bounded late-switch watch ends.
	// Recover before treating this request as having started on the host VT.
	if prev == h.Own && h.desktop != 0 {
		h.logf("unexpected host VT %d before request; returning to last desktop VT %d", h.Own, h.desktop)
		h.switchBack(h.desktop)
		prev, err = h.VT.Active()
		if err != nil || prev != h.desktop {
			h.logf("cannot return to last desktop VT %d: active=%d error=%v", h.desktop, prev, err)
			c.send(Event{Ev: "error", Error: "kms-host: cannot return to the last desktop VT before starting request"})
			return
		}
	}
	if prev != h.Own {
		h.desktop = prev
	}
	h.logf("request %q from VT %d (host on VT %d)", name, prev, h.Own)
	switched := false
	back := func() {
		if !switched {
			switched = true
			h.switchBack(prev)
		}
	}
	defer back()
	abortStartup := func() {
		why := "sender stopped or disconnected before player start"
		if ctx.Err() != nil {
			why = "host stopped before player start: " + context.Cause(ctx).Error()
		}
		h.logf("request cancelled: %s", why)
		back()
		c.send(Event{Ev: "error", Error: "kms-host: " + why})
	}
	if prev != h.Own {
		if err := h.switchTo(startupCtx, h.Own); err != nil {
			h.logf("switch to VT %d failed: %v", h.Own, err)
			// VT_ACTIVATE cannot be cancelled. Keep the request busy while
			// watching for a delayed release, even when ctx was cancelled.
			h.watchLateSwitch()
			back()
			if startupCtx.Err() != nil {
				abortStartup()
				return
			}
			c.send(Event{Ev: "error", Error: fmt.Sprintf("kms-host: switch to VT %d failed: %v", h.Own, err)})
			return
		}
		h.logf("on VT %d", h.Own)
		if h.Settle > 0 {
			select {
			case <-time.After(h.Settle):
			case <-startupCtx.Done():
				abortStartup()
				return
			}
		}
	}
	if startupCtx.Err() != nil || ctx.Err() != nil {
		abortStartup()
		return
	}
	h.status(fmt.Sprintf("playing %q", name))
	command := []string{"play", "--kms", "--playback-bar"}
	if req.Cmd == "list" {
		command = []string{"list", "play", "--playback-bar"}
	}
	p, err := h.Runner.Start(append(command, req.Args...), req.Cwd)
	if err != nil {
		h.logf("player did not start: %v", err)
		back()
		c.send(Event{Ev: "exit", Code: 127, Error: "kms-host: player did not start: " + err.Error()})
		return
	}
	c.send(Event{Ev: "started"})

	// stderr: relayed line by line, always drained, the tail kept for the log.
	var tailMu sync.Mutex
	tail := make([]string, 0, tailLines)
	stderr := p.Stderr()
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		s := bufio.NewScanner(stderr)
		s.Buffer(make([]byte, 64*1024), 1024*1024)
		for s.Scan() {
			line := s.Text()
			tailMu.Lock()
			if len(tail) == tailLines {
				tail = tail[1:]
			}
			tail = append(tail, line)
			tailMu.Unlock()
			c.send(Event{Ev: "stderr", Line: line})
		}
		io.Copy(io.Discard, stderr) // a line too long for the scanner: keep draining
	}()

	exited := make(chan struct{})
	var code int
	var sig string
	go func() {
		code, sig = p.Wait()
		close(exited)
	}()

	var killAt <-chan time.Time
	stopping := false
	stop := func(why string) {
		if stopping {
			return
		}
		stopping = true
		h.logf("stopping the player (%s)", why)
		p.Signal(syscall.SIGTERM)
		killAt = time.After(h.grace())
	}
	done := ctx.Done()
wait:
	for {
		select {
		case <-exited:
			break wait
		case cmd := <-cmds:
			if cmd == "kill" {
				h.logf("killing the player (asked)")
				p.Signal(syscall.SIGKILL)
			} else {
				stop("asked, or the sender went away")
			}
		case <-done:
			done = nil
			stop(context.Cause(ctx).Error())
		case <-killAt:
			killAt = nil
			h.logf("player still running %s after SIGTERM: SIGKILL", h.grace())
			p.Signal(syscall.SIGKILL)
		}
	}
	select {
	case <-stderrDone:
	case <-time.After(time.Second): // something else holds the pipe open
	}
	stderr.Close() // also releases a drain blocked by an inherited writer
	h.logf("player exited: code %d%s", code, map[bool]string{true: " signal " + sig, false: ""}[sig != ""])
	tailMu.Lock()
	for _, line := range tail {
		h.logf("  player: %s", line)
	}
	tailMu.Unlock()
	// The screen goes back before the sender hears the exit, so the library
	// comes up on a desktop that is already in front.
	back()
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		c.send(Event{Ev: "error", Error: "kms-host stopped playback: " + cause.Error()})
	} else {
		c.send(Event{Ev: "exit", Code: code, Signal: sig})
	}
}

// watchLateSwitch gives an unsuccessful VT_ACTIVATE another bounded interval
// to finish. Merely seeing the old VT still active is not enough: the desktop
// may release it later. The caller switches back before accepting more work.
func (h *Host) watchLateSwitch() {
	h.logf("watching for a late switch to VT %d for %s", h.Own, h.switchTimeout())
	deadline := time.NewTimer(h.switchTimeout())
	defer deadline.Stop()
	tick := time.NewTicker(h.poll())
	defer tick.Stop()
	readFailed := false
	for {
		cur, err := h.VT.Active()
		if err == nil && cur == h.Own {
			h.logf("late switch to VT %d completed; switching back", h.Own)
			return
		}
		if err != nil && !readFailed {
			h.logf("watching late switch: cannot read active VT: %v", err)
			readFailed = true
		}
		select {
		case <-deadline.C:
			h.logf("late-switch watch ended after %s; no switch to VT %d observed", h.switchTimeout(), h.Own)
			return
		case <-tick.C:
		}
	}
}

// switchBack restores the terminal and brings prev forward again.
func (h *Host) switchBack(prev int) {
	if err := h.VT.Restore(); err != nil {
		h.logf("restore terminal: %v", err)
	}
	if prev == h.Own {
		return
	}
	cur, err := h.VT.Active()
	if err == nil && cur == prev {
		return
	}
	// The ctx may be done already (the host is stopping): the switch back
	// gets its own deadline.
	if err := h.switchTo(context.Background(), prev); err != nil {
		h.logf("switch back to VT %d failed: %v (Ctrl+Alt+F%d gets there by hand)", prev, err, prev)
		return
	}
	h.logf("back on VT %d", prev)
}

// switchTo asks for VT n and waits until it is in front. This polls
// VT_GETSTATE rather than blocking in VT_WAITACTIVE: the ioctl cannot be
// cancelled, and a desktop that never lets go would hang the host for good.
func (h *Host) switchTo(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := h.VT.Activate(n); err != nil {
		return err
	}
	deadline := time.Now().Add(h.switchTimeout())
	for {
		cur, err := h.VT.Active()
		if err != nil {
			return err
		}
		if cur == n {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("VT %d still in front after %s", cur, h.switchTimeout())
		}
		select {
		case <-time.After(h.poll()):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type peerIdentity struct {
	pid, pidfd int // pidfd is -1 on the numeric PID path
}

// Check the uid before reading a request. For a watched connection, obtain
// a reference to the original socket peer while the socket fd is held.
func checkPeer(c net.Conn, watch bool) (peerIdentity, error) {
	peer := peerIdentity{pidfd: -1}
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return peer, nil // in-memory test connections
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return peer, err
	}
	var peerErr error
	err = raw.Control(func(fd uintptr) {
		var cred *syscall.Ucred
		cred, peerErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if peerErr != nil {
			return
		}
		if int(cred.Uid) != os.Getuid() || cred.Pid <= 0 {
			peerErr = fmt.Errorf("invalid peer credentials: uid %d pid %d", cred.Uid, cred.Pid)
			return
		}
		peer.pid = int(cred.Pid)
		if watch {
			peer.pidfd, peerErr = socketPIDFD(int(fd))
		}
	})
	if err != nil {
		return peer, err
	}
	return peer, peerErr
}

// Listen opens the host socket at path. A live host there refuses; a stale
// file (a host that was killed) is removed.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return nil, err
	}
	if err := checkSocketDir(path); err != nil {
		return nil, err
	}
	// Serialize manual and system-unit starts while replacing a stale endpoint.
	directory, err := os.Open(dirOf(path))
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	if err := syscall.Flock(int(directory.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("another kms-host is opening its socket: %w", err)
	}
	if _, err := os.Lstat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
			c.Close()
			return nil, fmt.Errorf("another kms-host is already listening on %s", path)
		} else if !noHost(err) {
			return nil, fmt.Errorf("cannot check existing kms-host socket: %w", err)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Do not follow a pre-existing symlink, including in the /tmp fallback.
// Both ends check before using the socket directory.
func checkSocketDir(path string) error {
	dir := dirOf(path)
	st, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("kms-host socket directory %s: %w", dir, err)
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || st.Mode() != os.ModeDir|0o700 || !ok || int(owner.Uid) != os.Getuid() {
		return fmt.Errorf("kms-host socket directory %s must be a real directory owned by uid %d with mode 0700 (no symlinks)", dir, os.Getuid())
	}
	return nil
}

func dirOf(path string) string {
	if i := strings.LastIndexByte(path, '/'); i > 0 {
		return path[:i]
	}
	return "."
}
