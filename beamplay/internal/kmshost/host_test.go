package kmshost

import (
	"beamplay/internal/testenv"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// actionLog gives console actions, server sends and client receipts one clock.
// Recording the send at Write entry catches an early event even if cleanup
// wins the scheduling race before the client gets to read it.
type action struct {
	kind string
	vt   int
	ev   Event
}

type actionLog struct {
	t       *testing.T
	mu      sync.Mutex
	actions []action // index + 1 is the sequence number
}

func (l *actionLog) record(a action) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.actions = append(l.actions, a)
	if a.kind == "sent" {
		l.assertReturnBeforeSend(a.ev)
	}
}

// Called under mu, at the server's Write entry (including failed writes).
func (l *actionLog) assertReturnBeforeSend(ev Event) {
	l.t.Helper()
	if ev.Ev != "exit" && ev.Ev != "error" {
		return
	}
	// These refusals have not acquired the console. In particular, busy
	// must leave the first player's terminal and screen alone.
	needsBack := !strings.HasPrefix(ev.Error, "busy:") && !strings.HasPrefix(ev.Error, "bad request:") &&
		!strings.Contains(ev.Error, "cannot read the active VT")
	if !needsBack {
		return
	}
	var restore, activateOwn, activeOwn, activeDesktop int
	for i, a := range l.actions[:len(l.actions)-1] {
		seq := i + 1
		switch a.kind {
		case "restore":
			restore = seq
		case "activate":
			if a.vt == 3 {
				activateOwn = seq
			}
		case "active":
			if a.vt == 3 {
				activeOwn = seq
			} else if a.vt == 2 {
				activeDesktop = seq
			}
		}
	}
	if restore == 0 || restore < activateOwn || (activateOwn != 0 && activeOwn > activeDesktop) {
		l.t.Errorf("terminal event sent before console return: send=%d restore=%d activateOwn=%d activeOwn=%d activeDesktop=%d: %+v", len(l.actions), restore, activateOwn, activeOwn, activeDesktop, ev)
	}
}

func (l *actionLog) received(ev Event) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.actions = append(l.actions, action{kind: "received", ev: ev})
	if ev.Ev != "exit" && ev.Ev != "error" {
		return
	}
	for _, a := range l.actions[:len(l.actions)-1] {
		if a.kind == "sent" && a.ev == ev {
			return // its smaller sequence number proves send preceded receipt
		}
	}
	l.t.Errorf("terminal event receipt %d has no earlier send: %+v", len(l.actions), ev)
}

type recordingListener struct {
	net.Listener
	log *actionLog
}

func (l recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &recordingConn{Conn: c, log: l.log}, nil
}

type recordingConn struct {
	net.Conn
	log     *actionLog
	t       *testing.T // non-nil on the client
	partial []byte
}

func (c *recordingConn) Write(p []byte) (int, error) {
	if c.t == nil {
		var ev Event
		if err := json.Unmarshal(bytes.TrimSpace(p), &ev); err != nil {
			panic(err)
		}
		c.log.record(action{kind: "sent", ev: ev})
	}
	return c.Conn.Write(p)
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.t != nil {
		c.partial = append(c.partial, p[:n]...)
		for {
			i := bytes.IndexByte(c.partial, '\n')
			if i < 0 {
				break
			}
			var ev Event
			if e := json.Unmarshal(c.partial[:i], &ev); e != nil {
				c.t.Error(e)
			}
			c.log.received(ev)
			c.partial = c.partial[i+1:]
		}
	}
	return n, err
}

// fakeVT is a console: Activate takes effect at the next Active unless stuck.
type fakeVT struct {
	log       *actionLog
	mu        sync.Mutex
	active    int
	pending   int
	stuck     bool
	activated []int
	restores  int
}

func (v *fakeVT) Active() (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pending != 0 && !v.stuck {
		v.active, v.pending = v.pending, 0
	}
	v.log.record(action{kind: "active", vt: v.active})
	return v.active, nil
}
func (v *fakeVT) Activate(n int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.activated = append(v.activated, n)
	v.pending = n
	v.log.record(action{kind: "activate", vt: n})
	return nil
}
func (v *fakeVT) Restore() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.restores++
	v.log.record(action{kind: "restore"})
	return nil
}
func (v *fakeVT) state() (int, []int, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.active, append([]int(nil), v.activated...), v.restores
}

// fakeProc is a player. script runs in its own goroutine with the stderr
// writer and the signals it gets; returning ends the process.
type fakeProc struct {
	r       *io.PipeReader
	w       *io.PipeWriter
	signals chan os.Signal
	done    chan struct{}
	code    int
	sig     string
	mu      sync.Mutex
	got     []os.Signal
}

func (p *fakeProc) Stderr() io.ReadCloser { return p.r }
func (p *fakeProc) Signal(s os.Signal) error {
	p.mu.Lock()
	p.got = append(p.got, s)
	p.mu.Unlock()
	select {
	case p.signals <- s:
	default:
	}
	return nil
}
func (p *fakeProc) Wait() (int, string) { <-p.done; return p.code, p.sig }
func (p *fakeProc) received() []os.Signal {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]os.Signal(nil), p.got...)
}

type fakeRunner struct {
	mu     sync.Mutex
	err    error
	script func(stderr io.Writer, signals <-chan os.Signal) (code int, sig string)
	procs  []*fakeProc
	args   [][]string
	dirs   []string
	vt     *fakeVT
	vtAt   []int // the VT in front when each player started
}

func (r *fakeRunner) Start(args []string, dir string) (Process, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.args = append(r.args, args)
	r.dirs = append(r.dirs, dir)
	if r.vt != nil {
		a, _, _ := r.vt.state()
		r.vtAt = append(r.vtAt, a)
	}
	if r.err != nil {
		return nil, r.err
	}
	pr, pw := io.Pipe()
	p := &fakeProc{r: pr, w: pw, signals: make(chan os.Signal, 8), done: make(chan struct{})}
	r.procs = append(r.procs, p)
	go func() {
		p.code, p.sig = r.script(pw, p.signals)
		pw.Close()
		close(p.done)
	}()
	return p, nil
}
func (r *fakeRunner) proc(i int) *fakeProc {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < len(r.procs) {
		return r.procs[i]
	}
	return nil
}

// untilSignal is a player that runs until SIGTERM (or SIGKILL) and exits
// like the real one: 0 on SIGTERM, 137 on SIGKILL.
func untilSignal(ignoreTerm bool) func(io.Writer, <-chan os.Signal) (int, string) {
	return func(w io.Writer, sig <-chan os.Signal) (int, string) {
		fmt.Fprintln(w, "event=display_start")
		for s := range sig {
			if s == syscall.SIGKILL {
				return 137, "killed"
			}
			if s == syscall.SIGTERM && !ignoreTerm {
				fmt.Fprintln(w, "event=display_shutdown")
				return 0, ""
			}
		}
		return 0, ""
	}
}

type rig struct {
	t       *testing.T
	vt      *fakeVT
	runner  *fakeRunner
	host    *Host
	sock    string
	cancel  context.CancelFunc
	served  chan error
	log     *syncBuffer
	actions *actionLog
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func newRig(t *testing.T, runner *fakeRunner) *rig {
	testenv.RequireLocalSocket(t)
	t.Helper()
	dir, err := os.MkdirTemp("", "kmshost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	actions := &actionLog{t: t}
	vt := &fakeVT{active: 2, log: actions}
	runner.vt = vt
	log := &syncBuffer{}
	h := &Host{VT: vt, Own: 3, Runner: runner, Log: log, Grace: 200 * time.Millisecond, SwitchTimeout: 300 * time.Millisecond, Poll: 5 * time.Millisecond}
	sock := filepath.Join(dir, "kms-host.sock")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &rig{t: t, vt: vt, runner: runner, host: h, sock: sock, cancel: cancel, served: make(chan error, 1), log: log, actions: actions}
	go func() { r.served <- h.Serve(ctx, recordingListener{Listener: ln, log: actions}) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.served:
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return")
		}
	})
	return r
}

func (r *rig) send(args ...string) (int, string) {
	var out syncBuffer
	s := &Sender{Socket: r.sock, Dial: r.dial, Stderr: &out}
	code := s.Run(args, "/clips")
	return code, out.String()
}

func (r *rig) dial(_ string) (net.Conn, error) {
	c, err := net.Dial("unix", r.sock)
	if err != nil {
		return nil, err
	}
	return &recordingConn{Conn: c, log: r.actions, t: r.t}, nil
}

func (r *rig) idle() {
	r.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.host.mu.Lock()
		p := r.host.playing
		r.host.mu.Unlock()
		if p == "" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatal("host still busy")
}

// The screen goes to the host's VT for the player and back afterwards; the
// player's stderr and exit code come through the sender unchanged.
func TestHostNormalRun(t *testing.T) {
	runner := &fakeRunner{script: func(w io.Writer, _ <-chan os.Signal) (int, string) {
		fmt.Fprintln(w, "event=display_start output=\"DP-1\"")
		fmt.Fprintln(w, "beamplay: done")
		return 0, ""
	}}
	r := newRig(t, runner)
	code, out := r.send("--control", "/run/x.sock", "/clips/a.mkv")
	if code != 0 {
		t.Fatalf("code %d, out %q", code, out)
	}
	for _, want := range []string{"event=display_start output=\"DP-1\"\n", "beamplay: done\n", "event=kms_send phase=exit code=0"} {
		if !strings.Contains(out, want) {
			t.Errorf("sender stderr misses %q:\n%s", want, out)
		}
	}
	active, activated, restores := r.vt.state()
	if active != 2 || !reflect.DeepEqual(activated, []int{3, 2}) || restores == 0 {
		t.Fatalf("active %d activated %v restores %d", active, activated, restores)
	}
	if !reflect.DeepEqual(runner.vtAt, []int{3}) {
		t.Fatalf("player started with VT %v in front, want 3", runner.vtAt)
	}
	if !reflect.DeepEqual(runner.args[0], []string{"play", "--kms", "--playback-bar", "--control", "/run/x.sock", "/clips/a.mkv"}) || runner.dirs[0] != "/clips" {
		t.Fatal(runner.args, runner.dirs)
	}
}

// A request made while the host's own VT is in front does not switch at all.
func TestHostAlreadyOnItsVT(t *testing.T) {
	runner := &fakeRunner{script: func(io.Writer, <-chan os.Signal) (int, string) { return 0, "" }}
	r := newRig(t, runner)
	r.vt.mu.Lock()
	r.vt.active = 3
	r.vt.mu.Unlock()
	if code, out := r.send("/clips/a.mkv"); code != 0 {
		t.Fatal(code, out)
	}
	if active, activated, _ := r.vt.state(); active != 3 || len(activated) != 0 {
		t.Fatal(active, activated)
	}
}

// Simulate a VT_ACTIVATE completing after both bounded waits have expired.
// The next request must recover the remembered desktop before switching in.
func TestHostUnexpectedOwnVTBeforeNextRequest(t *testing.T) {
	runner := &fakeRunner{script: func(io.Writer, <-chan os.Signal) (int, string) { return 0, "" }}
	r := newRig(t, runner)
	r.vt.mu.Lock()
	r.vt.stuck = true
	r.vt.mu.Unlock()
	if code, out := r.send("/clips/late.mkv"); code != ExitProtocol {
		t.Fatal(code, out)
	}
	r.idle()
	// Both waits ended without the switch. It completes now, while idle.
	r.vt.mu.Lock()
	r.vt.active, r.vt.pending, r.vt.stuck = 3, 0, false
	r.vt.mu.Unlock()
	if code, out := r.send("/clips/next.mkv"); code != 0 {
		t.Fatal(code, out)
	}
	r.idle()
	active, activated, _ := r.vt.state()
	if active != 2 || !reflect.DeepEqual(activated, []int{3, 2, 3, 2}) || len(runner.args) != 1 {
		t.Fatal(active, activated, runner.args)
	}
	if !strings.Contains(r.log.String(), "unexpected host VT 3 before request; returning to last desktop VT 2") {
		t.Fatal(r.log.String())
	}
}

func TestHostClientDisconnectsBeforePlayerStart(t *testing.T) {
	for _, phase := range []string{"switch", "settle"} {
		t.Run(phase, func(t *testing.T) {
			runner := &fakeRunner{script: untilSignal(false)}
			r := newRig(t, runner)
			if phase == "switch" {
				r.vt.mu.Lock()
				r.vt.stuck = true
				r.vt.mu.Unlock()
			} else {
				// Long enough to close deterministically inside the settle.
				r.host.Settle = time.Second
			}
			c, err := r.dial("")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			b, _ := json.Marshal(Request{Cmd: "play", Args: []string{"/clips/a.mkv"}, Cwd: "/clips"})
			if _, err := c.Write(append(b, '\n')); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				_, activated, _ := r.vt.state()
				if phase == "switch" && len(activated) != 0 || phase == "settle" && strings.Contains(r.log.String(), "on VT 3") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("host did not enter " + phase)
				}
				time.Sleep(time.Millisecond)
			}
			c.Close()
			if phase == "switch" {
				for !strings.Contains(r.log.String(), "watching for a late switch") {
					if time.Now().After(deadline) {
						t.Fatal("disconnect did not cancel switch", r.log.String())
					}
					time.Sleep(time.Millisecond)
				}
				r.vt.mu.Lock()
				r.vt.stuck = false
				r.vt.mu.Unlock()
			}
			r.idle()
			if len(runner.args) != 0 {
				t.Fatal("player started after sender disconnected")
			}
			if active, activated, restores := r.vt.state(); active != 2 || !reflect.DeepEqual(activated, []int{3, 2}) || restores != 1 {
				t.Fatal(active, activated, restores)
			}
			if !strings.Contains(r.log.String(), "sender stopped or disconnected before player start") {
				t.Fatal("cancellation not reported", r.log.String())
			}
		})
	}
}

// A connected sender must also hear startup cancellation only after cleanup.
func TestHostStartupCancelled(t *testing.T) {
	for _, phase := range []string{"switch", "settle"} {
		t.Run(phase, func(t *testing.T) {
			runner := &fakeRunner{script: untilSignal(false)}
			r := newRig(t, runner)
			if phase == "switch" {
				r.vt.mu.Lock()
				r.vt.stuck = true
				r.vt.mu.Unlock()
			} else {
				r.host.Settle = time.Second
			}
			c, err := r.dial("")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(3 * time.Second))
			enc := json.NewEncoder(c)
			if err := enc.Encode(Request{Cmd: "play", Args: []string{"/clips/a.mkv"}, Cwd: "/clips"}); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			waitFor := func(ready func() bool) {
				t.Helper()
				for !ready() {
					if time.Now().After(deadline) {
						t.Fatal("startup did not reach "+phase, r.log.String())
					}
					time.Sleep(time.Millisecond)
				}
			}
			waitFor(func() bool {
				_, activated, _ := r.vt.state()
				return phase == "switch" && len(activated) > 0 || phase == "settle" && strings.Contains(r.log.String(), "on VT 3")
			})
			if err := enc.Encode(Request{Cmd: "stop"}); err != nil {
				t.Fatal(err)
			}
			if phase == "switch" {
				waitFor(func() bool { return strings.Contains(r.log.String(), "watching for a late switch") })
				r.vt.mu.Lock()
				r.vt.stuck = false
				r.vt.mu.Unlock()
			}
			var ev Event
			if err := json.NewDecoder(c).Decode(&ev); err != nil {
				t.Fatal(err)
			}
			if ev.Ev != "error" || !strings.Contains(ev.Error, "sender stopped or disconnected before player start") {
				t.Fatal(ev)
			}
			r.idle()
			if len(runner.args) != 0 {
				t.Fatal("player started after cancellation")
			}
		})
	}
}

// A player that cannot be started: an error line, code 127, screen back.
func TestHostChildFailsToStart(t *testing.T) {
	runner := &fakeRunner{err: errors.New("exec: no such file")}
	r := newRig(t, runner)
	code, out := r.send("/clips/a.mkv")
	if code != 127 || !strings.Contains(out, "player did not start: exec: no such file") {
		t.Fatalf("code %d out %q", code, out)
	}
	if active, activated, _ := r.vt.state(); active != 2 || !reflect.DeepEqual(activated, []int{3, 2}) {
		t.Fatal(active, activated)
	}
	r.idle()
}

// A crash is reported as 128+signal and the screen still comes back.
func TestHostChildCrashes(t *testing.T) {
	runner := &fakeRunner{script: func(w io.Writer, _ <-chan os.Signal) (int, string) {
		fmt.Fprintln(w, "event=display_start")
		return 128 + 11, "segmentation fault"
	}}
	r := newRig(t, runner)
	code, out := r.send("/clips/a.mkv")
	if code != 139 || !strings.Contains(out, `signal="segmentation fault"`) {
		t.Fatalf("code %d out %q", code, out)
	}
	if active, _, restores := r.vt.state(); active != 2 || restores == 0 {
		t.Fatal(active, restores)
	}
	if !strings.Contains(r.log.String(), "player exited: code 139 signal segmentation fault") {
		t.Fatal(r.log.String())
	}
}

// The sender vanishing mid-play stops the player (SIGTERM, then SIGKILL
// when it ignores that), its stderr is still drained, and the screen comes
// back.
func TestHostClientDisconnectsMidPlay(t *testing.T) {
	runner := &fakeRunner{script: func(w io.Writer, sig <-chan os.Signal) (int, string) {
		fmt.Fprintln(w, "event=display_start")
		for s := range sig {
			if s == syscall.SIGKILL {
				return 137, "killed"
			}
			// Ignores SIGTERM, and writes far more than a pipe holds:
			// a host that stopped reading would block it here.
			for i := 0; i < 5000; i++ {
				fmt.Fprintf(w, "event=noise i=%d %s\n", i, strings.Repeat("x", 40))
			}
		}
		return 0, ""
	}}
	r := newRig(t, runner)
	c, err := r.dial("")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(Request{Cmd: "play", Args: []string{"/clips/a.mkv"}, Cwd: "/clips"})
	c.Write(append(b, '\n'))
	rd := bufio.NewReader(c)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, `"started"`) {
			break
		}
	}
	c.Close()
	r.idle()
	p := runner.proc(0)
	if got := p.received(); len(got) < 2 || got[0] != syscall.SIGTERM || got[len(got)-1] != syscall.SIGKILL {
		t.Fatalf("signals %v, want SIGTERM then SIGKILL", got)
	}
	if active, _, _ := r.vt.state(); active != 2 {
		t.Fatal(active)
	}
}

// One playback at a time: a second request is refused with its own exit
// code while the first plays on.
func TestHostSecondRequestWhileBusy(t *testing.T) {
	runner := &fakeRunner{script: untilSignal(false)}
	r := newRig(t, runner)
	first := make(chan int, 1)
	go func() { code, _ := r.send("/clips/a.mkv"); first <- code }()
	deadline := time.Now().Add(3 * time.Second)
	for runner.proc(0) == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	code, out := r.send("/clips/b.mkv")
	if code != ExitBusy || !strings.Contains(out, "busy: kms-host is already playing /clips/a.mkv") {
		t.Fatalf("code %d out %q", code, out)
	}
	busy, err := (&Sender{Socket: r.sock, Dial: r.dial}).Ping()
	if err != nil || !busy {
		t.Fatal(busy, err)
	}
	if active, _, restores := r.vt.state(); active != 3 || restores != 0 {
		t.Fatal("busy refusal disturbed the first player's console", active, restores)
	}
	runner.proc(0).Signal(syscall.SIGTERM)
	if c := <-first; c != 0 {
		t.Fatal(c)
	}
	if len(runner.args) != 1 {
		t.Fatal("second request started a player")
	}
}

// Stopping the host (Ctrl+C or SIGTERM) stops the player, switches back and
// tells the sender the exit.
func TestHostToldToStop(t *testing.T) {
	runner := &fakeRunner{script: untilSignal(false)}
	r := newRig(t, runner)
	got := make(chan int, 1)
	go func() { code, _ := r.send("/clips/a.mkv"); got <- code }()
	deadline := time.Now().Add(3 * time.Second)
	for runner.proc(0) == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.cancel()
	select {
	case err := <-r.served:
		r.served <- err
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return")
	}
	if code := <-got; code != 0 {
		t.Fatal(code)
	}
	if active, _, _ := r.vt.state(); active != 2 {
		t.Fatal(active)
	}
	if _, err := os.Stat(r.sock); !os.IsNotExist(err) {
		t.Fatal("socket left behind", err)
	}
}

// The sender's own SIGTERM (the library giving up) becomes stop; a second
// one becomes kill.
func TestSenderForwardsTermination(t *testing.T) {
	runner := &fakeRunner{script: untilSignal(true)}
	r := newRig(t, runner)
	r.host.Grace = time.Minute // only the second signal may kill
	sig := make(chan os.Signal, 2)
	var out syncBuffer
	s := &Sender{Socket: r.sock, Dial: r.dial, Stderr: &out, Signals: sig}
	got := make(chan int, 1)
	go func() { got <- s.Run([]string{"/clips/a.mkv"}, "/clips") }()
	deadline := time.Now().Add(3 * time.Second)
	for runner.proc(0) == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	sig <- syscall.SIGTERM
	for len(runner.proc(0).received()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := runner.proc(0).received(); !reflect.DeepEqual(got, []os.Signal{syscall.SIGTERM}) {
		t.Fatalf("first termination should only ask for quit: %v", got)
	}
	if active, _, restores := r.vt.state(); active != 3 || restores != 0 {
		t.Fatalf("screen returned before stuck player died: active %d restores %d", active, restores)
	}
	sig <- syscall.SIGTERM
	if code := <-got; code != 137 {
		t.Fatalf("code %d out %q", code, out.String())
	}
	if p := runner.proc(0).received(); !reflect.DeepEqual(p, []os.Signal{syscall.SIGTERM, syscall.SIGKILL}) {
		t.Fatal(p)
	}
	r.idle()
	if active, activated, restores := r.vt.state(); active != 2 || !reflect.DeepEqual(activated, []int{3, 2}) || restores != 1 {
		t.Fatalf("stuck player's terminal was not restored: active %d activated %v restores %d", active, activated, restores)
	}
}

// A timed-out or cancelled VT_ACTIVATE may still finish. The host must keep
// watching while busy, start no player, and undo that late switch even on stop.
func TestHostLateSwitchReturns(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			runner := &fakeRunner{script: untilSignal(false)}
			r := newRig(t, runner)
			r.vt.mu.Lock()
			r.vt.stuck = true
			r.vt.mu.Unlock()
			got := make(chan int, 1)
			go func() { code, _ := r.send("/clips/a.mkv"); got <- code }()
			deadline := time.Now().Add(3 * time.Second)
			for {
				_, activated, _ := r.vt.state()
				if len(activated) > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("host did not request a switch")
				}
				time.Sleep(time.Millisecond)
			}
			if cancelled {
				r.cancel()
			}
			for !strings.Contains(r.log.String(), "watching for a late switch") {
				if time.Now().After(deadline) {
					t.Fatal("host did not watch for late switch", r.log.String())
				}
				time.Sleep(time.Millisecond)
			}
			if !cancelled {
				if code, out := r.send("/clips/b.mkv"); code != ExitBusy {
					t.Fatal("accepted work during recovery", code, out)
				}
			}
			// Release only after the initial switch has failed. The next poll
			// observes the still-pending VT_ACTIVATE taking effect.
			r.vt.mu.Lock()
			r.vt.stuck = false
			r.vt.mu.Unlock()
			select {
			case code := <-got:
				if code != ExitProtocol {
					t.Fatal(code)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("late-switch recovery did not finish")
			}
			r.idle()
			if len(runner.args) != 0 {
				t.Fatal("player started after failed switch")
			}
			if active, activated, restores := r.vt.state(); active != 2 || !reflect.DeepEqual(activated, []int{3, 2}) || restores != 1 {
				t.Fatal(active, activated, restores)
			}
			for _, want := range []string{"late switch to VT 3 completed; switching back", "back on VT 2"} {
				if !strings.Contains(r.log.String(), want) {
					t.Fatal("recovery not logged", r.log.String())
				}
			}
		})
	}
}

// A VT that never comes forward: refused, no player, the old VT stays.
func TestHostSwitchFails(t *testing.T) {
	runner := &fakeRunner{script: func(io.Writer, <-chan os.Signal) (int, string) { return 0, "" }}
	r := newRig(t, runner)
	r.vt.mu.Lock()
	r.vt.stuck = true
	r.vt.mu.Unlock()
	start := time.Now()
	code, out := r.send("/clips/a.mkv")
	if code != ExitProtocol || !strings.Contains(out, "switch to VT 3 failed") {
		t.Fatalf("code %d out %q", code, out)
	}
	if len(runner.args) != 0 {
		t.Fatal("player started without the VT")
	}
	if active, _, _ := r.vt.state(); active != 2 {
		t.Fatal(active)
	}
	if time.Since(start) > 2*time.Second || !strings.Contains(r.log.String(), "late-switch watch ended") {
		t.Fatal("late-switch recovery was not bounded/logged", r.log.String())
	}
}

// Bad requests are refused without touching the VT.
func TestHostBadRequests(t *testing.T) {
	runner := &fakeRunner{script: func(io.Writer, <-chan os.Signal) (int, string) { return 0, "" }}
	r := newRig(t, runner)
	for _, line := range []string{"nonsense", `{"cmd":"play","cwd":"/x"}`, `{"cmd":"play","args":["a"],"cwd":"rel"}`, `{"cmd":"rm"}`} {
		c, err := r.dial("")
		if err != nil {
			t.Fatal(err)
		}
		c.Write([]byte(line + "\n"))
		reply, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		if !strings.Contains(reply, `"error"`) || !strings.Contains(reply, "bad request") {
			t.Errorf("%s: %s", line, reply)
		}
	}
	// A connection that says nothing (the library's liveness check) is fine.
	c, _ := r.dial("")
	c.Close()
	if _, activated, restores := r.vt.state(); len(activated) != 0 || restores != 0 || len(runner.args) != 0 {
		t.Fatal(activated, restores, runner.args)
	}
}

func TestSenderNoHost(t *testing.T) {
	testenv.RequireLocalSocket(t)
	var out bytes.Buffer
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Sender{Socket: filepath.Join(dir, "none.sock"), Stderr: &out}
	if code := s.Run([]string{"/clips/a.mkv"}, "/"); code != ExitNoHost {
		t.Fatal(code)
	}
	if lines := strings.Count(out.String(), "\n"); lines != 1 || !strings.Contains(out.String(), "no kms-host is running") || !strings.Contains(out.String(), "beamplay kms-host") {
		t.Fatalf("%q", out.String())
	}
	if _, err := s.Ping(); err == nil {
		t.Fatal("ping without a host")
	}
}

// A stale socket file (a host that was killed) is replaced; a live host is
// not.
func TestListenStaleAndLive(t *testing.T) {
	testenv.RequireLocalSocket(t)
	dir, _ := os.MkdirTemp("", "kmshost")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "kms-host.sock")
	os.WriteFile(path, nil, 0o600)
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatal(st.Mode())
	}
	if _, err := Listen(path); err == nil || !strings.Contains(err.Error(), "already listening") {
		t.Fatal(err)
	}
}

func TestSocketDirectoryRefusesUnsafePaths(t *testing.T) {
	for _, kind := range []string{"mode", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "runtime")
			if kind == "mode" {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(t.TempDir(), dir); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "kms-host.sock")
			const want = "must be a real directory owned by uid"
			if ln, err := Listen(path); err == nil {
				ln.Close()
				t.Fatal("unsafe host directory accepted")
			} else if !strings.Contains(err.Error(), want) {
				t.Fatal(err)
			}
			var out bytes.Buffer
			s := &Sender{Socket: path, Stderr: &out}
			if code := s.Run([]string{"/clips/a.mkv"}, "/"); code != ExitNoHost || !strings.Contains(out.String(), want) {
				t.Fatal(code, out.String())
			}
			if _, err := s.Ping(); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatal("ping accepted unsafe directory", err)
			}
		})
	}
}

func TestDisplayFlags(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{[]string{"/a.mkv"}, []string{"--reference-nits", "270", "--peak-nits", "400", "/a.mkv"}},
		{[]string{"--control", "/s", "--peak-nits", "900", "-reference-nits=10", "--kms", "--look", "/l.toml", "/a.mkv"},
			[]string{"--reference-nits", "270", "--peak-nits", "400", "--control", "/s", "--look", "/l.toml", "/a.mkv"}},
		{[]string{"--peak-nits=900", "--fullscreen", "--peak-nits"}, // a file named like a flag stays the file
			[]string{"--reference-nits", "270", "--peak-nits", "400", "--fullscreen", "--peak-nits"}},
	}
	for _, c := range cases {
		if got := DisplayFlags(c.in, 270, 400); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %v", c.in, got)
		}
	}
	if got := DisplayFlags([]string{"/a"}, 203.5, 465.489); got[1] != "203.5" || got[3] != "465.489" {
		t.Fatal(got)
	}
}

// An in-memory connection exercises both ends of the real relay and runner.
// The fake executable checks how many commands the host starts on its VT.
func TestHostListHandover(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "beamplay")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >&2\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Friday night.m3u")
	vt := &fakeVT{active: 2, log: &actionLog{t: t}}
	h := Host{VT: vt, Own: 3, Runner: ExecRunner{Binary: binary}}
	var log bytes.Buffer
	client, server := net.Pipe()
	go h.handle(context.Background(), server)
	s := Sender{Dial: func(string) (net.Conn, error) { return client, nil }, Stderr: &log}
	req := Request{Cmd: "list", Cwd: dir, Args: []string{"--resume", "--file", path}}
	if code := s.RunRequest(req); code != 0 || !strings.Contains(log.String(), "list\nplay\n--playback-bar\n--resume\n--file\n"+path+"\n") {
		t.Fatalf("code %d, log %q", code, log.String())
	}
	if active, switches, restores := vt.state(); active != 2 || restores != 1 || !reflect.DeepEqual(switches, []int{3, 2}) {
		t.Fatal(active, switches, restores)
	}
}
