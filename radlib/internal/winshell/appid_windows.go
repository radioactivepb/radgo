//go:build windows

package winshell

import (
	"fmt"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	procSHGetPropertyStoreForWindow = win32.NewDLL("shell32.dll").Proc("SHGetPropertyStoreForWindow")
	procPropVariantClear            = win32.NewDLL("ole32.dll").Proc("PropVariantClear")
)

// SetWindowAppID gives a window of this process its own AppUserModelID,
// which wins over the process's. An empty id removes it: Windows wants
// that done before the window is destroyed. Call it on a thread that has
// COM initialized (a wincom.Thread).
func SetWindowAppID(hwnd win32.HWND, id string) error {
	var v PropVariant // VT_EMPTY
	if id != "" {
		p, err := syscall.UTF16PtrFromString(id)
		if err != nil {
			return err
		}
		v.VT, v.Str = VTLPWSTR, p
	}
	ps, err := windowStore(hwnd)
	if err != nil {
		return err
	}
	defer wincom.Release(ps)
	if hr := wincom.Call(ps, SlotPropertySetValue, uintptr(unsafe.Pointer(&PKEYAppUserModelID)), uintptr(unsafe.Pointer(&v))); hr < 0 {
		return fmt.Errorf("winshell: SetValue: %w", hr)
	}
	if hr := wincom.Call(ps, SlotPropertyCommit); hr < 0 {
		return fmt.Errorf("winshell: Commit: %w", hr)
	}
	return nil
}

// WindowAppID returns the window's own AppUserModelID, "" when it has
// none. Call it as SetWindowAppID.
func WindowAppID(hwnd win32.HWND) (string, error) {
	ps, err := windowStore(hwnd)
	if err != nil {
		return "", err
	}
	defer wincom.Release(ps)
	var v PropVariant
	if hr := wincom.Call(ps, SlotPropertyGetValue, uintptr(unsafe.Pointer(&PKEYAppUserModelID)), uintptr(unsafe.Pointer(&v))); hr < 0 {
		return "", fmt.Errorf("winshell: GetValue: %w", hr)
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.VT != VTLPWSTR {
		return "", nil
	}
	return win32.UTF16PtrToString(v.Str), nil
}

// windowStore returns the window's IPropertyStore.
func windowStore(hwnd win32.HWND) (uintptr, error) {
	var ps uintptr
	r, _, _ := procSHGetPropertyStoreForWindow.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&IIDPropertyStore)), uintptr(unsafe.Pointer(&ps)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 || ps == 0 {
		return 0, fmt.Errorf("winshell: window property store: %w", hr)
	}
	return ps, nil
}
