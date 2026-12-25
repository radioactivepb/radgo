//go:build linux || darwin

package pty

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// sysPty is what a Pty holds beside its file.
type sysPty struct {
	mu sync.Mutex
	// kept is Start's own copy of the terminal side while it is still
	// open, else nil. See holdsTerminal.
	kept *os.File
}

// holdsTerminal says that Start keeps the terminal side open for a
// program started with NoCtty until the reading has caught up. macOS
// drops what is unread about half a second after the last close of that
// side, and with no controlling terminal nothing holds the program's
// exit until it has been read. Tests set it, to run this on Linux too.
var holdsTerminal = runtime.GOOS == "darwin"

// release closes the kept terminal side, if there is one. The close
// waits for the reader if it is the last one and output is unread, so it
// does not happen on the caller's goroutine.
func (p *Pty) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kept != nil {
		go p.kept.Close()
		p.kept = nil
	}
}

// readKept is Read while Start's copy of the terminal side is still open.
// It takes what waits, without blocking. When there is nothing, the
// reading has caught up: the copy is closed. done is false then, and when
// there is no copy, and Read goes on as usual. A deadline that has passed
// is returned as it is, with the copy still kept.
func (p *Pty) readKept(b []byte) (n int, done bool, err error) {
	p.mu.Lock()
	kept := p.kept != nil
	p.mu.Unlock()
	if !kept || len(b) == 0 {
		return 0, false, nil
	}
	if rc, err := p.f.SyscallConn(); err == nil {
		// The callback returns true whatever it got: never wait here.
		err = rc.Read(func(fd uintptr) bool {
			for {
				m, err := syscall.Read(int(fd), b)
				if err != syscall.EINTR {
					n = m
					return true
				}
			}
		})
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return 0, true, &os.PathError{Op: "read", Path: p.f.Name(), Err: os.ErrDeadlineExceeded}
		}
	}
	if n > 0 {
		return n, true, nil
	}
	p.release()
	return 0, false, nil
}

// file gives the controller's file to a caller who may read it directly,
// so the terminal side can't be kept any longer: no Read would close it.
func (p *Pty) file() *os.File {
	p.release()
	return p.f
}

// isEnd reports whether a read's error means that every process has
// closed the terminal side: Linux says so with EIO, macOS with the end
// of the file.
func isEnd(err error) bool { return errors.Is(err, syscall.EIO) }

func start(c *exec.Cmd, o Options) (*Pty, error) {
	if c.Stdin != nil && !o.NoCtty {
		return nil, ErrStdin
	}
	ptm, tty, err := Open()
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			tty.Close()
		}
	}()
	if o.Size != (Winsize{}) {
		if err := ptm.SetSize(o.Size); err != nil {
			ptm.Close()
			return nil, err
		}
	}
	if c.Stdin == nil {
		c.Stdin = tty
	}
	if c.Stdout == nil {
		c.Stdout = tty
	}
	if c.Stderr == nil {
		c.Stderr = tty
	}
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.Setsid = true
	c.SysProcAttr.Setctty = !o.NoCtty
	c.SysProcAttr.Ctty = 0 // the child's standard input, which is tty
	if err := c.Start(); err != nil {
		ptm.Close()
		return nil, err
	}
	if o.NoCtty && holdsTerminal {
		ptm.kept, keep = tty, true
	}
	return ptm, nil
}

func (p *Pty) setSize(ws Winsize) error {
	return ioctl(p.f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}

func (p *Pty) size() (Winsize, error) {
	var ws Winsize
	err := ioctl(p.f, syscall.TIOCGWINSZ, unsafe.Pointer(&ws))
	return ws, err
}

func (p *Pty) foregroundPgrp() (int, error) {
	var pgrp int32
	err := ioctl(p.f, syscall.TIOCGPGRP, unsafe.Pointer(&pgrp))
	return int(pgrp), err
}

func (p *Pty) canonical() (bool, error) {
	var t syscall.Termios
	err := ioctl(p.f, ioctlGetattr, unsafe.Pointer(&t))
	return uint64(t.Lflag)&tICANON != 0, err
}

// ioctl runs an ioctl on f's descriptor, with arg pointing at its
// argument (or nil for none).
func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var e syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, e = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		// Only a closed file fails here, with an error of package os
		// that does not match os.ErrClosed.
		return os.ErrClosed
	}
	if e != 0 {
		return os.NewSyscallError("ioctl", e)
	}
	return nil
}
