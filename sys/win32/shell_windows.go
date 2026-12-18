//go:build windows

package win32

import (
	"fmt"
	"runtime"
	"unsafe"
)

var procShellExecuteW = shell32.Proc("ShellExecuteW")

// ShellExecute asks the shell to perform verb ("open", "print", "edit";
// "" means the default verb) on file, which may be a path, a URL or a
// program; params and dir are passed to a program and may be empty, and
// show is an SW_ value. It returns once the shell has handed the job to
// the handler, not when the handler finishes. Some handlers need COM on
// the calling thread; call it from a thread that runs a message loop or
// has called CoInitializeEx. A string holding a NUL is refused.
func ShellExecute(owner HWND, verb, file, params, dir string, show int32) error {
	if err := procShellExecuteW.Find(); err != nil {
		return err
	}
	// A NUL would cut the string short ("a.exe\x00.txt" opens a.exe), so
	// it is refused rather than truncated as UTF16Ptr does.
	var bad error
	ptr := func(s string) *uint16 {
		if s == "" {
			return nil
		}
		u, err := utf16z(s)
		if err != nil {
			bad = err
			return nil
		}
		return &u[0]
	}
	v, f, p, d := ptr(verb), ptr(file), ptr(params), ptr(dir)
	if bad != nil {
		return bad
	}
	r, _, _ := procShellExecuteW.Call(uintptr(owner), uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(f)),
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(d)), uintptr(show))
	runtime.KeepAlive(v)
	runtime.KeepAlive(f)
	runtime.KeepAlive(p)
	runtime.KeepAlive(d)
	// Results above 32 mean success; smaller ones are SE_ERR codes.
	if r > 32 {
		return nil
	}
	return &ShellError{Code: int(r)}
}

// ShellError is a failed ShellExecute; Code is its SE_ERR value.
type ShellError struct{ Code int }

// Error returns the error message.
func (e *ShellError) Error() string {
	msg := map[int]string{
		0: "out of memory", 2: "file not found", 3: "path not found",
		5: "access denied", 8: "out of memory", 26: "sharing violation",
		27: "file association incomplete", 28: "DDE timeout", 29: "DDE failed",
		30: "DDE busy", 31: "no application is associated with this file type",
		32: "DLL not found",
	}[e.Code]
	if msg == "" {
		msg = "error"
	}
	return fmt.Sprintf("win32: ShellExecute: %s (%d)", msg, e.Code)
}

var procSHChangeNotify = shell32.Proc("SHChangeNotify")

// SHChangeNotify tells the shell about a change it should pick up, such
// as SHCNE_ASSOCCHANGED after file associations were written; flags is
// an SHCNF_ value saying what item1 and item2 hold (0 for none).
func SHChangeNotify(event int32, flags uint32, item1, item2 uintptr) {
	procSHChangeNotify.Call(uintptr(uint32(event)), uintptr(flags), item1, item2)
}
