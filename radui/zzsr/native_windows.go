//go:build windows && (amd64 || arm64)

package main

// A window of native controls made with syscall only, to hear what a
// screen reader says for them: the same controls, in the same order, as
// -mode probe's.

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	getModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	registerClass    = user32.NewProc("RegisterClassExW")
	createWindow     = user32.NewProc("CreateWindowExW")
	defWindowProc    = user32.NewProc("DefWindowProcW")
	loadCursor       = user32.NewProc("LoadCursorW")
	getMessage       = user32.NewProc("GetMessageW")
	isDialogMessage  = user32.NewProc("IsDialogMessageW")
	translateMessage = user32.NewProc("TranslateMessage")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	sendMessage      = user32.NewProc("SendMessageW")
	postQuitMessage  = user32.NewProc("PostQuitMessage")
	postMessage      = user32.NewProc("PostMessageW")
	getFocus         = user32.NewProc("GetFocus")
	setFocus         = user32.NewProc("SetFocus")
	isChild          = user32.NewProc("IsChild")
	showWindow       = user32.NewProc("ShowWindow")
)

// wndClassEx is WNDCLASSEXW.
type wndClassEx struct {
	size, style                        uint32
	wndProc                            uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

// message is MSG.
type message struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
}

const (
	wmSize     = 0x0005
	wmDestroy  = 0x0002
	wmActivate = 0x0006
	wmSetFocus = 0x0007
	wmRefocus  = 0x8000 // WM_APP: after activation, see to the focus

	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsChild            = 0x40000000
	wsBorder           = 0x00800000
	wsTabStop          = 0x00010000
	bsAutoCheckBox     = 0x3
	esPassword         = 0x20
	esAutoHScroll      = 0x80
	lbsNotify          = 0x1
	lbAddString        = 0x180
	cwUseDefault       = 0x80000000
	colorBtnFace       = 15
	idcArrow           = 32512
)

func utf16p(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		panic(err) // a NUL in one of our own strings
	}
	return p
}

// childHasFocus returns the focus and whether one of hwnd's controls has it.
func childHasFocus(hwnd uintptr) (uintptr, bool) {
	f, _, _ := getFocus.Call()
	c, _, _ := isChild.Call(hwnd, f)
	return f, c != 0
}

// lastFocus is the control that had the focus. A dialog gets it back by
// itself when its window is activated again; a plain window has to.
var lastFocus uintptr

var wndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case wmActivate:
		if wp&0xFFFF != 0 {
			// Restoring from minimized does not always send WM_SETFOCUS.
			postMessage.Call(hwnd, wmRefocus, 0, 0)
		} else if f, ok := childHasFocus(hwnd); ok { // WA_INACTIVE
			lastFocus = f
		}
	case wmSize:
		if wp == 0 { // SIZE_RESTORED
			postMessage.Call(hwnd, wmRefocus, 0, 0)
		}
	case wmRefocus:
		if _, ok := childHasFocus(hwnd); !ok && lastFocus != 0 {
			setFocus.Call(lastFocus)
		}
		return 0
	case wmSetFocus:
		if lastFocus != 0 {
			setFocus.Call(lastFocus)
			return 0
		}
	case wmDestroy:
		postQuitMessage.Call(0)
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, msg, wp, lp)
	return r
})

func runNative() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	instance, _, _ := getModuleHandle.Call(0)
	cursor, _, _ := loadCursor.Call(0, idcArrow)
	class := utf16p("zzsrNative")
	wc := wndClassEx{wndProc: wndProc, instance: instance, cursor: cursor, background: colorBtnFace + 1, className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if a, _, err := registerClass.Call(uintptr(unsafe.Pointer(&wc))); a == 0 {
		return fmt.Errorf("RegisterClassEx: %w", err)
	}
	win, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(utf16p("Reader native"))),
		wsOverlappedWindow, cwUseDefault, cwUseDefault, 700, 480, 0, 0, instance, 0)
	if win == 0 {
		return fmt.Errorf("CreateWindowEx: %w", err)
	}
	var failed error
	// The order of creation is the tab order, and it is the STATIC just
	// before the EDIT that names it.
	child := func(id uintptr, class, text string, style, y, h uintptr) uintptr {
		c, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(utf16p(class))), uintptr(unsafe.Pointer(utf16p(text))),
			wsChild|wsVisible|style, 10, y, 300, h, win, id, instance, 0)
		if c == 0 && failed == nil {
			failed = fmt.Errorf("CreateWindowEx %s: %w", class, err)
		}
		return c
	}
	save := child(101, "BUTTON", "Save file", wsTabStop, 10, 28)
	child(102, "BUTTON", "Wrap lines", wsTabStop|bsAutoCheckBox, 46, 24)
	child(103, "STATIC", "Secret word", 0, 80, 20)
	child(104, "EDIT", "", wsTabStop|wsBorder|esPassword|esAutoHScroll, 104, 24)
	list := child(105, "LISTBOX", "", wsTabStop|wsBorder|lbsNotify, 138, 120)
	if failed != nil {
		return failed
	}
	for _, s := range []string{"Apple", "Banana", "Cherry"} {
		sendMessage.Call(list, lbAddString, 0, uintptr(unsafe.Pointer(utf16p(s))))
	}
	lastFocus = save
	showWindow.Call(win, 1) // SW_SHOWNORMAL
	setFocus.Call(save)
	for {
		var m message
		r, _, err := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(r) {
		case 0:
			return nil
		case -1:
			return fmt.Errorf("GetMessage: %w", err)
		}
		if d, _, _ := isDialogMessage.Call(win, uintptr(unsafe.Pointer(&m))); d == 0 {
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}
