package player

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A FIFO is a deterministic stand-in for media I/O that stops delivering
// bytes. No sockets, display, GPU, or sound device are used.
func TestLoadRejectsPipeWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stalled.mkv")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wake := make(chan struct{}, 1)
	s := newLoadSwitch(ctx, openLoad, func() { wake <- struct{}{} })
	defer s.close()
	env := loadEnv{log: io.Discard}
	var result LoadEvent
	emit := func(event LoadEvent) { result = event }
	// Either step can emit the result if the loader has already finished.
	s.step(&LoadRequest{Path: path, seq: 1}, nil, env, emit)
	select {
	case <-wake:
		s.step(nil, nil, env, emit)
	case <-time.After(3 * time.Second):
		t.Fatal("load did not reject the FIFO within 3 seconds")
	}
	if result.Phase != LoadFailed || result.Err == nil || !strings.Contains(result.Err.Error(), "not a regular file") {
		t.Fatalf("pipe result: %+v", result)
	}
}

func TestLoadAlreadyCancelledDoesNotOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := openLoad(ctx, LoadRequest{Path: "/does-not-exist"}, loadEnv{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
}
