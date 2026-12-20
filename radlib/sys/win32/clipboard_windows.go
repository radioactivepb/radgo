//go:build windows

package win32

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

// ErrClipboardBusy is returned when another program keeps the clipboard
// open.
var ErrClipboardBusy = errors.New("win32: clipboard is in use by another program")

// DefaultMaxClipboardText bounds the text ClipboardText reads, in UTF-16
// units (64 MB of text).
const DefaultMaxClipboardText = 32 << 20

// OpenClipboard opens the clipboard for owner (0: the task).
func OpenClipboard(owner HWND) error { return boolErr(procOpenClipboard.Call(uintptr(owner))) }

// CloseClipboard closes the clipboard.
func CloseClipboard() error { return boolErr(procCloseClipboard.Call()) }

// EmptyClipboard empties the open clipboard and makes its opener the
// owner.
func EmptyClipboard() error { return boolErr(procEmptyClipboard.Call()) }

// GetClipboardData returns the open clipboard's data in a format (CF_*).
func GetClipboardData(format uint32) (Handle, error) {
	r, _, err := procGetClipboardData.Call(uintptr(format))
	if r == 0 {
		return 0, lastErr(err)
	}
	return Handle(r), nil
}

// SetClipboardData puts global memory on the open clipboard, which then
// owns it.
func SetClipboardData(format uint32, h Handle) error {
	r, _, err := procSetClipboardData.Call(uintptr(format), uintptr(h))
	if r == 0 {
		return lastErr(err)
	}
	return nil
}

// IsClipboardFormatAvailable reports whether the clipboard holds a format.
func IsClipboardFormatAvailable(format uint32) bool {
	r, _, _ := procIsClipboardFormatAvailable.Call(uintptr(format))
	return r != 0
}

// openClipboardRetry opens the clipboard, retrying for a short while
// since other programs hold it open briefly.
func openClipboardRetry(owner HWND) error {
	for i := 0; ; i++ {
		if OpenClipboard(owner) == nil {
			return nil
		}
		if i == 10 {
			return ErrClipboardBusy
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ClipboardText returns the clipboard's text (CF_UNICODETEXT). ok is
// false when it holds none.
func ClipboardText(owner HWND) (text string, ok bool, err error) {
	if !IsClipboardFormatAvailable(CF_UNICODETEXT) {
		return "", false, nil
	}
	if err := openClipboardRetry(owner); err != nil {
		return "", false, err
	}
	defer CloseClipboard()
	h, err := GetClipboardData(CF_UNICODETEXT)
	if err != nil {
		return "", false, nil
	}
	p, err := GlobalLock(h)
	if err != nil {
		return "", false, err
	}
	defer GlobalUnlock(h)
	n := int(GlobalSize(h) / 2)
	n = min(n, DefaultMaxClipboardText)
	s := unsafe.Slice((*uint16)(p), n)
	for i, c := range s {
		if c == 0 {
			s = s[:i]
			break
		}
	}
	return syscall.UTF16ToString(s), true, nil
}

// SetClipboardText puts text on the clipboard, owned by owner (a window
// of the calling thread, or 0).
func SetClipboardText(owner HWND, text string) error {
	u := utf16Bytes(text)
	h, err := GlobalAlloc(GMEM_MOVEABLE, uintptr(len(u)*2))
	if err != nil {
		return err
	}
	p, err := GlobalLock(h)
	if err != nil {
		GlobalFree(h)
		return err
	}
	copy(unsafe.Slice((*uint16)(p), len(u)), u)
	GlobalUnlock(h)
	if err := openClipboardRetry(owner); err != nil {
		GlobalFree(h)
		return err
	}
	defer CloseClipboard()
	if err := EmptyClipboard(); err != nil {
		GlobalFree(h)
		return err
	}
	if err := SetClipboardData(CF_UNICODETEXT, h); err != nil {
		GlobalFree(h)
		return err
	}
	return nil
}
