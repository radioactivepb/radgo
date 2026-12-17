package ffi

import (
	"runtime"
	"sync/atomic"
	"unsafe"
)

// The waits use public libSystem API only: one pthread mutex and one
// condition variable, shared by the dispatcher and every C thread that
// waits for a handler. Each waiter checks its own word under the mutex,
// and each change of a word is followed by a broadcast under the mutex,
// so no wake-up is lost. (The private __ulock_wait/__ulock_wake would
// let each thread sleep on its own word, but Mac App Store review flags
// private symbols, and the public os_sync_wait_on_address needs macOS
// 14.4.)
//
//go:cgo_import_dynamic libc_pthread_mutex_init pthread_mutex_init "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_pthread_mutex_lock pthread_mutex_lock "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_pthread_mutex_unlock pthread_mutex_unlock "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_pthread_cond_init pthread_cond_init "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_pthread_cond_wait pthread_cond_wait "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_pthread_cond_broadcast pthread_cond_broadcast "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc___error __error "/usr/lib/libSystem.B.dylib"

// Set in callback_darwin_$GOARCH.s.
var (
	libc_pthread_mutex_init_trampoline_addr     uintptr
	libc_pthread_mutex_lock_trampoline_addr     uintptr
	libc_pthread_mutex_unlock_trampoline_addr   uintptr
	libc_pthread_cond_init_trampoline_addr      uintptr
	libc_pthread_cond_wait_trampoline_addr      uintptr
	libc_pthread_cond_broadcast_trampoline_addr uintptr
)

// cbPMu and cbPCond are a pthread_mutex_t (64 bytes) and a
// pthread_cond_t (48 bytes) in Apple's layout, which the assembly uses
// by address. They are set up by cbStart before any callback pointer is
// handed out.
var (
	cbPMu   struct{ _ [8]uint64 }
	cbPCond struct{ _ [6]uint64 }
)

// cbStart initializes the mutex and condition variable.
func cbStart() {
	syscall_syscall6(libc_pthread_mutex_init_trampoline_addr, uintptr(unsafe.Pointer(&cbPMu)), 0, 0, 0, 0, 0)
	syscall_syscall6(libc_pthread_cond_init_trampoline_addr, uintptr(unsafe.Pointer(&cbPCond)), 0, 0, 0, 0, 0)
}

// pcall calls a pthread function on the mutex or condition variable.
func pcall(fn uintptr, a1, a2 unsafe.Pointer) {
	syscall_syscall6(fn, uintptr(a1), uintptr(a2), 0, 0, 0, 0)
}

// cbWait sleeps until *p is no longer val. The calls run as system
// calls, so the goroutine's P goes to other goroutines meanwhile; the
// goroutine stays on one thread while it holds the mutex, as pthread
// mutexes require.
func cbWait(p *uint32, val uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mu, cond := unsafe.Pointer(&cbPMu), unsafe.Pointer(&cbPCond)
	pcall(libc_pthread_mutex_lock_trampoline_addr, mu, nil)
	for atomic.LoadUint32(p) == val {
		pcall(libc_pthread_cond_wait_trampoline_addr, cond, mu)
	}
	pcall(libc_pthread_mutex_unlock_trampoline_addr, mu, nil)
}

// cbWake wakes the threads waiting for a word that has just changed
// (all of them: they share one condition variable, and each checks its
// own word).
func cbWake(uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mu := unsafe.Pointer(&cbPMu)
	pcall(libc_pthread_mutex_lock_trampoline_addr, mu, nil)
	pcall(libc_pthread_cond_broadcast_trampoline_addr, unsafe.Pointer(&cbPCond), nil)
	pcall(libc_pthread_mutex_unlock_trampoline_addr, mu, nil)
}
