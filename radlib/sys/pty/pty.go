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
//	// call ptm.SetSize when the window changes.
//
// Open gives a bare pair; Start opens one and starts an exec.Cmd on it
// as a session leader with the pty as its controlling terminal. Both
// return the controller side as a *Pty, an io.ReadWriteCloser with the
// size and the foreground job of its terminal. The terminal side, which
// only Open returns, is an ordinary *os.File; package sys/term sets its
// modes and reads its size.
//
// Once every process has closed the terminal side (the program and its
// children have exited; on Windows, once the started program has
// exited), Read returns what is left and then io.EOF, on every system, so
// io.Copy and io.ReadAll end without an error.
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
// The functions, and the methods of a Pty, are safe for concurrent use.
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
// Size return an error matching os.ErrInvalid once the pseudo console has
// ended.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
// The Pty type is new in 0.7, in place of an *os.File. It has run on a Mac
// (macOS, Apple silicon) and on Windows 11.
//
// The package comes from RadTerm (radterm #32, #52), where the Linux code
// runs every shell. Before 0.7, with the *os.File API, the tests, Close
// unblocking a pending Read among them, ran on GitHub's Macs and passed on
// a real Mac, and the Windows ConPTY backend was tested on the GitHub
// Windows runners and tried by hand on Windows 11 through widget/terminal
// (0.3).
package pty

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"time"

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
	// ForegroundPgrp, Canonical and what Start cannot do there (see the package
	// doc). It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("pty: not supported on this system")
	// ErrStdin is returned by Start when c.Stdin is set and the pty is
	// to become the controlling terminal: the system takes the
	// controlling terminal from standard input, so it must be the pty.
	ErrStdin = errors.New("pty: Stdin must be nil to make the pty the controlling terminal")
)

// Pty is the controller side of a pseudo-terminal, the side a terminal
// emulator holds: Read gives what programs write to the terminal, and
// Write is what is typed. Open and Start make one; the zero Pty is not
// usable, and its methods return errors. Close it when done.
//
// Read, Write and every other method may be called at the same time from
// different goroutines.
type Pty struct {
	f *os.File
	sysPty
}

// Read reads the terminal's output. It waits until there is some, and
// returns io.EOF, on every system, once every process has closed the
// terminal and what they wrote has been read (on Windows, once the
// started program has exited). After Close it returns an error matching
// os.ErrClosed.
func (p *Pty) Read(b []byte) (int, error) {
	if n, done, err := p.readKept(b); done {
		return n, err
	}
	n, err := p.f.Read(b)
	if err != nil && isEnd(err) {
		err = io.EOF
	}
	return n, err
}

// Write writes b to the terminal as typed input. Writing nothing does
// nothing and returns nil, also after Close.
func (p *Pty) Write(b []byte) (int, error) {
	if len(b) == 0 && p.f != nil {
		return 0, nil // on Windows an empty write would read as the end of the input
	}
	return p.f.Write(b)
}

// SetReadDeadline sets the time after which Read returns an error
// matching os.ErrDeadlineExceeded, also a Read that is waiting; the zero
// time means never. After Close it returns an error matching
// os.ErrClosed.
func (p *Pty) SetReadDeadline(t time.Time) error {
	err := p.f.SetReadDeadline(t)
	if err != nil && p.f != nil && closed(p.f) {
		// Package os gives an error of its own here, which matches nothing.
		return os.ErrClosed
	}
	return err
}

// closed reports whether f has been closed.
func closed(f *os.File) bool {
	rc, err := f.SyscallConn()
	return err != nil || rc.Control(func(uintptr) {}) != nil
}

// Close closes the controller. A Read that is waiting returns, with an
// error matching os.ErrClosed (but see File). Programs still on the
// terminal are hung up: on Linux and macOS the session leader gets
// SIGHUP; for Windows see the package doc.
func (p *Pty) Close() error {
	err := p.f.Close()
	p.release()
	return err
}

// SetSize sets the terminal's size. On Linux and macOS (TIOCSWINSZ) the
// foreground process group gets SIGWINCH if the size changed; on Windows
// it calls ResizePseudoConsole.
func (p *Pty) SetSize(ws Winsize) error { return p.setSize(ws) }

// Size returns the terminal's size (TIOCGWINSZ), which a program in it
// can change too. On Windows it is the size last set.
func (p *Pty) Size() (Winsize, error) { return p.size() }

// ForegroundPgrp returns the process group in the foreground of the
// terminal (TIOCGPGRP): the job a shell is running, or the shell itself
// at its prompt. The terminal has to be some session's controlling
// terminal. Windows has no process groups, so it returns ErrUnsupported
// there.
func (p *Pty) ForegroundPgrp() (int, error) { return p.foregroundPgrp() }

// Canonical reports whether the terminal hands its input over a line at
// a time (the ICANON flag of its termios). A program that reads keys
// itself, as a shell's line editor does while it shows its prompt, has
// turned this off; a program that reads lines, or does not read at all,
// has left it on. On Windows it returns ErrUnsupported.
func (p *Pty) Canonical() (bool, error) { return p.canonical() }

// File returns the controller's file on Linux and macOS, for what Pty
// has no method for, such as an ioctl of your own. It
// is nil on Windows, where a pseudo console is not one file.
//
// The file is the Pty's own, not a copy: closing it closes the Pty. Its
// Read returns the system's own error at the end of the output, EIO on
// Linux. Reach the descriptor through SyscallConn, not Fd: Fd (which
// os/exec also calls, for a file in a command's ExtraFiles) turns it to
// blocking mode, and from then on Close does not end a waiting Read. The
// descriptor stays open under that Read, so the program is not hung up
// either.
//
// On macOS with Options.NoCtty, call File only when ready to read: it
// closes Start's copy of the terminal side (see Start).
//
// Experimental: a later version may read the terminal in the background, so
// that macOS loses no output, and then has no file to give.
func (p *Pty) File() *os.File { return p.file() }

// Open opens a new pty pair: ptm, the controller side, and tty, the
// terminal side a program reads and writes as its terminal. tty is
// opened with O_NOCTTY, so it does not become the caller's controlling
// terminal. The caller closes both. Windows has no terminal side, so
// Open returns ErrUnsupported there.
//
// On macOS, closing tty drops what the controller has not read yet,
// unless tty is in blocking mode, as it is once a program has been given
// it (os/exec calls Fd). After writing to tty yourself, call tty.Fd
// before Close: Close then waits a moment for the reader, so keep
// reading while it does.
func Open() (ptm *Pty, tty *os.File, err error) {
	f, tty, err := open()
	if err != nil {
		return nil, nil, err
	}
	return &Pty{f: f}, tty, nil
}

// Start opens a pty, sizes it, and starts c with the pty as its standard
// input, output and error (those c already sets are kept) in a new
// session (Setsid), with the pty as its controlling terminal unless
// opt.NoCtty. It sets Setsid, Setctty and Ctty in c.SysProcAttr, which
// it allocates if nil, and keeps its other fields. It returns the
// controller side; its own copy of the terminal side is closed once c
// has started (but see NoCtty on macOS, below). If Start returns an error, c is unusable (its standard
// streams may point at a closed terminal). The caller waits for c with c.Wait and closes the
// controller.
//
// Keep reading the controller while c runs, and do not leave the reads
// until c.Wait returns. On macOS output that is still unread when the
// program exits can be lost. A shell stays in its exit until the output
// is read (an echo of input too), so c.Wait does not return while that
// output sits unread and the controller is open; closing the controller
// releases it. Other programs, /bin/echo among them, leave the reader
// about 0.6 seconds and then the output is dropped, so a reader that is
// busy elsewhere that long misses the end.
//
// With opt.NoCtty, macOS drops unread output within about half a second
// of the last close of the terminal side, or at once if the program made
// the terminal non-blocking. So on macOS Start keeps its own copy of
// that side open until a Read finds nothing waiting, or File or Close is
// called: a program that has ended before the reading starts loses
// nothing, unless File was called first. Until then a Write after the
// program has ended does not fail, and a large one waits for a Read or
// Close. A program that ends while the reader is busy elsewhere can
// still lose its last output, so keep reading.
//
// Start returns ErrStdin if c.Stdin is set without opt.NoCtty, and
// ErrUnsupported on systems other than Linux, macOS and Windows. On
// Windows it creates the process itself, with different rules for c:
// see the package doc.
func Start(c *exec.Cmd, opt *Options) (*Pty, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	return start(c, o)
}
