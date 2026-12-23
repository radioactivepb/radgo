//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	procShellNotifyIconW            = shell32.Proc("Shell_NotifyIconW")
	procCreateIconIndirect          = user32.Proc("CreateIconIndirect")
	procDestroyIcon                 = user32.Proc("DestroyIcon")
	procLoadImageW                  = user32.Proc("LoadImageW")
	procCreatePopupMenu             = user32.Proc("CreatePopupMenu")
	procAppendMenuW                 = user32.Proc("AppendMenuW")
	procCheckMenuRadioItem          = user32.Proc("CheckMenuRadioItem")
	procDestroyMenu                 = user32.Proc("DestroyMenu")
	procTrackPopupMenuEx            = user32.Proc("TrackPopupMenuEx")
	procRegisterWindowMessageW      = user32.Proc("RegisterWindowMessageW")
	procChangeWindowMessageFilterEx = user32.Proc("ChangeWindowMessageFilterEx")
	procGetSystemMetricsForDpi      = user32.Proc("GetSystemMetricsForDpi")
	procCreateBitmap                = gdi32.Proc("CreateBitmap")
)

// Shell_NotifyIcon adds, changes or removes a notification area icon
// (msg is an NIM_ value). It sets nid.Size. Windows reports no reason
// for a failure; the error is the thread's last error, or EINVAL when
// none was set.
func Shell_NotifyIcon(msg uint32, nid *NotifyIconData) error {
	nid.Size = sizeofNotifyIconData
	return boolErr(procShellNotifyIconW.Call(uintptr(msg), uintptr(unsafe.Pointer(nid))))
}

// CreateIconIndirect creates an icon (or cursor) from a mask and a colour
// bitmap. The bitmaps are copied; the caller still owns and deletes them.
// Destroy the icon with DestroyIcon.
func CreateIconIndirect(ii *IconInfo) (HICON, error) {
	r, _, err := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(ii)))
	if r == 0 {
		return 0, lastErr(err)
	}
	return HICON(r), nil
}

// DestroyIcon frees an icon made by CreateIconIndirect or loaded by
// LoadImage without LR_SHARED.
func DestroyIcon(h HICON) error { return boolErr(procDestroyIcon.Call(uintptr(h))) }

// LoadImage loads an icon, cursor or bitmap (typ is an IMAGE_ value):
// from inst's resources, where name is MakeIntResource(id) or a pointer
// to a UTF-16 resource name, or from a file with LR_LOADFROMFILE. cx and
// cy of 0 with LR_DEFAULTSIZE mean the system size. Free the result
// with DestroyIcon or DeleteObject unless LR_SHARED was given.
func LoadImage(inst HINSTANCE, name uintptr, typ uint32, cx, cy int32, flags uint32) (Handle, error) {
	r, _, err := procLoadImageW.Call(uintptr(inst), name, uintptr(typ), uintptr(cx), uintptr(cy), uintptr(flags))
	if r == 0 {
		return 0, lastErr(err)
	}
	return Handle(r), nil
}

// CreateBitmap creates a device-dependent bitmap; bits may be nil for an
// all-zero bitmap. A 1-bit bitmap serves as an icon mask.
func CreateBitmap(w, h int32, planes, bitsPerPixel uint32, bits unsafe.Pointer) (HBITMAP, error) {
	r, _, err := procCreateBitmap.Call(uintptr(w), uintptr(h), uintptr(planes), uintptr(bitsPerPixel), uintptr(bits))
	if r == 0 {
		return 0, lastErr(err)
	}
	return HBITMAP(r), nil
}

// CreatePopupMenu creates an empty popup menu. DestroyMenu frees it and
// its submenus.
func CreatePopupMenu() (HMENU, error) {
	r, _, err := procCreatePopupMenu.Call()
	if r == 0 {
		return 0, lastErr(err)
	}
	return HMENU(r), nil
}

// AppendMenu adds an item to the end of m. flags are MF_ values; id is
// the command ID, or the submenu's HMENU with MF_POPUP. label is ignored
// for MF_SEPARATOR; an & in it marks the next letter as the mnemonic
// (&& is a literal &). A label holding a NUL is refused.
func AppendMenu(m HMENU, flags uint32, id uintptr, label string) error {
	var p *uint16
	if flags&MF_SEPARATOR == 0 {
		u, err := utf16z(label)
		if err != nil {
			return err
		}
		p = &u[0]
	}
	err := boolErr(procAppendMenuW.Call(uintptr(m), uintptr(flags), id, uintptr(unsafe.Pointer(p))))
	runtime.KeepAlive(p)
	return err
}

// CheckMenuRadioItem checks item check with a radio bullet and clears the
// items first..last around it (flags is MF_BYCOMMAND or MF_BYPOSITION).
// first == last == check sets a single radio bullet.
func CheckMenuRadioItem(m HMENU, first, last, check, flags uint32) error {
	return boolErr(procCheckMenuRadioItem.Call(uintptr(m), uintptr(first), uintptr(last), uintptr(check), uintptr(flags)))
}

// DestroyMenu frees a menu and its submenus.
func DestroyMenu(m HMENU) error { return boolErr(procDestroyMenu.Call(uintptr(m))) }

// TrackPopupMenuEx shows a popup menu at the screen point x, y, owned by
// owner, and returns when it closes. With TPM_RETURNCMD the result is the
// chosen item's command ID, or 0 when the menu was dismissed (err is then
// nil unless the call failed); without it, the choice is posted to owner
// as WM_COMMAND and the result is nonzero on success.
//
// Before showing a menu for a notification area icon, make owner the
// foreground window (SetForegroundWindow) and afterwards post it WM_NULL,
// or the menu does not close when the user clicks elsewhere.
func TrackPopupMenuEx(m HMENU, flags uint32, x, y int32, owner HWND) (uint32, error) {
	r, _, err := procTrackPopupMenuEx.Call(uintptr(m), uintptr(flags), uintptr(x), uintptr(y), uintptr(owner), 0)
	if r == 0 {
		if e, ok := err.(syscall.Errno); ok && e == 0 {
			return 0, nil // dismissed
		}
		return 0, err
	}
	return uint32(r), nil
}

// RegisterWindowMessage returns the message number for name, the same in
// every process ("TaskbarCreated" is the one Explorer broadcasts when
// the taskbar is created, after an Explorer restart included).
func RegisterWindowMessage(name string) (uint32, error) {
	u, err := utf16z(name)
	if err != nil {
		return 0, err
	}
	r, _, e := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(&u[0])))
	if r == 0 {
		return 0, lastErr(e)
	}
	return uint32(r), nil
}

// ChangeWindowMessageFilterEx lets a lower-integrity process send msg to
// h (action MSGFLT_ALLOW), which an elevated program needs to receive
// Explorer's TaskbarCreated. It returns ErrProcNotFound before Windows 7.
func ChangeWindowMessageFilterEx(h HWND, msg uint32, action uint32) error {
	if err := procChangeWindowMessageFilterEx.Find(); err != nil {
		return err
	}
	return boolErr(procChangeWindowMessageFilterEx.Call(uintptr(h), uintptr(msg), uintptr(action), 0))
}

// GetSystemMetricsForDpi returns a system metric (SM_*) scaled for dpi.
// Before Windows 10 1607 it returns GetSystemMetrics(index) scaled from
// the system DPI to dpi.
func GetSystemMetricsForDpi(index int32, dpi uint32) int32 {
	if procGetSystemMetricsForDpi.Find() == nil {
		r, _, _ := procGetSystemMetricsForDpi.Call(uintptr(index), uintptr(dpi))
		return int32(r)
	}
	v := GetSystemMetrics(index)
	if sys := GetDpiForSystem(); sys != 0 && dpi != 0 && sys != dpi {
		v = int32((int64(v)*int64(dpi) + int64(sys)/2) / int64(sys))
	}
	return v
}
