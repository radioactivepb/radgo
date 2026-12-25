//go:build windows

package idle

import (
	"context"
	"fmt"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32                               = win32.NewDLL("user32.dll")
	procGetLastInputInfo                 = user32.Proc("GetLastInputInfo")
	kernel32                             = win32.NewDLL("kernel32.dll")
	procGetTickCount                     = kernel32.Proc("GetTickCount")
	wtsapi32                             = win32.NewDLL("wtsapi32.dll")
	procWTSQuerySessionInformationW      = wtsapi32.Proc("WTSQuerySessionInformationW")
	procWTSFreeMemory                    = wtsapi32.Proc("WTSFreeMemory")
	procWTSRegisterSessionNotification   = wtsapi32.Proc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotification = wtsapi32.Proc("WTSUnRegisterSessionNotification")
)

const (
	wtsCurrentSession    = 0xFFFFFFFF // WTS_CURRENT_SESSION
	wtsSessionInfoEx     = 25         // WTSSessionInfoEx
	notifyForThisSession = 0          // NOTIFY_FOR_THIS_SESSION
	wmWTSSessionChange   = 0x02B1     // WM_WTSSESSION_CHANGE
	wtsSessionLock       = 0x7        // WTS_SESSION_LOCK
	wtsSessionUnlock     = 0x8        // WTS_SESSION_UNLOCK
)

// lastInputInfo is LASTINPUTINFO.
type lastInputInfo struct {
	size uint32
	time uint32
}

// Time returns the time since the last keyboard or mouse input in this
// session (GetLastInputInfo).
func Time(context.Context) (time.Duration, error) {
	li := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if r, _, err := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return 0, fmt.Errorf("%w: GetLastInputInfo: %v", ErrUnsupported, err)
	}
	if err := procGetTickCount.Find(); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	now, _, _ := procGetTickCount.Call()
	return idleSince(uint32(now), li.time), nil
}

// Locked reports whether this session is locked, from the session's
// flags (WTSQuerySessionInformationW, WTSSessionInfoEx).
func Locked(context.Context) (bool, error) {
	var buf *byte // WTSINFOEXW, freed with WTSFreeMemory
	var n uint32
	if r, _, err := procWTSQuerySessionInformationW.Call(0, wtsCurrentSession, wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n))); r == 0 {
		return false, fmt.Errorf("%w: WTSQuerySessionInformationW: %v", ErrUnsupported, err)
	}
	defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buf)))
	if buf == nil {
		return false, fmt.Errorf("%w: WTSQuerySessionInformationW returned nothing", ErrUnsupported)
	}
	return lockedFromInfo(unsafe.Slice(buf, n))
}

// lockEvents reports lock changes from WM_WTSSESSION_CHANGE, which
// Windows sends to a window registered for this session.
func lockEvents(ctx context.Context) (<-chan bool, func()) {
	ch := make(chan bool, 4)
	send := func(b bool) {
		select {
		case ch <- b:
		default:
		}
	}
	w, err := winshell.Start(0, func(msg uint32, wp, lp uintptr) (uintptr, bool) {
		if msg == wmWTSSessionChange {
			switch wp {
			case wtsSessionLock:
				send(true)
			case wtsSessionUnlock:
				send(false)
			}
			return 0, true
		}
		return 0, false
	})
	if err != nil {
		return nil, func() {}
	}
	// Registered on the window's thread, and waited for whatever ctx
	// says, so that stop knows whether to unregister.
	registered := false
	w.Call(context.Background(), func() error {
		r, _, _ := procWTSRegisterSessionNotification.Call(uintptr(w.HWND()), notifyForThisSession)
		registered = r != 0
		return nil
	})
	return ch, func() {
		w.Close(func() {
			if registered {
				procWTSUnRegisterSessionNotification.Call(uintptr(w.HWND()))
			}
		})
	}
}

func newSource(time.Duration) source { return plainSource{} }
