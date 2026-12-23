//go:build linux || darwin

package pty

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func start(c *exec.Cmd, o Options) (*os.File, error) {
	if c.Stdin != nil && !o.NoCtty {
		return nil, ErrStdin
	}
	ptm, tty, err := open()
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	if o.Size != (Winsize{}) {
		if err := setSize(ptm, o.Size); err != nil {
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

func setSize(f *os.File, ws Winsize) error {
	return ioctl(f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}

func size(f *os.File) (Winsize, error) {
	var ws Winsize
	err := ioctl(f, syscall.TIOCGWINSZ, unsafe.Pointer(&ws))
	return ws, err
}

func foregroundPgrp(f *os.File) (int, error) {
	var pgrp int32
	err := ioctl(f, syscall.TIOCGPGRP, unsafe.Pointer(&pgrp))
	return int(pgrp), err
}

func canonical(f *os.File) (bool, error) {
	var t syscall.Termios
	err := ioctl(f, ioctlGetattr, unsafe.Pointer(&t))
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
		return err
	}
	if e != 0 {
		return os.NewSyscallError("ioctl", e)
	}
	return nil
}
