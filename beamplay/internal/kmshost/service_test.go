package kmshost

import (
	"beamplay/internal/testenv"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLoginSignals(t *testing.T) {
	runLoginFixture(t, "session_signals")
}

func TestDesktopAdmission(t *testing.T) {
	runLoginFixture(t, "session_admission")
}

func runLoginFixture(t *testing.T, name string) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("cc", "testdata/"+name+".c", "-lsystemd", "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile: %s: %v", out, err)
	}
	if out, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("signals: %s: %v", out, err)
	}
}

func TestReadiness(t *testing.T) {
	for _, tc := range []struct {
		name     string
		answers  []error
		startErr error
		starts   int
		want     string
	}{
		{"already waiting", []error{nil}, nil, 0, ""},
		{"late socket", []error{os.ErrNotExist, syscall.ECONNREFUSED, nil}, nil, 1, ""},
		{"unsafe socket", []error{os.ErrPermission}, nil, 0, "permission"},
		{"wrong answer", []error{os.ErrNotExist, errors.New("bad pong")}, nil, 1, "bad pong"},
		{"PAM failure", []error{os.ErrNotExist}, errors.New("unit failed"), 1, "unit failed"},
		{"startup timeout", []error{os.ErrNotExist}, nil, 1, "deadline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			answers := tc.answers
			ping := func() (bool, error) {
				e := answers[0]
				if len(answers) > 1 {
					answers = answers[1:]
				}
				return false, e
			}
			starts := 0
			err := waitConsole(ctx, ping, func(context.Context) error { starts++; return tc.startErr }, time.Millisecond)
			if starts != tc.starts || (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("starts=%d error=%v", starts, err)
			}
		})
	}
}

func TestHelperExitsAfterReadinessPing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dialErr error
		starts  int
	}{
		{"restarted helper accepts playlist", nil, 1},
		{"restarted helper also disappears", syscall.ECONNREFUSED, 1},
		{"unreachable socket", os.ErrPermission, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			online := true
			starts, dials := 0, 0
			s := Sender{Stderr: io.Discard}
			s.RetryStart = func() error {
				return waitConsole(ctx, func() (bool, error) {
					if !online {
						return false, os.ErrNotExist
					}
					return false, nil
				}, func(context.Context) error {
					starts++
					online = true
					return nil
				}, time.Millisecond)
			}
			req := Request{Cmd: "list", Args: []string{"--resume", "--file", "/list"}, Cwd: "/"}
			s.Dial = func(string) (net.Conn, error) {
				dials++
				if tc.dialErr == os.ErrPermission {
					return nil, tc.dialErr
				}
				if !online {
					return nil, os.ErrNotExist
				}
				if tc.dialErr != nil {
					return nil, tc.dialErr
				}
				server, client := net.Pipe()
				go func() {
					defer server.Close()
					server.SetDeadline(time.Now().Add(time.Second))
					var got Request
					if err := json.NewDecoder(server).Decode(&got); err != nil || !reflect.DeepEqual(got, req) {
						t.Errorf("playlist request %+v, error %v", got, err)
					}
					json.NewEncoder(server).Encode(Event{Ev: "exit"})
				}()
				return client, nil
			}
			if err := s.RetryStart(); err != nil || starts != 0 {
				t.Fatalf("initial ping: %d starts, error %v", starts, err)
			}
			online = false // The ping answered immediately before idle shutdown.
			code := s.RunRequestContext(ctx, req)
			want := 0
			if tc.dialErr != nil {
				want = ExitNoHost
			}
			if code != want || starts != tc.starts || dials != tc.starts+1 {
				t.Fatalf("exit %d, starts %d, connection attempts %d", code, starts, dials)
			}
		})
	}
}

func TestProtectedHandover(t *testing.T) {
	for _, tc := range []struct{ name, phase, cause string }{
		{"locked playlist", "refuse", "locked"},
		{"unidentified sender", "refuse", "no desktop login"},
		{"sleep during settle", "pending", "sleep transition"},
		{"lock during playback", "playing", "desktop locked"},
		{"logout during playback", "playing", "session removed"},
		{"bus failure during playback", "playing", "login service lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions := &actionLog{t: t}
			vt := &fakeVT{active: 2, log: actions}
			r := &fakeRunner{script: untilSignal(true)}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			h := Host{VT: vt, Own: 3, Runner: r, Grace: 5 * time.Millisecond}
			if tc.phase == "pending" {
				h.Settle = time.Second
			}
			released := false
			h.watch = func(_ context.Context, _ peerIdentity, fg int) (context.Context, func(), error) {
				if fg != 2 {
					t.Errorf("checked VT %d", fg)
				}
				if tc.phase == "refuse" {
					return nil, nil, errors.New(tc.cause)
				}
				return ctx, func() {
					active, _, _ := vt.state()
					if active != 2 {
						t.Errorf("released sleep delay on VT %d", active)
					}
					released = true
				}, nil
			}
			server, client := net.Pipe()
			defer client.Close()
			client.SetDeadline(time.Now().Add(2 * time.Second))
			done := make(chan struct{})
			go func() { h.handle(context.Background(), server); close(done) }()
			req := Request{Cmd: "list", Cwd: "/", Args: []string{"--resume", "--file", "/list"}}
			if err := json.NewEncoder(client).Encode(req); err != nil {
				t.Fatal(err)
			}
			if tc.phase == "pending" {
				deadline := time.Now().Add(time.Second)
				for {
					active, _, _ := vt.state()
					if active == 3 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("no activation")
					}
					time.Sleep(time.Millisecond)
				}
				cancel(errors.New(tc.cause))
			}
			dec := json.NewDecoder(client)
			for {
				var ev Event
				if err := dec.Decode(&ev); err != nil {
					t.Fatal(err)
				}
				if ev.Ev == "started" && tc.phase == "playing" {
					cancel(errors.New(tc.cause))
				}
				if ev.Ev == "error" {
					if !strings.Contains(ev.Error, tc.cause) {
						t.Fatal(ev)
					}
					break
				}
			}
			<-done
			active, switched, _ := vt.state()
			if active != 2 || released != (tc.phase != "refuse") {
				t.Fatalf("active=%d released=%v", active, released)
			}
			if tc.phase == "refuse" && len(switched) != 0 {
				t.Fatal(switched)
			}
			if tc.phase == "playing" {
				if got := r.proc(0).received(); !reflect.DeepEqual(got, []os.Signal{syscall.SIGTERM, syscall.SIGKILL}) {
					t.Fatal(got)
				}
			} else if r.proc(0) != nil {
				t.Fatal("player started")
			}
		})
	}
}

func TestUnusedServiceExits(t *testing.T) {
	ln := &failingListener{failed: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	h := Host{IdleTimeout: 10 * time.Millisecond}
	if err := h.Serve(ctx, ln); err != nil || ctx.Err() != nil {
		t.Fatalf("idle exit: %v / %v", err, ctx.Err())
	}
}

func TestServiceStaysUntilPlaybackEnds(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	ln := &failingListener{first: server, failed: make(chan struct{})}
	runner := &fakeRunner{script: untilSignal(false)}
	h := Host{VT: nativeTestVT{}, Own: 3, Runner: runner, IdleTimeout: 50 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- h.Serve(ctx, ln) }()
	if err := json.NewEncoder(client).Encode(Request{Cmd: "play", Cwd: "/", Args: []string{"clip"}}); err != nil {
		t.Fatal(err)
	}
	var ev Event
	if err := json.NewDecoder(client).Decode(&ev); err != nil || ev.Ev != "started" {
		t.Fatalf("start %v, %v", ev, err)
	}
	select {
	case <-served:
		t.Fatal("exited during playback")
	case <-time.After(2 * h.IdleTimeout):
	}
	client.Close() // sender disappears with its library
	if err := <-served; err != nil || ctx.Err() != nil {
		t.Fatalf("did not exit after disconnect: %v, %v", err, ctx.Err())
	}
	if got := runner.proc(0).received(); !reflect.DeepEqual(got, []os.Signal{syscall.SIGTERM}) {
		t.Fatal(got)
	}
}

func TestSocketPeerIdentity(t *testing.T) {
	testenv.RequireLocalSocket(t)
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pair[1])
	file := os.NewFile(uintptr(pair[0]), "peer")
	c, err := net.FileConn(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := checkPeer(c, false)
	if err != nil || peer.pid != os.Getpid() || peer.pidfd != -1 {
		t.Fatalf("manual peer %+v: %v", peer, err)
	}
	peer, err = checkPeer(c, true)
	if err != nil || peer.pid != os.Getpid() {
		t.Fatalf("service peer %+v: %v", peer, err)
	}
	fd := peer.pidfd
	if fd < 0 {
		t.Skip("kernel or libsystemd lacks a socket peer pidfd")
	}
	defer syscall.Close(fd)
	info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if err != nil || !strings.Contains(string(info), fmt.Sprintf("Pid:\t%d\n", os.Getpid())) {
		t.Fatalf("wrong pidfd: %s, %v", info, err)
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
		t.Fatalf("pidfd flags %d: %v", flags, errno)
	}
}

func TestPingPreservesIdleTimeAndLineLimit(t *testing.T) {
	before := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		size int
		want string
	}{
		{maxRequestLine, "pong"}, {maxRequestLine + 1, "error"},
	} {
		h := Host{idleSince: before}
		server, client := net.Pipe()
		client.SetDeadline(time.Now().Add(time.Second))
		done := make(chan struct{})
		go func() { h.handle(context.Background(), server); close(done) }()
		line := `{"cmd":"ping"}`
		line += strings.Repeat(" ", tc.size-len(line)-1)
		if tc.want == "pong" {
			line += "\n"
		} // the oversized request never sends a newline
		if _, err := io.WriteString(client, line); err != nil {
			t.Fatal(err)
		}
		var ev Event
		if err := json.NewDecoder(client).Decode(&ev); err != nil || ev.Ev != tc.want {
			t.Fatalf("line length %d: %+v, %v", tc.size, ev, err)
		}
		client.Close()
		<-done
		if h.idleSince != before {
			t.Fatal("ping extended helper lifetime")
		}
	}
}

type shortReadDeadline struct{ net.Conn }

func (c shortReadDeadline) SetReadDeadline(d time.Time) error {
	if !d.IsZero() {
		d = time.Now().Add(100 * time.Millisecond)
	}
	return c.Conn.SetReadDeadline(d)
}

func TestControlLineBoundsAndConsoleText(t *testing.T) {
	for _, input := range []string{"{", strings.Repeat(" ", maxRequestLine)} {
		r := &fakeRunner{script: untilSignal(false)}
		status := make(chan string, 2)
		h := Host{VT: nativeTestVT{}, Own: 3, Runner: r, Status: func(s string) { status <- s }}
		server, client := net.Pipe()
		defer client.Close()
		client.SetDeadline(time.Now().Add(3 * time.Second))
		done := make(chan struct{})
		go func() { h.handle(context.Background(), shortReadDeadline{server}); close(done) }()
		name := "a\x1b[31m\nmovie"
		if err := json.NewEncoder(client).Encode(Request{Cmd: "play", Cwd: "/", Args: []string{name}}); err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(client)
		var ev Event
		if err := dec.Decode(&ev); err != nil || ev.Ev != "started" {
			t.Fatalf("start: %+v %v", ev, err)
		}
		if got := <-status; got != fmt.Sprintf("playing %q", name) {
			t.Fatalf("console text %q", got)
		}
		// Silence for longer than the test deadline must allow the film to continue.
		time.Sleep(150 * time.Millisecond)
		if _, err := io.WriteString(client, input); err != nil {
			t.Fatal(err)
		}
		for ev.Ev != "exit" {
			if err := dec.Decode(&ev); err != nil {
				t.Fatal(err)
			}
		}
		<-done
		if got := r.proc(0).received(); !reflect.DeepEqual(got, []os.Signal{syscall.SIGTERM}) {
			t.Fatal(got)
		}
	}
}

func TestServiceTerminationReapsPlayer(t *testing.T) {
	// Deliver SIGTERM to an isolated helper so the test runner keeps its own signal handlers.
	if os.Getenv("BEAMPLAY_TEST_SERVICE_TERM") == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestServiceTerminationReapsPlayer$")
		cmd.Env = append(os.Environ(), "BEAMPLAY_TEST_SERVICE_TERM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("helper: %s: %v", out, err)
		}
		return
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-player")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntrap '' TERM\necho ready >&2\nexec sleep 5\n"), 0755); err != nil {
		t.Fatal(err)
	}
	server, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(4 * time.Second))
	ln := &failingListener{first: server, failed: make(chan struct{})}
	vt := &fakeVT{active: 2, log: &actionLog{t: t}}
	h := Host{VT: vt, Own: 3, Runner: ExecRunner{Binary: bin}}
	if h.watch != nil || h.IdleTimeout != 0 {
		t.Fatal("manual login unexpectedly requires desktop services")
	}
	h.EnableOnDemand()
	if h.watch == nil || h.IdleTimeout <= 0 {
		t.Fatal("on-demand login is unguarded")
	}
	h.watch = func(ctx context.Context, _ peerIdentity, _ int) (context.Context, func(), error) {
		return ctx, func() {}, nil
	}
	served := make(chan error, 1)
	go func() { served <- h.ServeUntilSignal(ln) }()
	if err := json.NewEncoder(client).Encode(Request{Cmd: "play", Cwd: dir, Args: []string{"clip"}}); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(client)
	var ev Event
	for {
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		if ev.Ev == "stderr" && ev.Line == "ready" {
			if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		}
		if ev.Ev == "exit" {
			break
		}
	}
	if ev.Code != 137 || ev.Signal != "killed" {
		t.Fatalf("stubborn player: %+v", ev)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if active, _, restored := vt.state(); active != 2 || restored == 0 {
		t.Fatalf("VT %d, restored %d", active, restored)
	}
}
