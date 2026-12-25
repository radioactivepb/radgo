//go:build linux || darwin

package pty

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// sysPty is what a Pty holds beside its file: nothing more.
type sysPty struct{}

func (p *Pty) file() *os.File { return p.f }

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
	defer tty.Close()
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
