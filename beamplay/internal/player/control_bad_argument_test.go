package player

import (
	"beamplay/internal/player/control"
	"beamplay/internal/testenv"
	"encoding/json"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// A socketpair exercises the production reader without binding a socket or
// accepting connections. Both endpoints stay inside the test process.
func TestBadArgumentReplyKeepsRequestID(t *testing.T) {
	testenv.RequireLocalSocket(t)
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("local socketpair unavailable: %v", err)
	}
	files := []*os.File{os.NewFile(uintptr(fds[0]), "server"), os.NewFile(uintptr(fds[1]), "client")}
	for _, f := range files {
		defer f.Close()
	}
	var ends [2]net.Conn
	for i, f := range files {
		ends[i], err = net.FileConn(f)
		f.Close()
		if err != nil {
			for _, c := range ends {
				if c != nil {
					c.Close()
				}
			}
			t.Fatal(err)
		}
	}
	defer ends[0].Close()
	defer ends[1].Close()
	srv := &ControlServer{in: make(chan controlMsg, 64), closing: make(chan struct{})}
	cc := &controlConn{c: ends[0].(*net.UnixConn), out: make(chan []byte, 256), stop: make(chan struct{}), done: make(chan struct{}), dropped: &atomic.Uint64{}}
	done := make(chan struct{})
	go func() { defer close(done); srv.reader(cc) }()
	defer func() {
		ends[1].Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("control reader did not stop")
		}
	}()
	line := []byte(`{"cmd":"pause","paused":"yes","id":23}`)
	req, decodeErr := control.DecodeRequest(line)
	if decodeErr == nil || string(req.ID) != "23" {
		t.Fatalf("fixture does not have an identifiable type error: %+v %v", req, decodeErr)
	}
	if _, err := ends[1].Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-cc.out:
		var reply control.Reply
		if err := json.Unmarshal(line, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.OK || string(reply.ID) != "23" {
			t.Fatalf("bad-argument reply lost request ID 23: %s", line)
		}
	case <-time.After(time.Second):
		t.Fatal("bad-argument reply did not arrive")
	}
}
