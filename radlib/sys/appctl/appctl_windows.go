package appctl

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32 = win32.NewDLL("user32.dll")

	procEnumWindows              = user32.Proc("EnumWindows")
	procGetWindowThreadProcessId = user32.Proc("GetWindowThreadProcessId")
	procIsWindow                 = user32.Proc("IsWindow")
	procIsWindowVisible          = user32.Proc("IsWindowVisible")
	procPostMessageW             = user32.Proc("PostMessageW")
	procSendMessageTimeoutW      = user32.Proc("SendMessageTimeoutW")
	procSendNotifyMessageW       = user32.Proc("SendNotifyMessageW")
)

const (
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	endSessionClose   = 0x00000001 // ENDSESSION_CLOSEAPP

	errorAccessDenied        = syscall.Errno(5)
	errorInvalidWindowHandle = syscall.Errno(1400)
	errorTimeout             = syscall.Errno(1460)
)

// enum collects a process's windows. EnumWindows needs a callback, and
// syscall.NewCallback slots are never freed, so one serves every call,
// under a lock.
var enum struct {
	sync.Mutex
	pid   uint32
	found []uintptr
}

var enumCallback = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == enum.pid {
			enum.found = append(enum.found, hwnd)
		}
		return 1
	})
})

// windowsOf returns the top-level windows of pid, hidden ones too.
func windowsOf(pid int) []uintptr {
	cb := enumCallback()
	enum.Lock()
	defer enum.Unlock()
	enum.pid, enum.found = uint32(pid), nil
	procEnumWindows.Call(cb, 0)
	found := enum.found
	enum.found = nil
	return found
}

// errGone is the answer of a window that closed while it was asked.
var errGone = errors.New("appctl: the window is gone")

// send sends msg to a window and waits for the result until ctx's
// deadline.
func send(ctx context.Context, window uintptr, msg uint32, wParam, lParam uintptr) (uintptr, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	deadline, _ := ctx.Deadline()
	ms := max(time.Until(deadline).Milliseconds(), 1)
	ms = min(ms, 0x7fffffff)
	var result uintptr
	r, _, err := procSendMessageTimeoutW.Call(window, uintptr(msg), wParam, lParam,
		0 /* SMTO_NORMAL */, uintptr(ms), uintptr(unsafe.Pointer(&result)))
	if r != 0 {
		return result, nil
	}
	switch {
	case errors.Is(err, errorInvalidWindowHandle):
		return 0, errGone
	case errors.Is(err, errorTimeout), errors.Is(err, syscall.Errno(0)):
		return 0, context.DeadlineExceeded
	}
	return 0, err // errorAccessDenied matches fs.ErrPermission
}

type answer struct {
	result uintptr
	err    error
}

// sendAll sends msg to every window at once, so that windows that do not
// answer cost one wait and not one each. The channel gets one answer a
// window.
func sendAll(ctx context.Context, windows []uintptr, msg uint32, wParam uintptr) <-chan answer {
	answers := make(chan answer, len(windows))
	for _, w := range windows {
		go func() {
			r, err := send(ctx, w, msg, wParam, endSessionClose)
			answers <- answer{r, err}
		}()
	}
	return answers
}

// askQuit asks as the Restart Manager does:
// https://learn.microsoft.com/windows/win32/rstmgr/guidelines-for-applications
func askQuit(ctx context.Context, pid int) error {
	windows := windowsOf(pid)
	if len(windows) == 0 {
		return fmt.Errorf("appctl: process %d: %w", pid, ErrNoApp)
	}
	// Tell every window asked that the session goes on after all.
	stay := func() {
		for _, w := range windows {
			procSendNotifyMessageW.Call(w, wmEndSession, 0, endSessionClose)
		}
	}
	// Every answer is waited for, so that no window is asked after it was
	// told to stay.
	var failed error
	answers := sendAll(ctx, windows, wmQueryEndSession, 0)
	for range windows {
		select {
		case a := <-answers:
			switch {
			case errors.Is(a.err, errGone):
			case a.err != nil:
				if failed == nil || errors.Is(failed, ErrRefused) {
					failed = a.err
				}
			case a.result == 0 && failed == nil:
				failed = ErrRefused
			}
		case <-ctx.Done():
			stay()
			return fmt.Errorf("appctl: quit process %d: %w", pid, ctx.Err())
		}
	}
	if failed != nil {
		stay()
		return fmt.Errorf("appctl: quit process %d: %w", pid, failed)
	}

	// All agreed. From here the request has gone out, so failures and the
	// end of ctx are not errors.
	answers = sendAll(ctx, windows, wmEndSession, 1)
ending:
	for range windows {
		select {
		case <-answers:
		case <-ctx.Done():
			break ending
		}
	}
	for _, w := range windows {
		exists, _, _ := procIsWindow.Call(w)
		visible, _, _ := procIsWindowVisible.Call(w)
		if exists != 0 && visible != 0 {
			procPostMessageW.Call(w, wmClose, 0, 0)
		}
	}
	return nil
}

func bringToFront(context.Context, int) error {
	return fmt.Errorf("appctl: bring to front on Windows: %w", errors.ErrUnsupported)
}
