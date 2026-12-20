//go:build windows

package win32

import (
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	procGetModuleHandleW   = kernel32.Proc("GetModuleHandleW")
	procGlobalAlloc        = kernel32.Proc("GlobalAlloc")
	procGlobalFree         = kernel32.Proc("GlobalFree")
	procGlobalLock         = kernel32.Proc("GlobalLock")
	procGlobalUnlock       = kernel32.Proc("GlobalUnlock")
	procGlobalSize         = kernel32.Proc("GlobalSize")
	procCreateEventW       = kernel32.Proc("CreateEventW")
	procSetEvent           = kernel32.Proc("SetEvent")
	procResetEvent         = kernel32.Proc("ResetEvent")
	procCloseHandle        = kernel32.Proc("CloseHandle")
	procGetCurrentThreadId = kernel32.Proc("GetCurrentThreadId")
)

// GetModuleHandle returns the program's own module handle.
func GetModuleHandle() HINSTANCE {
	r, _, _ := procGetModuleHandleW.Call(0)
	return HINSTANCE(r)
}

// GlobalAlloc allocates global memory (GMEM_MOVEABLE for the clipboard).
func GlobalAlloc(flags uint32, size uintptr) (Handle, error) {
	r, _, err := procGlobalAlloc.Call(uintptr(flags), size)
	if r == 0 {
		return 0, lastErr(err)
	}
	return Handle(r), nil
}

// GlobalFree frees global memory.
func GlobalFree(h Handle) { procGlobalFree.Call(uintptr(h)) }

// GlobalLock returns a pointer to global memory; pair with GlobalUnlock.
func GlobalLock(h Handle) (unsafe.Pointer, error) {
	r, _, err := procGlobalLock.Call(uintptr(h))
	if r == 0 {
		return nil, lastErr(err)
	}
	return ptrFrom(r), nil
}

// GlobalUnlock ends a GlobalLock.
func GlobalUnlock(h Handle) { procGlobalUnlock.Call(uintptr(h)) }

// GlobalSize returns the size of global memory in bytes.
func GlobalSize(h Handle) uintptr { r, _, _ := procGlobalSize.Call(uintptr(h)); return r }

// CreateEvent creates an unnamed event object.
func CreateEvent(manualReset, initial bool) (Handle, error) {
	r, _, err := procCreateEventW.Call(0, b2u(manualReset), b2u(initial), 0)
	if r == 0 {
		return 0, lastErr(err)
	}
	return Handle(r), nil
}

// SetEvent signals an event; it may be called from any thread.
func SetEvent(h Handle) error { return boolErr(procSetEvent.Call(uintptr(h))) }

// ResetEvent clears an event.
func ResetEvent(h Handle) error { return boolErr(procResetEvent.Call(uintptr(h))) }

// CloseHandle closes a kernel handle.
func CloseHandle(h Handle) error { return boolErr(procCloseHandle.Call(uintptr(h))) }

// GetCurrentThreadId returns the calling thread's id.
func GetCurrentThreadId() uint32 { r, _, _ := procGetCurrentThreadId.Call(); return uint32(r) }

// utf16Bytes returns s as NUL-terminated UTF-16.
func utf16Bytes(s string) []uint16 { return append(utf16.Encode([]rune(s)), 0) }

var _ = syscall.Errno(0)

// ptrFrom turns an address Windows returned (memory Go does not manage)
// into a pointer without tripping vet's uintptr check.
func ptrFrom(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }
