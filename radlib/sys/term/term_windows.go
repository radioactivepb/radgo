package term

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                       = win32.NewDLL("kernel32.dll")
	procSetConsoleMode             = kernel32.Proc("SetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.Proc("GetConsoleScreenBufferInfo")
)

// Console modes (consoleapi.h). The input and output modes share bits.
const (
	enableProcessedInput       = 0x0001
	enableLineInput            = 0x0002
	enableEchoInput            = 0x0004
	enableVirtualTerminalInput = 0x0200

	enableProcessedOutput           = 0x0001
	enableVirtualTerminalProcessing = 0x0004
)

var errNoVT = errs.Kind("term: the console cannot process VT sequences", errors.ErrUnsupported)

type sysState struct {
	mode uint32
}

type coord struct{ X, Y int16 }

type smallRect struct{ Left, Top, Right, Bottom int16 }

// consoleScreenBufferInfo is CONSOLE_SCREEN_BUFFER_INFO.
type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

// handle returns f's handle. The handle stays valid while f is open.
func handle(f *os.File) (syscall.Handle, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if err := rc.Control(func(fd uintptr) { h = syscall.Handle(fd) }); err != nil {
		return 0, err
	}
	return h, nil
}

// consoleMode returns h's console mode, and whether h is a console output
// (a screen buffer) rather than the console input.
func consoleMode(h syscall.Handle) (mode uint32, output bool, err error) {
	if err := syscall.GetConsoleMode(h, &mode); err != nil {
		return 0, false, fmt.Errorf("%w: %w", ErrNotTerminal, err)
	}
	var info consoleScreenBufferInfo
	return mode, screenBufferInfo(h, &info) == nil, nil
}

func screenBufferInfo(h syscall.Handle, info *consoleScreenBufferInfo) error {
	r, _, err := procGetConsoleScreenBufferInfo.Call(uintptr(h), uintptr(unsafe.Pointer(info)))
	if r == 0 {
		return callErr("GetConsoleScreenBufferInfo", err)
	}
	return nil
}

func setConsoleMode(h syscall.Handle, mode uint32) error {
	r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	if r == 0 {
		return callErr("SetConsoleMode", err)
	}
	return nil
}

// callErr makes the error of a failed call, which is never nil.
func callErr(name string, err error) error {
	if e, ok := err.(syscall.Errno); ok {
		if e == 0 {
			err = syscall.EINVAL
		}
		return os.NewSyscallError(name, err)
	}
	return err // the function is missing (win32.ErrProcNotFound)
}

var (
	errInput  = fmt.Errorf("%w: the console input, not its output", ErrNotTerminal)
	errOutput = fmt.Errorf("%w: a console output, not the console input", ErrNotTerminal)
)

func isTerminal(f *os.File) bool {
	h, err := handle(f)
	if err != nil {
		return false
	}
	var mode uint32
	return syscall.GetConsoleMode(h, &mode) == nil
}

func getState(f *os.File) (*State, error) {
	h, err := handle(f)
	if err != nil {
		return nil, err
	}
	mode, _, err := consoleMode(h)
	if err != nil {
		return nil, err
	}
	return &State{sysState{mode}}, nil
}

func restore(f *os.File, s *State) error {
	h, err := handle(f)
	if err != nil {
		return err
	}
	return setConsoleMode(h, s.s.mode)
}

func makeMode(f *os.File, m mode) (*State, error) {
	h, err := handle(f)
	if err != nil {
		return nil, err
	}
	old, output, err := consoleMode(h)
	if err != nil {
		return nil, err
	}
	if output {
		return nil, errOutput
	}
	mode := old
	switch m {
	case modeRaw:
		mode &^= enableEchoInput | enableProcessedInput | enableLineInput
		mode |= enableVirtualTerminalInput
	case modeCbreak:
		// Echo needs line input, so both go.
		mode &^= enableEchoInput | enableLineInput
		mode |= enableVirtualTerminalInput
	case modePassword:
		mode &^= enableEchoInput
		mode |= enableProcessedInput | enableLineInput
	}
	err = setConsoleMode(h, mode)
	if err != nil && mode&enableVirtualTerminalInput != 0 && old&enableVirtualTerminalInput == 0 {
		// Consoles before Windows 10 refuse the flag.
		err = setConsoleMode(h, mode&^enableVirtualTerminalInput)
	}
	if err != nil {
		return nil, err
	}
	return &State{sysState{old}}, nil
}

func size(f *os.File) (Winsize, error) {
	h, err := handle(f)
	if err != nil {
		return Winsize{}, err
	}
	var info consoleScreenBufferInfo
	if err := screenBufferInfo(h, &info); err != nil {
		var mode uint32
		if syscall.GetConsoleMode(h, &mode) == nil {
			return Winsize{}, errInput
		}
		return Winsize{}, fmt.Errorf("%w: %w", ErrNotTerminal, err)
	}
	return windowSize(info.Window), nil
}

// windowSize is the size of the visible window of a screen buffer.
func windowSize(r smallRect) Winsize {
	cols, rows := int(r.Right)-int(r.Left)+1, int(r.Bottom)-int(r.Top)+1
	return Winsize{Col: uint16(max(cols, 0)), Row: uint16(max(rows, 0))}
}

func enableVT(f *os.File) error {
	h, err := handle(f)
	if err != nil {
		return err
	}
	mode, output, err := consoleMode(h)
	if err != nil {
		return err
	}
	if !output {
		return errInput
	}
	want := mode | enableVirtualTerminalProcessing | enableProcessedOutput
	if want == mode {
		return nil
	}
	if err := setConsoleMode(h, want); err != nil {
		return fmt.Errorf("%w: %w", errNoVT, err)
	}
	return nil
}

// resizePoll is how often WatchSize checks the console's size.
const resizePoll = 250 * time.Millisecond

func resizeEvents() (<-chan struct{}, func()) {
	t := time.NewTicker(resizePoll)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-t.C:
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		}
	}()
	return wake, func() { t.Stop(); close(done) }
}

// consoleColor reports what a Windows console output shows: 24-bit
// colour with VT processing on (Windows 10 1703 and later), none without
// (the legacy console prints escape sequences as text).
func consoleColor(f *os.File) (ColorLevel, bool) {
	h, err := handle(f)
	if err != nil {
		return ColorNone, false
	}
	mode, output, err := consoleMode(h)
	if err != nil || !output {
		return ColorNone, false
	}
	if mode&enableVirtualTerminalProcessing != 0 {
		return ColorTrue, true
	}
	return ColorNone, true
}
