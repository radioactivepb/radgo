package ffi

import "unsafe"

// __ulock_wait and __ulock_wake: libSystem's address wait, which
// libc++'s std::atomic::wait uses (macOS 10.12+). The public
// os_sync_wait_on_address needs macOS 14.4.
//
//go:cgo_import_dynamic libc___ulock_wait __ulock_wait "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc___ulock_wake __ulock_wake "/usr/lib/libSystem.B.dylib"

// Set in callback_darwin_$GOARCH.s.
var (
	libc___ulock_wait_trampoline_addr uintptr
	libc___ulock_wake_trampoline_addr uintptr
)

// UL_COMPARE_AND_WAIT (process-private, 32-bit) | ULF_NO_ERRNO (return
// -errno instead of setting errno).
const ulockOp = 0x01000001

// cbWait sleeps until *p is no longer val, or a wake or signal ends the
// wait early; the caller checks again. It runs as a system call, so the
// goroutine's P goes to other goroutines meanwhile.
func cbWait(p *uint32, val uint32) {
	syscall_syscall6(libc___ulock_wait_trampoline_addr, ulockOp, uintptr(unsafe.Pointer(p)), uintptr(val), 0, 0, 0)
}

// cbWake wakes the thread sleeping on the 32-bit word at p.
func cbWake(p uintptr) {
	syscall_syscall6(libc___ulock_wake_trampoline_addr, ulockOp, p, 0, 0, 0, 0)
}
