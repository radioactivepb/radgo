package winshell

import (
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var procGetClassNameW = win32.NewDLL("user32.dll").Proc("GetClassNameW")

// IsConsole reports whether hwnd is a console's window. Windows names a
// console program as its owner (GetWindowThreadProcessId), though it is not
// the program's own: closing it ends the program, and everything else in
// the console, without asking.
func IsConsole(hwnd win32.HWND) bool {
	var class [32]uint16
	n, _, _ := procGetClassNameW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	return ConsoleClass(syscall.UTF16ToString(class[:n]))
}
