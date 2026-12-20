//go:build darwin || (linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package term

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/pty"
)

type sysState struct {
	t syscall.Termios
}

func isTerminal(f *os.File) bool {
	_, err := getattr(f)
	return err == nil
}

func getState(f *os.File) (*State, error) {
	t, err := getattr(f)
	if err != nil {
		return nil, err
	}
	return &State{sysState{t}}, nil
}

func restore(f *os.File, s *State) error { return setattr(f, &s.s.t) }

func makeMode(f *os.File, m mode) (*State, error) {
	old, err := getattr(f)
	if err != nil {
		return nil, err
	}
	t := old
	switch m {
	case modeRaw: // cfmakeraw
		t.Iflag &^= tIGNBRK | tBRKINT | tPARMRK | tISTRIP | tINLCR | tIGNCR | tICRNL | tIXON
		t.Oflag &^= tOPOST
		t.Lflag &^= tECHO | tECHONL | tICANON | tISIG | tIEXTEN
		t.Cflag &^= tCSIZE | tPARENB
		t.Cflag |= tCS8
		t.Cc[tVMIN], t.Cc[tVTIME] = 1, 0
	case modeCbreak:
		t.Lflag &^= tECHO | tECHONL | tICANON
		t.Cc[tVMIN], t.Cc[tVTIME] = 1, 0
	case modePassword:
		t.Lflag &^= tECHO
		t.Lflag |= tICANON | tISIG
		t.Iflag |= tICRNL
	}
	if err := setattr(f, &t); err != nil {
		return nil, err
	}
	return &State{sysState{old}}, nil
}

func size(f *os.File) (Winsize, error) {
	ws, err := pty.Size(f)
	if err != nil {
		return Winsize{}, notTerminal(err)
	}
	return ws, nil
}

func enableVT(f *os.File) error {
	_, err := getattr(f)
	return err
}

// resizeEvents wakes on SIGWINCH.
func resizeEvents() (<-chan struct{}, func()) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-sig:
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		}
	}()
	return wake, func() { signal.Stop(sig); close(done) }
}

// consoleColor is for Windows consoles only.
func consoleColor(*os.File) (ColorLevel, bool) { return ColorNone, false }

func getattr(f *os.File) (syscall.Termios, error) {
	var t syscall.Termios
	err := ioctl(f, ioctlGetattr, unsafe.Pointer(&t))
	return t, err
}

func setattr(f *os.File, t *syscall.Termios) error {
	return ioctl(f, ioctlSetattr, unsafe.Pointer(t))
}

// ioctl runs an ioctl whose argument points at p on f's descriptor,
// again while it fails with EINTR (as sys/serial does: the Go runtime
// signals threads often, and tcsetattr can be interrupted while output
// drains). ENOTTY, and EINVAL or ENODEV that some systems give for
// other kinds of files, become ErrNotTerminal.
func ioctl(f *os.File, req uintptr, p unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var e syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		for {
			_, _, e = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p))
			if e != syscall.EINTR {
				return
			}
		}
	}); err != nil {
		return err
	}
	if e != 0 {
		return notTerminal(os.NewSyscallError("ioctl", e))
	}
	return nil
}

// notTerminal turns the errors a non-terminal gives into ErrNotTerminal.
func notTerminal(err error) error {
	if errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENODEV) || errors.Is(err, syscall.EOPNOTSUPP) {
		return fmt.Errorf("%w: %w", ErrNotTerminal, err)
	}
	return err
}
