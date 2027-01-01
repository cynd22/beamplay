package kmshost

/*
#cgo pkg-config: libsystemd
#include <stdlib.h>
#include "session_guard.h"
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// VerifyConsole checks that PAM actually registered this process on its
// controlling VT and left the original desktop in front.
func VerifyConsole(vt int) error {
	if r := C.verify_console(C.uint(vt)); r < 0 {
		return fmt.Errorf("expected an inactive logind text session on tty%d: %w", vt, syscall.Errno(-r))
	}
	return nil
}

func socketPIDFD(socket int) (int, error) {
	var fd C.int
	if r := C.peer_pidfd(C.int(socket), &fd); r < 0 {
		return -1, syscall.Errno(-r)
	}
	return int(fd), nil
}

// watchDesktop subscribes before checking eligibility. Keep the sleep delay
// until the caller has stopped the child and attempted to return the console.
func watchDesktop(parent context.Context, peer peerIdentity, foreground int) (context.Context, func(), error) {
	return watchLogin(parent, peer, foreground, 1)
}

// WatchStartup covers the time before the service has a socket. The host
// takes its own sleep delay before moving the display.
func WatchStartup(parent context.Context) (context.Context, func(), error) {
	return watchLogin(parent, peerIdentity{pid: os.Getpid(), pidfd: -1}, 0, 0)
}

func watchLogin(parent context.Context, peer peerIdentity, foreground int, holdSleep C.int) (context.Context, func(), error) {
	w := (*C.session_watch)(C.calloc(1, C.sizeof_session_watch))
	if w == nil {
		return nil, nil, syscall.ENOMEM
	}
	closeWatch := func() {
		C.desktop_close(w)
		C.free(unsafe.Pointer(w))
	}
	detail := func(r C.int) error {
		why := "cannot read login service state"
		if w.reason != nil {
			why = C.GoString(w.reason)
		}
		return fmt.Errorf("%s: %w", why, syscall.Errno(-r))
	}
	if r := C.desktop_open(w, C.int(peer.pid), C.int(peer.pidfd), C.uint(foreground), holdSleep); r < 0 {
		err := detail(r)
		closeWatch()
		return nil, nil, err
	}

	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if r := C.desktop_events(w); r < 0 {
				cancel(detail(r))
				return
			}
		}
	}()
	return ctx, func() {
		cancel(nil)
		<-done
		closeWatch()
	}, nil
}
