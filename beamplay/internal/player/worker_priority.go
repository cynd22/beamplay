package player

import (
	"runtime"
	"syscall"
)

// Background workers that read a whole file or parse fonts (the subtitle
// track reader and loaders) run on an OS thread of their own at idle
// I/O priority and nice 19, so the playing decoder's reads, the picture
// owner and the rest of the desktop come first. The thread stays locked
// and so ends with its goroutine: the lowered priority never reaches
// another goroutine.

const (
	ioprioWhoProcess = 1 // with a thread id: that thread only
	ioprioClassIdle  = 3
	ioprioClassShift = 13
	workerNice       = 19
)

// lowerWorkerPriority locks the calling goroutine to its thread for good
// and lowers that thread's I/O and CPU priority. Best effort: a refusal
// leaves the thread at normal priority (still correct, only less polite).
func lowerWorkerPriority() error {
	runtime.LockOSThread() // never unlocked: the thread exits with the goroutine
	tid := syscall.Gettid()
	if _, _, e := syscall.Syscall(syscall.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioClassIdle<<ioprioClassShift); e != 0 {
		return e
	}
	return syscall.Setpriority(syscall.PRIO_PROCESS, tid, workerNice)
}

// threadPriority reads the calling thread's I/O class and nice (tests).
func threadPriority() (ioClass, nice int, err error) {
	tid := syscall.Gettid()
	r, _, e := syscall.Syscall(syscall.SYS_IOPRIO_GET, ioprioWhoProcess, uintptr(tid), 0)
	if e != 0 {
		return 0, 0, e
	}
	// getpriority returns 20 - nice through the raw syscall.
	p, _, e := syscall.Syscall(syscall.SYS_GETPRIORITY, syscall.PRIO_PROCESS, uintptr(tid), 0)
	if e != 0 {
		return 0, 0, e
	}
	return int(r) >> ioprioClassShift, 20 - int(p), nil
}
