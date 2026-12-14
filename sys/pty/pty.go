//go:build linux

// Package pty opens Linux pseudo-terminals and starts programs on them.
// It was handed over from RadTerm (internal/shell) as-is, apart from
// exporting the functions RadTerm kept unexported, and uses only the
// syscall package.
//
//	c := exec.Command("/bin/sh")
//	ptm, err := pty.Start(c, &pty.Winsize{Col: 80, Row: 24})
//	if err != nil {
//		return err
//	}
//	defer ptm.Close()
//	// Read the program's output from ptm and write its input to ptm.
//
// It builds on Linux only: on other systems it has no Go files to
// compile.
//
// # Status
//
// Experimental: contributed from RadTerm, where it runs every shell. The
// API has not been reviewed against API.md yet and may change.
package pty

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

// Winsize is struct winsize, the argument of TIOCGWINSZ and TIOCSWINSZ:
// the size in character cells and, where known, in pixels.
type Winsize struct {
	Row    uint16 // rows, in cells
	Col    uint16 // columns, in cells
	Xpixel uint16 // width, in pixels; 0 if unknown
	Ypixel uint16 // height, in pixels; 0 if unknown
}

// Open opens a new pty pair: the controller side (/dev/ptmx), unlocked,
// and its /dev/pts peer, which is opened with O_NOCTTY.
func Open() (ptm, tty *os.File, err error) {
	ptm, err = os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			ptm.Close()
		}
	}()
	var n int32
	if err = control(ptm, func(fd uintptr) error { return ioctl(fd, syscall.TIOCGPTN, unsafe.Pointer(&n)) }); err != nil {
		return nil, nil, err
	}
	var unlock int32
	if err = control(ptm, func(fd uintptr) error { return ioctl(fd, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)) }); err != nil {
		return nil, nil, err
	}
	tty, err = os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	return ptm, tty, nil
}

// Start opens a pty, sizes it (unless ws is nil), and starts c with the
// pty as its standard input, output and error, in a new session with the
// pty as its controlling terminal. It returns the controller side; the
// child's side is closed once c has started.
func Start(c *exec.Cmd, ws *Winsize) (*os.File, error) {
	return StartWithAttrs(c, ws, &syscall.SysProcAttr{Setsid: true, Setctty: true})
}

// StartWithAttrs is Start with the caller's SysProcAttr. Standard input,
// output and error that c already sets are kept. With Setctty, Ctty must
// be 0: the child's standard input, which is the pty unless c set it.
func StartWithAttrs(c *exec.Cmd, ws *Winsize, attrs *syscall.SysProcAttr) (*os.File, error) {
	ptm, tty, err := Open()
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	if ws != nil {
		if err := Setsize(ptm, ws); err != nil {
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
	c.SysProcAttr = attrs
	if err := c.Start(); err != nil {
		ptm.Close()
		return nil, err
	}
	return ptm, nil
}

// Setsize sets a pty's window size (TIOCSWINSZ), which sends the
// foreground process group SIGWINCH. f may be either side.
func Setsize(f *os.File, ws *Winsize) error {
	return control(f, func(fd uintptr) error { return ioctl(fd, syscall.TIOCSWINSZ, unsafe.Pointer(ws)) })
}

// Getsize returns a pty's window size (TIOCGWINSZ). f may be either side.
func Getsize(f *os.File) (*Winsize, error) {
	var ws Winsize
	err := control(f, func(fd uintptr) error { return ioctl(fd, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)) })
	return &ws, err
}

// ForegroundPgrp returns the foreground process group of the terminal
// (TIOCGPGRP), such as the job a shell is running.
func ForegroundPgrp(f *os.File) (int, error) {
	var pgrp int32
	err := control(f, func(fd uintptr) error { return ioctl(fd, syscall.TIOCGPGRP, unsafe.Pointer(&pgrp)) })
	return int(pgrp), err
}

func ioctl(fd uintptr, req uint, arg unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(req), uintptr(arg))
	if e != 0 {
		return e
	}
	return nil
}

// control runs fn on f's descriptor.
func control(f *os.File, fn func(fd uintptr) error) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ioErr error
	if err := rc.Control(func(fd uintptr) { ioErr = fn(fd) }); err != nil {
		return err
	}
	return ioErr
}
