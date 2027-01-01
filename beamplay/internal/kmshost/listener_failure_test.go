package kmshost

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// A listener with one in-memory connection, then an injected Accept failure.
// No sockets, terminal or display are opened.
type failingListener struct {
	first  net.Conn
	failed chan struct{}
	once   sync.Once
}

func (l *failingListener) Accept() (net.Conn, error) {
	if l.first != nil {
		c := l.first
		l.first = nil
		return c, nil
	}
	<-l.failed
	return nil, net.ErrClosed
}
func (l *failingListener) Close() error { l.once.Do(func() { close(l.failed) }); return nil }
func (*failingListener) Addr() net.Addr { return nil }

// Serve promises to finish when its listener fails. Its handler must be
// cancelled before waiting for it, or the error is hidden until playback ends.
func TestListenerFailureStopsHost(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	ln := &failingListener{first: server, failed: make(chan struct{})}
	defer ln.Close()
	r := &fakeRunner{script: untilSignal(false)}
	h := Host{VT: nativeTestVT{}, Own: 3, Runner: r, Grace: 20 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- h.Serve(ctx, ln) }()
	if err := json.NewEncoder(client).Encode(Request{Cmd: "play", Args: []string{"clip"}, Cwd: "/"}); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(client)
	var ev Event
	if err := dec.Decode(&ev); err != nil || ev.Ev != "started" {
		t.Fatalf("start: %+v %v", ev, err)
	}
	// Drain stderr/exit so host writes cannot account for a failure to return.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for dec.Decode(&ev) == nil {
		}
	}()
	ln.Close()
	select {
	case err := <-served:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("lost listener error: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		got := r.proc(0).received()
		// Release the broken path before failing; leave no player/goroutines.
		cancel()
		<-served
		<-drained
		t.Fatalf("Serve hung after Accept failed; player received signals=%v (want stop and listener error)", got)
	}
}
