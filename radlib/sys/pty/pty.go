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
// controller side is an ordinary *os.File on the runtime's poller, and
// Close unblocks a pending Read, unless the file's Fd method has been
// called: on Linux and macOS that takes the file off the poller, and
// Close then waits for the Read to end. Use SyscallConn to reach the
// descriptor.
//
// Once every process has closed the terminal side (the program and its
// children have exited), reads from the controller end: on Linux with an error
// matching syscall.EIO, on Windows with io.EOF. A program for every
// system takes either as the end of the stream.
//
// Systems:
//
//   - Linux: /dev/ptmx and /dev/pts (TIOCGPTN, TIOCSPTLCK). Tested.
//   - macOS: /dev/ptmx (TIOCPTYGRANT, TIOCPTYUNLK, TIOCPTYGNAME), as
//     posix_openpt, grantpt, unlockpt and ptsname do. The tests passed
//     on a Mac (macOS 27.3, Apple silicon) on Dec 18, 2026, after two
//     fixes to test assumptions.
//   - Windows 10 1809 and later: pseudo consoles (ConPTY), when built
//     with Go 1.25 or later. Start, SetSize and Size work; Open, Canonical and
//     ForegroundPgrp return ErrUnsupported. See "Windows" below.
//     Written to the Win32 documentation; builds and vets for 386, amd64
//     and arm64, and runs on the GitHub Windows runners; on a Windows
//     desktop it has been tried by hand through widget/terminal (0.3).
//   - Older Windows, Windows built with Go 1.24, and every other
//     system: every function returns ErrUnsupported.
//
// The functions are safe for concurrent use.
//
// # Windows
//
// A pseudo console has no terminal side a program can open, and os/exec
// cannot attach one to a child, so on Windows Start creates the process
// itself (CreateProcess with PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE) and
// sets c.Process, after which c.Wait and c.Process.Kill work as usual.
// It honours c.Path, c.Args, c.Env, c.Dir and SysProcAttr's CmdLine,
// CreationFlags, HideWindow, ProcessAttributes and ThreadAttributes. It
// returns an error matching ErrUnsupported if c.Stdin, c.Stdout,
// c.Stderr, c.ExtraFiles or c.Cancel (set by exec.CommandContext) is
// set, or SysProcAttr's Token, ParentProcess or
// AdditionalInheritedHandles, or if SysProcAttr.CreationFlags includes
// CREATE_NEW_CONSOLE, DETACHED_PROCESS or CREATE_NO_WINDOW: the
// program's standard streams and console are always the pseudo console,
// and no Context is watched. Options.NoCtty is ignored.
//
// The controller is one end of a private named pipe, which refuses
// remote clients and whose DACL lets only the current user and SYSTEM
// open it; goroutines copy
// between it and the console's input and output pipes. Output is
// ConPTY's rendering of the console: UTF-8 text and VT sequences, not
// the program's bytes as written. When the started program exits, the
// pseudo console is closed, which ends any other program still attached
// to it, and reads return what is left and then io.EOF. Closing the
// controller closes the pseudo console too, which sends the programs
// attached to it CTRL_CLOSE_EVENT. Some programs ignore it (cmd.exe /k
// does), so if the started program is still running 5 seconds after
// the controller was closed, it is ended with TerminateProcess (exit
// code 1): closing the controller always ends it, as a hangup does on
// Unix. Close itself does not wait for that. Other programs the started
// one ran in the same console get only CTRL_CLOSE_EVENT. Size returns the size last
// set, since ConPTY cannot be asked; zero fields of a size mean 80
// columns or 24 rows, and fields above 32767 are clamped. SetSize and
// Size return an error matching os.ErrInvalid for a file that is not a
// controller from Start, or once its pseudo console has ended.
//
// # Status
//
// Experimental: Open and Start may come to return a type of this package
// in place of an *os.File, with SetSize, Size, ForegroundPgrp and
// Canonical as its methods. On Windows those functions know only the very
// *os.File that Start returned, and the end of the output is not the same
// error on every system. Winsize, which sys/term uses, and Options stay
// as they are.
//
// The package comes from RadTerm (radterm #32, #52), where the Linux code
// runs every shell. The tests, Close unblocking a pending Read among
// them, run on GitHub's Macs and have passed on a real Mac. The
// Windows ConPTY backend is tested on the GitHub Windows runners and was
// tried by hand on Windows 11 through widget/terminal (0.3).
package pty

import (
	"errors"
	"os"
	"os/exec"

	"git.radon.win/radon/radgo/radlib/internal/errs"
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
	// programs take as 80 by 24; on Windows it is 80 by 24.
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
	//
	// Windows has no controlling terminal and ignores NoCtty.
	NoCtty bool
}

// Errors returned by this package. Errors from the system are returned
// as they are (*os.PathError, *os.SyscallError or syscall.Errno).
var (
	// ErrUnsupported is returned by every function on systems other
	// than Linux, macOS and Windows, and on Windows by Open,
	// ForegroundPgrp and what Start cannot do there (see the package
	// doc). It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("pty: not supported on this system")
	// ErrStdin is returned by Start when c.Stdin is set and the pty is
	// to become the controlling terminal: the system takes the
	// controlling terminal from standard input, so it must be the pty.
	ErrStdin = errors.New("pty: Stdin must be nil to make the pty the controlling terminal")
)

// Open opens a new pty pair: ptm, the controller side, and tty, the
// terminal side a program reads and writes as its terminal. tty is
// opened with O_NOCTTY, so it does not become the caller's controlling
// terminal. The caller closes both. Windows has no terminal side, so
// Open returns ErrUnsupported there.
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
// ErrUnsupported on systems other than Linux, macOS and Windows. On
// Windows it creates the process itself, with different rules for c:
// see the package doc.
func Start(c *exec.Cmd, opt *Options) (*os.File, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	return start(c, o)
}

// SetSize sets a pty's size (TIOCSWINSZ), which sends the foreground
// process group SIGWINCH. f may be either side. On Windows f is a
// controller from Start (the *os.File itself, not another one made from
// its handle), and SetSize calls ResizePseudoConsole.
func SetSize(f *os.File, ws Winsize) error { return setSize(f, ws) }

// Size returns a pty's size (TIOCGWINSZ). f may be either side. On
// Windows f is a controller from Start whose pseudo console has not
// ended, and Size returns the size last set.
func Size(f *os.File) (Winsize, error) { return size(f) }

// ForegroundPgrp returns the process group in the foreground of the
// terminal (TIOCGPGRP): the job a shell is running, or the shell itself
// at its prompt. f may be either side; on the controller side it needs
// the terminal to be some session's controlling terminal. Windows has
// no process groups, so it returns ErrUnsupported there.
func ForegroundPgrp(f *os.File) (int, error) { return foregroundPgrp(f) }

// Canonical reports whether the terminal of a pty hands its input over
// a line at a time (the ICANON flag of its termios). f may be either
// side. A program that reads keys itself, as a shell's line editor does
// while it shows its prompt, has turned this off; a program that reads
// lines, or does not read at all, has left it on. On Windows it
// returns ErrUnsupported.
func Canonical(f *os.File) (bool, error) { return canonical(f) }
