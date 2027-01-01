package player

import (
	"beamplay/internal/player/control"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Shrunk control sequence: look at a non-regular shader, then quit. A bad
// shader path must produce an error, rather than hold the input thread.
func TestLookFIFOLeavesQuitResponsive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shader.toml")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	p := advSequencesNew()
	done := make(chan []control.Reply, 1)
	go func() { done <- p.tick(control.Request{Cmd: "look", Path: path, ID: control.Line("look")}) }()
	select {
	case replies := <-done:
		if len(replies) != 1 || replies[0].OK {
			t.Fatalf("non-regular shader accepted: %+v", replies)
		}
	case <-time.After(500 * time.Millisecond):
		// A real client can still write quit to the server queue, but the
		// owner cannot read it while config.LayerFile waits for pipe EOF.
		p.l.srv.in <- controlMsg{kind: controlCommand, conn: p.cc, req: control.Request{Cmd: "quit", ID: control.Line("quit")}}
		// Release the deliberately blocked read before failing the test, so
		// no test goroutine or FIFO reader survives it.
		f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString("white_nits = 140\n")
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("input loop did not recover even after shader FIFO was closed")
		}
		t.Fatal("look at shader.toml FIFO blocked the input owner for 500 ms; queued quit could not run until another process wrote and closed the pipe")
	}
}
