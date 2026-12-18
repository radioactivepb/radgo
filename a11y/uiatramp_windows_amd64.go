package a11y

// The Go side of uiatramp_windows_amd64.s (UIA_DESIGN.md section 10.1a).

// trampThunks[k] holds the syscall.NewCallback thunk that trampoline k
// jumps to, set by fillVtables before the vtable that names the
// trampoline is published. The assembly reads it.
var trampThunks [2]uintptr

// trampAddrs stores the code addresses of the trampolines, in the order
// of trampSlots[abiAMD64]. It is assembly, because the address of an
// assembly function is not available from Go (a Go func value of one
// points at an ABI wrapper, not at the code).
//
//go:noescape
func trampAddrs(t *[2]uintptr)

// trampEntry is the code address of trampoline k, for the vtable.
func trampEntry(k int) uintptr {
	var t [2]uintptr
	trampAddrs(&t)
	return t[k]
}
