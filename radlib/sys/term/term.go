package term

import (
	"context"
	"errors"
	"os"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// Errors returned by this package. Errors from the system are returned
// as they are (*os.SyscallError or syscall.Errno), except that "not a
// terminal" is always ErrNotTerminal.
var (
	// ErrNotTerminal is returned, possibly wrapped, when f is not a
	// terminal, or on Windows not the console's input or output as the
	// function needs.
	ErrNotTerminal = errors.New("term: not a terminal")
	// ErrUnsupported is returned by the functions that change or read a
	// terminal on systems other than Linux, macOS and Windows. It
	// matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("term: not supported on this system")
	// ErrTooLarge is returned by ReadPassword for a line over
	// MaxPassword bytes.
	ErrTooLarge = errors.New("term: password too long")
)

// MaxPassword is the longest line ReadPassword returns, in bytes.
// It is fixed. Linux's line discipline holds at most 4095 bytes of a
// line in canonical mode anyway.
const MaxPassword = 4096

// Winsize is a terminal's size in cells and, where the system knows it,
// in pixels. It is the type sys/pty uses, and stays as it is although
// that package is Experimental.
type Winsize = pty.Winsize

// State is a terminal's mode, saved by GetState, MakeRaw or MakeCbreak
// for Restore. It is opaque and does not change once made.
type State struct {
	s sysState
}

// IsTerminal reports whether f is a terminal: a tty or pty on Linux and
// macOS, a console input or output handle on Windows. It is false for
// files, pipes, sockets, a nil f and on other systems.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	return isTerminal(f)
}

// GetState returns f's current mode, for Restore.
func GetState(f *os.File) (*State, error) {
	if f == nil {
		return nil, ErrNotTerminal
	}
	return getState(f)
}

// Restore puts f back in the mode s saved. It accepts a nil s and does
// nothing then, so a deferred Restore after a failed MakeRaw is safe.
func Restore(f *os.File, s *State) error {
	if s == nil {
		return nil
	}
	if f == nil {
		return ErrNotTerminal
	}
	return restore(f, s)
}

// MakeRaw puts the terminal f into raw mode and returns its mode before,
// for Restore. In raw mode every key reaches the program at once, as it
// is typed: no line editing, no echo, no signals from Ctrl-C or Ctrl-Z
// (they arrive as bytes 0x03 and 0x1a), no flow control and, on Linux
// and macOS, no output processing either, so a program writes "\r\n" to
// end a line. This is cfmakeraw(3).
//
// On Windows f is the console input (os.Stdin), and MakeRaw also turns on
// ENABLE_VIRTUAL_TERMINAL_INPUT, so arrow and function keys arrive as the
// same escape sequences as on Linux and macOS; on a console too old for
// it (before Windows 10) they are left out. The console output is not
// changed: use EnableVT for it.
func MakeRaw(f *os.File) (*State, error) {
	if f == nil {
		return nil, ErrNotTerminal
	}
	return makeMode(f, modeRaw)
}

// MakeCbreak puts the terminal f into cbreak mode and returns its mode
// before, for Restore: keys reach the program one at a time without
// echo, as in raw mode, but Ctrl-C and Ctrl-Z still send signals, Enter
// still arrives as "\n" and output is still processed, so "\n" still
// starts a new line. This is curses' cbreak with noecho, the mode for an
// interactive prompt or a pager.
//
// On Windows f is the console input (os.Stdin); MakeCbreak turns on
// ENABLE_VIRTUAL_TERMINAL_INPUT as MakeRaw does. There Enter arrives as
// "\r", not "\n": the console turns it into "\r\n" only for line input,
// which cbreak mode turns off. Accept either to end a line.
func MakeCbreak(f *os.File) (*State, error) {
	if f == nil {
		return nil, ErrNotTerminal
	}
	return makeMode(f, modeCbreak)
}

// Size returns the terminal f's size. On Linux and macOS f may be any
// descriptor of the terminal and the size in pixels is filled in when
// the terminal reports it; on Windows f is the console output
// (os.Stdout or os.Stderr), the size is that of the console window, and
// the pixel fields are 0.
func Size(f *os.File) (Winsize, error) {
	if f == nil {
		return Winsize{}, ErrNotTerminal
	}
	return size(f)
}

// EnableVT makes the terminal f interpret the escape sequences of
// xterm-like terminals (colours, cursor movement) in what is written to
// it. Linux and macOS terminals always do, so there it only checks that
// f is a terminal. On Windows f is the console output (os.Stdout or
// os.Stderr), and EnableVT turns on ENABLE_VIRTUAL_TERMINAL_PROCESSING;
// a console that cannot (before Windows 10) gives an error matching
// errors.ErrUnsupported. The change lasts after the program exits; to
// undo it, save the mode with GetState first and Restore it.
func EnableVT(f *os.File) error {
	if f == nil {
		return ErrNotTerminal
	}
	return enableVT(f)
}

// ReadPassword reads a line from the terminal f with echo off and returns
// it without its line ending. The terminal's mode is restored before it
// returns. Line editing (Backspace) works as usual, and Ctrl-C still
// interrupts the program; a program that handles SIGINT (os/signal)
// itself while ReadPassword waits must restore the mode it saved with
// GetState, or echo stays off. ReadPassword does not write a prompt or
// the newline the user typed, which is not echoed: write both to the
// terminal (usually os.Stderr) yourself.
//
// At end of input it returns what was typed, or io.EOF if nothing was.
// (On Linux and macOS Ctrl-D ends the input at the start of a line; after
// some text it takes two. On Windows Ctrl-Z then Enter does.) A line over
// MaxPassword bytes is read to its end and dropped, and
// ReadPassword returns ErrTooLarge. It blocks until the line is in and
// cannot be cancelled. On Windows f is the console input (os.Stdin).
func ReadPassword(f *os.File) ([]byte, error) {
	if f == nil {
		return nil, ErrNotTerminal
	}
	old, err := makeMode(f, modePassword)
	if err != nil {
		return nil, err
	}
	b, err := readLine(f, MaxPassword)
	if rerr := restore(f, old); err == nil && rerr != nil {
		clear(b)
		return nil, rerr
	}
	return b, err
}

// WatchSize reports the terminal f's size as it changes. The returned
// channel first carries the size at the call, then each new size, until
// ctx is done, when it is closed. It holds one value: a size the
// receiver has not taken yet is replaced by a newer one, so a slow
// receiver sees the latest size, not a backlog. f is as for Size.
//
// On Linux and macOS a resize is noticed by SIGWINCH (os/signal; other
// handlers of it keep working), which the system sends only when f is
// the controlling terminal of the program's process group, as standard
// input, output and error usually are. On Windows the size is checked
// about four times a second: the console reports a resize as an input
// event among the keys, and taking it from there would take the keys
// that the program reads too.
//
// WatchSize returns an error, and starts nothing, if Size fails.
func WatchSize(ctx context.Context, f *os.File) (<-chan Winsize, error) {
	// Listen before the first Size, so a resize between the two is not
	// lost.
	wake, stop := resizeEvents()
	ws, err := Size(f)
	if err != nil {
		stop()
		return nil, err
	}
	ch := make(chan Winsize, 1)
	ch <- ws
	go func() {
		defer close(ch)
		defer stop()
		last := ws
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			ws, err := size(f)
			if err != nil || ws == last {
				continue
			}
			last = ws
			select { // drop a size the receiver has not taken yet
			case <-ch:
			default:
			}
			ch <- ws
		}
	}()
	return ch, nil
}

type mode int

const (
	modeRaw mode = iota
	modeCbreak
	modePassword
)
