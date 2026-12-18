// Package pty opens pseudo-terminals and starts programs on them, as a
// terminal emulator does for its shell. It uses only the syscall
// package: no cgo.
//
//	c := exec.Command("/bin/sh")
//	ptm, err := pty.Start(c, &pty.Options{Size: pty.Winsize{Col: 80, Row: 24}})
//	if err != nil {
//		return err
//	}
//	defer ptm.Close()
//	// Read the program's output from ptm, write its input to ptm, and
//	// call pty.SetSize when the window changes.
//
// Open gives a bare pair; Start opens one and starts an exec.Cmd on it
// as a session leader with the pty as its controlling terminal. The
// controller side is an ordinary *os.File on the runtime's poller. On
// Linux, Close unblocks a pending Read; on macOS this is not yet
// verified (Go's use of kqueue on a ptmx descriptor has a history of
// trouble). Once every process has closed the
// terminal side (the program and its children have exited), reads from
// the controller fail: with an error matching syscall.EIO on Linux.
// Callers should treat that EIO as the end of the stream.
//
// Systems:
//
//   - Linux: /dev/ptmx and /dev/pts (TIOCGPTN, TIOCSPTLCK). Tested.
//   - macOS: /dev/ptmx (TIOCPTYGRANT, TIOCPTYUNLK, TIOCPTYGNAME), as
//     posix_openpt, grantpt, unlockpt and ptsname do. Builds; not yet run
//     on a Mac.
//   - Windows and every other system: every function returns
//     ErrUnsupported. Windows pseudo consoles (ConPTY) are not
//     supported: os/exec cannot attach one to a child, so they need
//     their own way to start processes and a different API.
//
// The functions are safe for concurrent use.
//
// # Status
//
// Experimental: contributed from RadTerm (radterm #32, #52), where the
// Linux code runs every shell. macOS has not run on a real Mac; Windows
// ConPTY is missing.
package pty

import (
	"errors"
	"os"
	"os/exec"

	"git.radon.win/radon/radlib-go/v2/internal/errs"
)

// Winsize is a terminal's size: struct winsize, the argument of
// TIOCGWINSZ and TIOCSWINSZ.
type Winsize struct {
	Row    uint16 // rows, in cells
	Col    uint16 // columns, in cells
	Xpixel uint16 // width, in pixels; 0 if unknown
	Ypixel uint16 // height, in pixels; 0 if unknown
}

// Options are Start's settings. A nil *Options means all defaults.
type Options struct {
	// Size is the pty's size before the program starts. The zero value
	// leaves the system's default, 0 by 0 on Linux and macOS, which many
	// programs take as 80 by 24.
	Size Winsize
	// NoCtty leaves the pty free instead of making it the program's
	// controlling terminal, for a program that hands the pty on to a
	// process it starts elsewhere, such as flatpak-spawn --host. The
	// program is still a session leader. False (the default) makes the
	// pty its controlling terminal.
	//
	// NoCtty only keeps Start from making the pty the controlling
	// terminal. The program leads a session with none, so if it opens
	// the pty (or any terminal) without O_NOCTTY, that terminal becomes
	// its controlling terminal, on Linux and macOS alike; bash does
	// this at startup when standard input is a terminal.
	NoCtty bool
}

// Errors returned by this package. Errors from the system are returned
// as they are (*os.PathError, *os.SyscallError or syscall.Errno).
var (
	// ErrUnsupported is returned by every function on systems other
	// than Linux and macOS. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("pty: not supported on this system")
	// ErrStdin is returned by Start when c.Stdin is set and the pty is
	// to become the controlling terminal: the system takes the
	// controlling terminal from standard input, so it must be the pty.
	ErrStdin = errors.New("pty: Stdin must be nil to make the pty the controlling terminal")
)

// Open opens a new pty pair: ptm, the controller side, and tty, the
// terminal side a program reads and writes as its terminal. tty is
// opened with O_NOCTTY, so it does not become the caller's controlling
// terminal. The caller closes both.
func Open() (ptm, tty *os.File, err error) { return open() }

// Start opens a pty, sizes it, and starts c with the pty as its standard
// input, output and error (those c already sets are kept) in a new
// session (Setsid), with the pty as its controlling terminal unless
// opt.NoCtty. It sets Setsid, Setctty and Ctty in c.SysProcAttr, which
// it allocates if nil, and keeps its other fields. It returns the
// controller side; its own copy of the terminal side is closed once c
// has started. If Start returns an error, c is unusable (its standard
// streams may point at a closed terminal). The caller waits for c with c.Wait and closes the
// controller.
//
// Keep reading the controller while c runs, and do not leave the reads
// until c.Wait returns: on macOS a session leader's exit waits until
// the output it left in the terminal (an echo of input, say) has been
// read, so c.Wait does not return while that output sits unread and the
// controller is open. Closing the controller releases it.
//
// Start returns ErrStdin if c.Stdin is set without opt.NoCtty, and
// ErrUnsupported on systems other than Linux and macOS.
func Start(c *exec.Cmd, opt *Options) (*os.File, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	return start(c, o)
}

// SetSize sets a pty's size (TIOCSWINSZ), which sends the foreground
// process group SIGWINCH. f may be either side.
func SetSize(f *os.File, ws Winsize) error { return setSize(f, ws) }

// Size returns a pty's size (TIOCGWINSZ). f may be either side.
func Size(f *os.File) (Winsize, error) { return size(f) }

// ForegroundPgrp returns the process group in the foreground of the
// terminal (TIOCGPGRP): the job a shell is running, or the shell itself
// at its prompt. f may be either side; on the controller side it needs
// the terminal to be some session's controlling terminal.
func ForegroundPgrp(f *os.File) (int, error) { return foregroundPgrp(f) }
