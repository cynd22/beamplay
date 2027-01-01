package player

// Control socket (ui/PROTOCOL.md section 1): a unix stream socket, one
// client, newline-delimited JSON both ways. Socket I/O runs on its own
// goroutines; the input loop exchanges messages with them through channels
// it reads without blocking once per tick. Nothing here touches the render
// thread.

import (
	"beamplay/internal/player/control"
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// ControlProtocolVersion is the hello "version".
const ControlProtocolVersion = control.ProtocolVersion

// controlWriteTimeout bounds one blocked write: a client that stops reading
// for this long is disconnected instead of growing a queue.
const controlWriteTimeout = 5 * time.Second

// controlMaxLine is the longest command line accepted.
const controlMaxLine = 64 << 10

type controlMsgKind int

const (
	controlConnect controlMsgKind = iota
	controlCommand
	controlDisconnect
)

type controlMsg struct {
	kind controlMsgKind
	conn *controlConn
	req  control.Request
}

// ControlServer listens on the socket and owns its connections. Methods
// other than Close are used only by the input loop (controlLoop).
type ControlServer struct {
	path      string
	ln        *net.UnixListener
	in        chan controlMsg
	busy      atomic.Bool
	closing   chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	conn      *controlConn
	dropped   atomic.Uint64 // all connections, including ones already disconnected
}

type controlConn struct {
	c        *net.UnixConn
	out      chan []byte
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	dropped  *atomic.Uint64
}

// ListenControl creates the socket at path. A live socket there (another
// player) is refused; a stale one (nothing accepting) is replaced; any other
// file is left alone and refused.
func ListenControl(path string) (*ControlServer, error) {
	if path == "" {
		return nil, errors.New("control: empty socket path")
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("control: %s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
			c.Close()
			return nil, fmt.Errorf("control: %s is in use by a running player", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("control: remove stale socket: %w", err)
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	ln.SetUnlinkOnClose(true)
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("control: %w", err)
	}
	s := &ControlServer{path: path, ln: ln, in: make(chan controlMsg, 64), closing: make(chan struct{})}
	go s.accept()
	return s, nil
}

// Path is the socket path.
func (s *ControlServer) Path() string { return s.path }

func (s *ControlServer) accept() {
	for {
		c, err := s.ln.AcceptUnix()
		if err != nil {
			select {
			case <-s.closing:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if !s.busy.CompareAndSwap(false, true) {
			c.SetWriteDeadline(time.Now().Add(time.Second))
			c.Write(control.Line(control.Error{Ev: "error", Error: "busy"}))
			c.Close()
			continue
		}
		cc := &controlConn{c: c, out: make(chan []byte, 256), stop: make(chan struct{}), done: make(chan struct{}), dropped: &s.dropped}
		s.mu.Lock()
		s.conn = cc
		s.mu.Unlock()
		go cc.writer()
		if !s.deliver(controlMsg{kind: controlConnect, conn: cc}) {
			cc.shutdown(0)
			return
		}
		go s.reader(cc)
	}
}

// deliver hands a message to the input loop; false once the server closes.
func (s *ControlServer) deliver(m controlMsg) bool {
	select {
	case s.in <- m:
		return true
	case <-s.closing:
		return false
	}
}

func (s *ControlServer) reader(cc *controlConn) {
	defer func() {
		s.deliver(controlMsg{kind: controlDisconnect, conn: cc})
		cc.shutdown(0)
		s.mu.Lock()
		if s.conn == cc {
			s.conn = nil
		}
		s.mu.Unlock()
		s.busy.Store(false)
	}()
	sc := bufio.NewScanner(cc.c)
	sc.Buffer(make([]byte, 4096), controlMaxLine)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		req, err := control.DecodeRequest(line)
		if err != nil {
			cc.send(control.Line(control.Reply{Ev: "reply", ID: req.ID, Error: "bad json: " + err.Error()}))
			continue
		}
		if !s.deliver(controlMsg{kind: controlCommand, conn: cc, req: req}) {
			return
		}
	}
}

// send queues one line without blocking; a full queue drops it.
func (cc *controlConn) send(line []byte) {
	select {
	case cc.out <- line:
	default:
		cc.dropped.Add(1)
	}
}

func (cc *controlConn) writer() {
	defer close(cc.done)
	defer cc.c.Close()
	write := func(line []byte) bool {
		cc.c.SetWriteDeadline(time.Now().Add(controlWriteTimeout))
		_, err := cc.c.Write(line)
		return err == nil
	}
	for {
		select {
		case line := <-cc.out:
			if !write(line) {
				return
			}
		case <-cc.stop:
			for {
				select {
				case line := <-cc.out:
					if !write(line) {
						return
					}
				default:
					return
				}
			}
		}
	}
}

// shutdown flushes queued lines (waiting at most wait) and closes.
func (cc *controlConn) shutdown(wait time.Duration) {
	cc.stopOnce.Do(func() { close(cc.stop) })
	if wait <= 0 {
		return
	}
	select {
	case <-cc.done:
	case <-time.After(wait):
		cc.c.Close()
	}
}

// Close flushes the current client's queue (the exit event) briefly, then
// closes it and removes the socket.
func (s *ControlServer) Close() {
	s.closeOnce.Do(func() {
		close(s.closing)
		s.ln.Close()
		s.mu.Lock()
		cc := s.conn
		s.mu.Unlock()
		if cc != nil {
			cc.shutdown(300 * time.Millisecond)
		}
		os.Remove(s.path)
		if n := s.dropped.Load(); n != 0 {
			fmt.Fprintf(os.Stderr, "event=control_drops count=%d\n", n)
		}
	})
}
