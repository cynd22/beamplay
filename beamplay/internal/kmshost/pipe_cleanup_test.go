package kmshost

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

type nativeTestVT struct{}

func (nativeTestVT) Active() (int, error) { return 3, nil }
func (nativeTestVT) Activate(int) error   { return nil }
func (nativeTestVT) Restore() error       { return nil }

type pipeTrackingRunner struct {
	ExecRunner
	pipe *os.File
}

func (r *pipeTrackingRunner) Start(args []string, dir string) (Process, error) {
	p, err := r.ExecRunner.Start(args, dir)
	if err == nil {
		r.pipe = p.Stderr().(*os.File)
	}
	return p, err
}

// Exercise the complete host lifecycle: after exit has been sent and handle
// returns, neither the process nor its stderr reader has any work left.
func TestHostClosesFinishedPipe(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-player")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := &pipeTrackingRunner{ExecRunner: ExecRunner{Binary: bin}}
	h := Host{VT: nativeTestVT{}, Own: 3, Runner: r}
	server, client := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() { h.handle(context.Background(), server); close(done) }()
	if err := json.NewEncoder(client).Encode(Request{Cmd: "play", Args: []string{"clip"}, Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(client)
	for {
		var ev Event
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		if ev.Ev == "exit" {
			break
		}
	}
	<-done
	defer r.pipe.Close()
	if _, err := r.pipe.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("finished child's stderr descriptor remains open after host drained EOF, reaped child and returned: Stat error=%v", err)
	}
}
