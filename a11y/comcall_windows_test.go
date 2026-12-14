package a11y

import "syscall"

// comCall calls slot of the COM interface pointer this, as a client
// does: through the machine code in the vtable, which on Windows is a
// syscall.NewCallback thunk. args are the argument words after this.
func comCall(this uintptr, slot int, args ...uintptr) uintptr {
	fn := readWord(readWord(this) + uintptr(slot)*ptrSize)
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{this}, args...)...)
	return r
}
