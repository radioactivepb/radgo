//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

var (
	procRegisterClassExW              = user32.Proc("RegisterClassExW")
	procUnregisterClassW              = user32.Proc("UnregisterClassW")
	procCreateWindowExW               = user32.Proc("CreateWindowExW")
	procDestroyWindow                 = user32.Proc("DestroyWindow")
	procDefWindowProcW                = user32.Proc("DefWindowProcW")
	procShowWindow                    = user32.Proc("ShowWindow")
	procUpdateWindow                  = user32.Proc("UpdateWindow")
	procSetWindowTextW                = user32.Proc("SetWindowTextW")
	procGetClientRect                 = user32.Proc("GetClientRect")
	procGetWindowRect                 = user32.Proc("GetWindowRect")
	procSetWindowPos                  = user32.Proc("SetWindowPos")
	procAdjustWindowRectEx            = user32.Proc("AdjustWindowRectEx")
	procAdjustWindowRectExForDpi      = user32.Proc("AdjustWindowRectExForDpi")
	procGetDpiForWindow               = user32.Proc("GetDpiForWindow")
	procGetDpiForSystem               = user32.Proc("GetDpiForSystem")
	procSetProcessDpiAwarenessContext = user32.Proc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.Proc("SetProcessDPIAware")
	procPeekMessageW                  = user32.Proc("PeekMessageW")
	procGetMessageW                   = user32.Proc("GetMessageW")
	procTranslateMessage              = user32.Proc("TranslateMessage")
	procDispatchMessageW              = user32.Proc("DispatchMessageW")
	procPostMessageW                  = user32.Proc("PostMessageW")
	procGetQueueStatus                = user32.Proc("GetQueueStatus")
	procSendMessageW                  = user32.Proc("SendMessageW")
	procPostQuitMessage               = user32.Proc("PostQuitMessage")
	procMsgWaitForMultipleObjectsEx   = user32.Proc("MsgWaitForMultipleObjectsEx")
	procGetDC                         = user32.Proc("GetDC")
	procReleaseDC                     = user32.Proc("ReleaseDC")
	procBeginPaint                    = user32.Proc("BeginPaint")
	procEndPaint                      = user32.Proc("EndPaint")
	procInvalidateRect                = user32.Proc("InvalidateRect")
	procValidateRect                  = user32.Proc("ValidateRect")
	procLoadCursorW                   = user32.Proc("LoadCursorW")
	procLoadIconW                     = user32.Proc("LoadIconW")
	procSetCursor                     = user32.Proc("SetCursor")
	procGetCursorPos                  = user32.Proc("GetCursorPos")
	procTrackMouseEvent               = user32.Proc("TrackMouseEvent")
	procFlashWindowEx                 = user32.Proc("FlashWindowEx")
	procSetCapture                    = user32.Proc("SetCapture")
	procReleaseCapture                = user32.Proc("ReleaseCapture")
	procGetCapture                    = user32.Proc("GetCapture")
	procGetKeyState                   = user32.Proc("GetKeyState")
	procGetAsyncKeyState              = user32.Proc("GetAsyncKeyState")
	procMapVirtualKeyW                = user32.Proc("MapVirtualKeyW")
	procGetKeyboardLayout             = user32.Proc("GetKeyboardLayout")
	procToUnicodeEx                   = user32.Proc("ToUnicodeEx")
	procScreenToClient                = user32.Proc("ScreenToClient")
	procClientToScreen                = user32.Proc("ClientToScreen")
	procMonitorFromWindow             = user32.Proc("MonitorFromWindow")
	procMonitorFromPoint              = user32.Proc("MonitorFromPoint")
	procGetMonitorInfoW               = user32.Proc("GetMonitorInfoW")
	procGetWindowPlacement            = user32.Proc("GetWindowPlacement")
	procSetWindowPlacement            = user32.Proc("SetWindowPlacement")
	procGetWindowLongPtrW             = user32.Proc(getWindowLongPtrName)
	procSetWindowLongPtrW             = user32.Proc(setWindowLongPtrName)
	procIsZoomed                      = user32.Proc("IsZoomed")
	procIsIconic                      = user32.Proc("IsIconic")
	procIsWindowVisible               = user32.Proc("IsWindowVisible")
	procGetForegroundWindow           = user32.Proc("GetForegroundWindow")
	procSetForegroundWindow           = user32.Proc("SetForegroundWindow")
	procGetFocus                      = user32.Proc("GetFocus")
	procSetFocus                      = user32.Proc("SetFocus")
	procSetTimer                      = user32.Proc("SetTimer")
	procKillTimer                     = user32.Proc("KillTimer")
	procGetDoubleClickTime            = user32.Proc("GetDoubleClickTime")
	procGetSystemMetrics              = user32.Proc("GetSystemMetrics")
	procSystemParametersInfoW         = user32.Proc("SystemParametersInfoW")
	procUpdateLayeredWindow           = user32.Proc("UpdateLayeredWindow")
	procOpenClipboard                 = user32.Proc("OpenClipboard")
	procCloseClipboard                = user32.Proc("CloseClipboard")
	procEmptyClipboard                = user32.Proc("EmptyClipboard")
	procGetClipboardData              = user32.Proc("GetClipboardData")
	procSetClipboardData              = user32.Proc("SetClipboardData")
	procIsClipboardFormatAvailable    = user32.Proc("IsClipboardFormatAvailable")
	procMessageBeep                   = user32.Proc("MessageBeep")
	procMessageBoxW                   = user32.Proc("MessageBoxW")
)

// NewWndProc returns a window procedure that calls f. The callback is
// never freed; make one per window class.
func NewWndProc(f func(hwnd HWND, msg uint32, wParam, lParam uintptr) uintptr) uintptr {
	return syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		return f(HWND(hwnd), uint32(msg), wp, lp)
	})
}

// UTF16Ptr returns s as a NUL-terminated UTF-16 string. A NUL in s ends
// the string there.
func UTF16Ptr(s string) *uint16 {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			s = s[:i]
			break
		}
	}
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// UTF16PtrToString reads a NUL-terminated UTF-16 string.
func UTF16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func boolErr(r, _ uintptr, err error) error {
	if r == 0 {
		return lastErr(err)
	}
	return nil
}

func b2u(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// RegisterClassEx registers a window class and returns its atom.
func RegisterClassEx(wc *WndClassEx) (uint16, error) {
	wc.Size = sizeofWndClassEx
	r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(wc)))
	if r == 0 {
		return 0, lastErr(err)
	}
	return uint16(r), nil
}

// UnregisterClass removes a window class.
func UnregisterClass(class string, inst HINSTANCE) error {
	return boolErr(procUnregisterClassW.Call(uintptr(unsafe.Pointer(UTF16Ptr(class))), uintptr(inst)))
}

// CreateWindowEx creates a window. param is passed to WM_NCCREATE and
// WM_CREATE in CREATESTRUCT.lpCreateParams.
func CreateWindowEx(exStyle uint32, class, title string, style uint32, x, y, w, h int32,
	parent HWND, menu HMENU, inst HINSTANCE, param uintptr) (HWND, error) {
	r, _, err := procCreateWindowExW.Call(uintptr(exStyle),
		uintptr(unsafe.Pointer(UTF16Ptr(class))), uintptr(unsafe.Pointer(UTF16Ptr(title))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		uintptr(parent), uintptr(menu), uintptr(inst), param)
	if r == 0 {
		return 0, lastErr(err)
	}
	return HWND(r), nil
}

// CreateParams returns CREATESTRUCT.lpCreateParams from the lParam of
// WM_NCCREATE or WM_CREATE.
func CreateParams(lParam uintptr) uintptr {
	if lParam == 0 {
		return 0
	}
	return *(*uintptr)(ptrFrom(lParam)) // lpCreateParams is the first field
}

// DestroyWindow destroys a window.
func DestroyWindow(h HWND) error { return boolErr(procDestroyWindow.Call(uintptr(h))) }

// DefWindowProc is the default window procedure.
func DefWindowProc(h HWND, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(uintptr(h), uintptr(msg), wp, lp)
	return r
}

// ShowWindow sets a window's show state and reports whether it was
// visible before.
func ShowWindow(h HWND, cmd int32) bool {
	r, _, _ := procShowWindow.Call(uintptr(h), uintptr(cmd))
	return r != 0
}

// UpdateWindow sends WM_PAINT if the window has an update region.
func UpdateWindow(h HWND) error { return boolErr(procUpdateWindow.Call(uintptr(h))) }

// SetWindowText sets a window's title.
func SetWindowText(h HWND, s string) error {
	return boolErr(procSetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(UTF16Ptr(s)))))
}

// GetClientRect returns the client area; Left and Top are 0.
func GetClientRect(h HWND) (Rect, error) {
	var r Rect
	err := boolErr(procGetClientRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))))
	return r, err
}

// GetWindowRect returns the window's rectangle in screen coordinates.
func GetWindowRect(h HWND) (Rect, error) {
	var r Rect
	err := boolErr(procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))))
	return r, err
}

// SetWindowPos moves, sizes or reorders a window. after is a window or
// one of HWND_TOP, HWND_TOPMOST, ...
func SetWindowPos(h HWND, after uintptr, x, y, w, hgt int32, flags uint32) error {
	return boolErr(procSetWindowPos.Call(uintptr(h), after, uintptr(x), uintptr(y), uintptr(w), uintptr(hgt), uintptr(flags)))
}

// AdjustWindowRectExForDpi grows a client rectangle to the window
// rectangle for the given styles and DPI. Before Windows 10 1607 it uses
// AdjustWindowRectEx, which assumes the system DPI.
func AdjustWindowRectExForDpi(r *Rect, style uint32, menu bool, exStyle uint32, dpi uint32) error {
	if procAdjustWindowRectExForDpi.Find() == nil {
		return boolErr(procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(r)), uintptr(style), b2u(menu), uintptr(exStyle), uintptr(dpi)))
	}
	return boolErr(procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(r)), uintptr(style), b2u(menu), uintptr(exStyle)))
}

// GetDpiForWindow returns the window's DPI (96 is 100%). Before Windows
// 10 1607 it returns the system DPI.
func GetDpiForWindow(h HWND) uint32 {
	if procGetDpiForWindow.Find() == nil {
		if r, _, _ := procGetDpiForWindow.Call(uintptr(h)); r != 0 {
			return uint32(r)
		}
	}
	return GetDpiForSystem()
}

// GetDpiForSystem returns the system DPI.
func GetDpiForSystem() uint32 {
	if procGetDpiForSystem.Find() == nil {
		if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
			return uint32(r)
		}
	}
	dc := GetDC(0)
	defer ReleaseDC(0, dc)
	if d := GetDeviceCaps(dc, LOGPIXELSX); d > 0 {
		return uint32(d)
	}
	return USER_DEFAULT_SCREEN_DPI
}

// SetProcessDpiAwarenessContext declares how the process handles DPI.
// Where the call is missing (before Windows 10 1703) it falls back to
// SetProcessDPIAware (system aware).
func SetProcessDpiAwarenessContext(ctx uintptr) error {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		return boolErr(procSetProcessDpiAwarenessContext.Call(ctx))
	}
	return boolErr(procSetProcessDPIAware.Call())
}

// PeekMessage takes the next message if there is one.
func PeekMessage(m *Msg, h HWND, min, max uint32, remove uint32) bool {
	r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(m)), uintptr(h), uintptr(min), uintptr(max), uintptr(remove))
	return r != 0
}

// GetMessage waits for a message. It returns false for WM_QUIT.
func GetMessage(m *Msg, h HWND, min, max uint32) (bool, error) {
	r, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(m)), uintptr(h), uintptr(min), uintptr(max))
	if int32(r) == -1 {
		return false, lastErr(err)
	}
	return r != 0, nil
}

// TranslateMessage turns key messages into character messages.
func TranslateMessage(m *Msg) bool {
	r, _, _ := procTranslateMessage.Call(uintptr(unsafe.Pointer(m)))
	return r != 0
}

// DispatchMessage calls the message's window procedure.
func DispatchMessage(m *Msg) uintptr {
	r, _, _ := procDispatchMessageW.Call(uintptr(unsafe.Pointer(m)))
	return r
}

// PostMessage queues a message; it may be called from any thread.
func PostMessage(h HWND, msg uint32, wp, lp uintptr) error {
	return boolErr(procPostMessageW.Call(uintptr(h), uintptr(msg), wp, lp))
}

// QueueStatus returns which of the kinds of messages in flags (QS_KEY and so
// on) the calling thread's queue holds now.
func QueueStatus(flags uint32) uint32 {
	r, _, _ := procGetQueueStatus.Call(uintptr(flags))
	return uint32(HIWORD(r))
}

// SendMessage calls a window's procedure and waits for it.
func SendMessage(h HWND, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(uintptr(h), uintptr(msg), wp, lp)
	return r
}

// PostQuitMessage posts WM_QUIT to the thread.
func PostQuitMessage(code int32) { procPostQuitMessage.Call(uintptr(code)) }

// MsgWaitForMultipleObjectsEx waits for handles or for input in the
// thread's queue (QS_* in wakeMask), up to ms milliseconds (INFINITE).
func MsgWaitForMultipleObjectsEx(handles []Handle, ms uint32, wakeMask, flags uint32) (uint32, error) {
	var p *Handle
	if len(handles) > 0 {
		p = &handles[0]
	}
	// Converted in the call itself, so Call keeps the array alive.
	r, _, err := procMsgWaitForMultipleObjectsEx.Call(uintptr(len(handles)), uintptr(unsafe.Pointer(p)), uintptr(ms), uintptr(wakeMask), uintptr(flags))
	if uint32(r) == WAIT_FAILED {
		return WAIT_FAILED, lastErr(err)
	}
	return uint32(r), nil
}

// GetDC returns the client area's device context (the screen's for 0).
func GetDC(h HWND) HDC {
	r, _, _ := procGetDC.Call(uintptr(h))
	return HDC(r)
}

// ReleaseDC releases a device context from GetDC.
func ReleaseDC(h HWND, dc HDC) { procReleaseDC.Call(uintptr(h), uintptr(dc)) }

// BeginPaint prepares a window for painting in WM_PAINT.
func BeginPaint(h HWND, ps *PaintStruct) HDC {
	r, _, _ := procBeginPaint.Call(uintptr(h), uintptr(unsafe.Pointer(ps)))
	return HDC(r)
}

// EndPaint ends painting started by BeginPaint.
func EndPaint(h HWND, ps *PaintStruct) { procEndPaint.Call(uintptr(h), uintptr(unsafe.Pointer(ps))) }

// InvalidateRect adds r (nil: the whole client area) to the update region.
func InvalidateRect(h HWND, r *Rect, erase bool) error {
	return boolErr(procInvalidateRect.Call(uintptr(h), uintptr(unsafe.Pointer(r)), b2u(erase)))
}

// ValidateRect removes r (nil: everything) from the update region.
func ValidateRect(h HWND, r *Rect) error {
	return boolErr(procValidateRect.Call(uintptr(h), uintptr(unsafe.Pointer(r))))
}

// LoadCursor loads a cursor; for a system cursor pass inst 0 and
// MakeIntResource(IDC_*).
func LoadCursor(inst HINSTANCE, name uintptr) (HCURSOR, error) {
	r, _, err := procLoadCursorW.Call(uintptr(inst), name)
	if r == 0 {
		return 0, lastErr(err)
	}
	return HCURSOR(r), nil
}

// LoadIcon loads an icon resource; resource id 1 is the usual
// application icon embedded by resource compilers.
func LoadIcon(inst HINSTANCE, name uintptr) (HICON, error) {
	r, _, err := procLoadIconW.Call(uintptr(inst), name)
	if r == 0 {
		return 0, lastErr(err)
	}
	return HICON(r), nil
}

// SetCursor sets the cursor shape (0 hides it) and returns the previous.
func SetCursor(c HCURSOR) HCURSOR {
	r, _, _ := procSetCursor.Call(uintptr(c))
	return HCURSOR(r)
}

// GetCursorPos returns the cursor position in screen coordinates.
func GetCursorPos() (Point, error) {
	var p Point
	err := boolErr(procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))))
	return p, err
}

// TrackMouseEventFor asks for WM_MOUSELEAVE (TME_LEAVE) or WM_MOUSEHOVER
// for h.
func TrackMouseEventFor(h HWND, flags uint32, hoverMillis uint32) error {
	t := TrackMouseEvent{Size: sizeofTrackMouseEvent, Flags: flags, Track: h, HoverTime: hoverMillis}
	return boolErr(procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t))))
}

// FlashWindowEx flashes h's caption or task bar button, or both, to ask
// for the user's attention: flags is a combination of the FLASHW_
// values, count how many times to flash (0 with FLASHW_TIMER or
// FLASHW_TIMERNOFG: until stopped), timeoutMillis the flash rate (0: the
// cursor blink rate). FLASHW_STOP stops it. It reports whether the
// window was active before the call.
func FlashWindowEx(h HWND, flags, count, timeoutMillis uint32) bool {
	fi := FlashWInfo{Size: sizeofFlashWInfo, Window: h, Flags: flags, Count: count, Timeout: timeoutMillis}
	r, _, _ := procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
	return r != 0
}

// SetCapture sends mouse input to h even outside it.
func SetCapture(h HWND) HWND {
	r, _, _ := procSetCapture.Call(uintptr(h))
	return HWND(r)
}

// ReleaseCapture ends SetCapture.
func ReleaseCapture() error { return boolErr(procReleaseCapture.Call()) }

// GetCapture returns the window that has the mouse captured, or 0.
func GetCapture() HWND {
	r, _, _ := procGetCapture.Call()
	return HWND(r)
}

// GetKeyState returns a key's state as of the current message: the high
// bit is set while it is down, the low bit when a toggle key is on.
func GetKeyState(vk int32) int16 {
	r, _, _ := procGetKeyState.Call(uintptr(vk))
	return int16(r)
}

// GetAsyncKeyState returns a key's state right now.
func GetAsyncKeyState(vk int32) int16 {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return int16(r)
}

// MapVirtualKey translates between virtual keys, scan codes and
// characters (MAPVK_*).
func MapVirtualKey(code, mapType uint32) uint32 {
	r, _, _ := procMapVirtualKeyW.Call(uintptr(code), uintptr(mapType))
	return uint32(r)
}

// GetKeyboardLayout returns the active keyboard layout (an HKL) of a
// thread, 0 meaning the calling one. Added in 0.6.
func GetKeyboardLayout(thread uint32) uintptr {
	r, _, _ := procGetKeyboardLayout.Call(uintptr(thread))
	return r
}

// ToUnicodeEx writes the UTF-16 text a key types on layout hkl to buf and
// returns its length, or a negative number for a dead key. state holds the
// virtual keys down (0x80) and locked (1). Pass TOUNICODE_KEEP_STATE in
// flags to leave the dead key waiting in the thread as it is. Added in 0.6.
func ToUnicodeEx(vk, scan uint32, state *[256]byte, buf []uint16, flags uint32, hkl uintptr) int32 {
	if len(buf) == 0 {
		return 0
	}
	r, _, _ := procToUnicodeEx.Call(uintptr(vk), uintptr(scan), uintptr(unsafe.Pointer(state)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(flags), hkl)
	return int32(r)
}

// ScreenToClient converts a screen point to h's client coordinates.
func ScreenToClient(h HWND, p Point) Point {
	procScreenToClient.Call(uintptr(h), uintptr(unsafe.Pointer(&p)))
	return p
}

// ClientToScreen converts a point in h's client area to the screen.
func ClientToScreen(h HWND, p Point) Point {
	procClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&p)))
	return p
}

// MonitorFromWindow returns the monitor a window is mostly on.
func MonitorFromWindow(h HWND, flags uint32) HMONITOR {
	r, _, _ := procMonitorFromWindow.Call(uintptr(h), uintptr(flags))
	return HMONITOR(r)
}

// MonitorFromPoint returns the monitor containing a screen point.
func MonitorFromPoint(p Point, flags uint32) HMONITOR {
	// POINT is passed by value: two int32s packed into one argument on
	// 64-bit, two arguments on 32-bit.
	var r uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		r, _, _ = procMonitorFromPoint.Call(uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, uintptr(flags))
	} else {
		r, _, _ = procMonitorFromPoint.Call(uintptr(p.X), uintptr(p.Y), uintptr(flags))
	}
	return HMONITOR(r)
}

// GetMonitorInfo returns a monitor's rectangle and work area.
func GetMonitorInfo(m HMONITOR) (MonitorInfo, error) {
	mi := MonitorInfo{Size: sizeofMonitorInfo}
	err := boolErr(procGetMonitorInfoW.Call(uintptr(m), uintptr(unsafe.Pointer(&mi))))
	return mi, err
}

// GetWindowPlacement returns the window's show state and restored
// position.
func GetWindowPlacement(h HWND) (WindowPlacement, error) {
	wp := WindowPlacement{Length: sizeofWindowPlacement}
	err := boolErr(procGetWindowPlacement.Call(uintptr(h), uintptr(unsafe.Pointer(&wp))))
	return wp, err
}

// SetWindowPlacement sets the show state and restored position.
func SetWindowPlacement(h HWND, wp *WindowPlacement) error {
	wp.Length = sizeofWindowPlacement
	return boolErr(procSetWindowPlacement.Call(uintptr(h), uintptr(unsafe.Pointer(wp))))
}

// GetWindowLongPtr reads a window value (GWL_STYLE, GWLP_USERDATA, ...).
func GetWindowLongPtr(h HWND, index int32) uintptr {
	r, _, _ := procGetWindowLongPtrW.Call(uintptr(h), uintptr(index))
	return r
}

// SetWindowLongPtr sets a window value and returns the old one.
func SetWindowLongPtr(h HWND, index int32, v uintptr) uintptr {
	r, _, _ := procSetWindowLongPtrW.Call(uintptr(h), uintptr(index), v)
	return r
}

// IsZoomed reports whether the window is maximized.
func IsZoomed(h HWND) bool { r, _, _ := procIsZoomed.Call(uintptr(h)); return r != 0 }

// IsIconic reports whether the window is minimized.
func IsIconic(h HWND) bool { r, _, _ := procIsIconic.Call(uintptr(h)); return r != 0 }

// IsWindowVisible reports whether the window has WS_VISIBLE.
func IsWindowVisible(h HWND) bool { r, _, _ := procIsWindowVisible.Call(uintptr(h)); return r != 0 }

// GetForegroundWindow returns the window the user works in.
func GetForegroundWindow() HWND { r, _, _ := procGetForegroundWindow.Call(); return HWND(r) }

// SetForegroundWindow brings a window to the front and activates it,
// when Windows allows the process to.
func SetForegroundWindow(h HWND) bool {
	r, _, _ := procSetForegroundWindow.Call(uintptr(h))
	return r != 0
}

// GetFocus returns the thread's window with keyboard focus.
func GetFocus() HWND { r, _, _ := procGetFocus.Call(); return HWND(r) }

// SetFocus gives h keyboard focus.
func SetFocus(h HWND) HWND { r, _, _ := procSetFocus.Call(uintptr(h)); return HWND(r) }

// SetTimer starts a timer that posts WM_TIMER with id every ms
// milliseconds.
func SetTimer(h HWND, id uintptr, ms uint32) error {
	return boolErr(procSetTimer.Call(uintptr(h), id, uintptr(ms), 0))
}

// KillTimer stops a timer.
func KillTimer(h HWND, id uintptr) error { return boolErr(procKillTimer.Call(uintptr(h), id)) }

// GetDoubleClickTime returns the double-click interval in milliseconds.
func GetDoubleClickTime() uint32 { r, _, _ := procGetDoubleClickTime.Call(); return uint32(r) }

// GetSystemMetrics returns a system metric (SM_*).
func GetSystemMetrics(index int32) int32 {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int32(r)
}

// SystemParametersInfo reads or sets a system parameter (SPI_*).
func SystemParametersInfo(action, uiParam uint32, pv unsafe.Pointer, winIni uint32) error {
	return boolErr(procSystemParametersInfoW.Call(uintptr(action), uintptr(uiParam), uintptr(pv), uintptr(winIni)))
}

// UpdateLayeredWindow updates a WS_EX_LAYERED window from a memory DC
// with per-pixel alpha (ULW_ALPHA). dst may be nil to keep the position.
func UpdateLayeredWindow(h HWND, screenDC HDC, dst *Point, size *Size, src HDC, srcPt *Point, key uint32, blend *BlendFunction, flags uint32) error {
	return boolErr(procUpdateLayeredWindow.Call(uintptr(h), uintptr(screenDC), uintptr(unsafe.Pointer(dst)),
		uintptr(unsafe.Pointer(size)), uintptr(src), uintptr(unsafe.Pointer(srcPt)), uintptr(key),
		uintptr(unsafe.Pointer(blend)), uintptr(flags)))
}

// MessageBeep plays a system sound (0xFFFFFFFF: simple beep).
func MessageBeep(kind uint32) { procMessageBeep.Call(uintptr(kind)) }

// MessageBox shows a modal message box and returns the button pressed.
func MessageBox(owner HWND, text, caption string, flags uint32) int32 {
	r, _, _ := procMessageBoxW.Call(uintptr(owner), uintptr(unsafe.Pointer(UTF16Ptr(text))),
		uintptr(unsafe.Pointer(UTF16Ptr(caption))), uintptr(flags))
	return int32(r)
}

// System metrics used with GetSystemMetrics.
const (
	SM_CXSCREEN    = 0
	SM_CYSCREEN    = 1
	SM_CXDRAG      = 68
	SM_CYDRAG      = 69
	SM_CXDOUBLECLK = 36
	SM_CYDOUBLECLK = 37
)
