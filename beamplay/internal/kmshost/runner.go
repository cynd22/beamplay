package kmshost

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// ExecRunner runs the player command with the host's terminal as its
// stdin (the player reads keys from /dev/tty and holds VT switching on it)
// and in the host's environment (the sender's desktop variables never reach
// it). The host selects the command for each request.
type ExecRunner struct {
	Binary string
}

type execProcess struct {
	cmd    *exec.Cmd
	stderr io.ReadCloser
	exited chan struct{}
	code   int
	sig    string
}

func (r ExecRunner) Start(args []string, dir string) (Process, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, errors.New("working directory " + dir + " is not a directory here")
	}
	cmd := exec.Command(r.Binary, args...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	// SIGTERM to the player if the host dies first (even SIGKILL): the
	// player then closes as it does on Ctrl+C, giving the terminal and VT
	// switching back. Pdeathsig follows the OS thread that forked, so the
	// fork and the wait stay on one locked thread.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = pw
	p := &execProcess{cmd: cmd, stderr: pr, exited: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with this goroutine
		err := cmd.Start()
		pw.Close()
		started <- err
		if err != nil {
			pr.Close()
			return
		}
		err = cmd.Wait()
		p.code, p.sig = exitOf(cmd.ProcessState, err)
		close(p.exited)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return p, nil
}

func (p *execProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *execProcess) Signal(sig os.Signal) error {
	select {
	case <-p.exited:
		return nil
	default:
	}
	return p.cmd.Process.Signal(sig)
}
func (p *execProcess) Wait() (int, string) {
	<-p.exited
	return p.code, p.sig
}

// exitOf is the exit code, or 128+N and the signal's name when a signal
// ended the process (what a shell reports).
func exitOf(st *os.ProcessState, err error) (int, string) {
	if st == nil {
		return 127, ""
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), ws.Signal().String()
	}
	return st.ExitCode(), ""
}
