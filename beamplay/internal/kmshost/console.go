package kmshost

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// Linux console ioctls (linux/vt.h, asm-generic/ioctls.h).
const (
	vtGetMode  = 0x5601
	vtSetMode  = 0x5602
	vtGetState = 0x5603
	vtActivate = 0x5606
	vtAuto     = 0
	tcGets     = 0x5401
	tcSets     = 0x5402
)

type vtStat struct{ Active, Signal, State uint16 }
type vtMode struct {
	Mode, Waitv           int8
	Relsig, Acqsig, Frsig int16
}

// Console is the host's controlling terminal, a text VT. VT_ACTIVATE needs
// no privilege on the caller's own controlling terminal (the kernel's
// vt_ioctl allows it when current->signal->tty is this tty).
type Console struct {
	f     *os.File
	n     int
	saved syscall.Termios
	has   bool
}

// OpenConsole opens /dev/tty (the controlling terminal) and checks that it is
// a VT: a desktop terminal or ssh gets a clear error.
func OpenConsole() (*Console, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("no controlling terminal: %w", err)
	}
	c := &Console{f: f}
	var st vtStat
	if err := ioctl(f.Fd(), vtGetState, unsafe.Pointer(&st)); err != nil {
		f.Close()
		return nil, fmt.Errorf("this terminal is not a text VT (VT_GETSTATE: %v); start kms-host after logging in on Ctrl+Alt+F3", err)
	}
	if c.n, err = vtNumber(); err != nil {
		f.Close()
		return nil, err
	}
	if ioctl(f.Fd(), tcGets, unsafe.Pointer(&c.saved)) == nil {
		c.has = true
	}
	return c, nil
}

// vtNumber reads N from the name of stdin's terminal, /dev/ttyN.
func vtNumber() (int, error) {
	for _, fd := range []string{"0", "1", "2"} {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", fd))
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(target, "/dev/tty"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > 0 {
				return n, nil
			}
		}
	}
	return 0, fmt.Errorf("cannot tell which VT this is: stdin is not /dev/ttyN")
}

// Number is the console's VT number.
func (c *Console) Number() int { return c.n }

func (c *Console) Active() (int, error) {
	var st vtStat
	if err := ioctl(c.f.Fd(), vtGetState, unsafe.Pointer(&st)); err != nil {
		return 0, fmt.Errorf("VT_GETSTATE: %w", err)
	}
	return int(st.Active), nil
}

func (c *Console) Activate(n int) error {
	if err := ioctlInt(c.f.Fd(), vtActivate, uintptr(n)); err != nil {
		return fmt.Errorf("VT_ACTIVATE %d: %w", n, err)
	}
	return nil
}

// Restore sets automatic VT switching (a player killed while it held the
// switch leaves the VT in process mode; the kernel would reset that at the
// next switch anyway) and the terminal settings the host started with (a
// killed player leaves the terminal raw).
func (c *Console) Restore() error {
	var errs []string
	var m vtMode
	if ioctl(c.f.Fd(), vtGetMode, unsafe.Pointer(&m)) == nil && m.Mode != vtAuto {
		auto := vtMode{Mode: vtAuto}
		if err := ioctl(c.f.Fd(), vtSetMode, unsafe.Pointer(&auto)); err != nil {
			errs = append(errs, "VT_SETMODE: "+err.Error())
		}
	}
	if c.has {
		if err := ioctl(c.f.Fd(), tcSets, unsafe.Pointer(&c.saved)); err != nil {
			errs = append(errs, "TCSETS: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (c *Console) Close() error { return c.f.Close() }

// Print writes a line to the terminal (the host's status, while no player
// runs).
func (c *Console) Print(s string) { fmt.Fprintf(c.f, "\r\x1b[K%s\n", s) }

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func ioctlInt(fd uintptr, req uintptr, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}
