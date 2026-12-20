package a11y

import "syscall"

// comCall calls slot of the COM interface pointer this, as a client
// does: through the machine code in the vtable, which on Windows is a
// syscall.NewCallback thunk or one of the trampolines in front of one.
// args are the argument words after this, in the forms f64Args and
// pointArgs give.
func comCall(this uintptr, slot int, args ...uintptr) uintptr {
	fn := callTarget(readWord(readWord(this) + uintptr(slot)*ptrSize))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{this}, args...)...)
	return r
}

// callTarget is the code comCall calls for the vtable entry fn.
//
// On windows/arm64 a trampoline reads its doubles from D0 and D1 and its
// out pointer from X1 (uiatramp_windows_arm64.s). syscall.SyscallN loads
// only X0-X7 there, never a D register, so a call to the trampoline
// passed the bits of x as the out pointer and the callback wrote through
// it: the test binary died at the first ElementProviderFromPoint
// (radgo #59; it hung until -timeout on an earlier run). The thunk
// behind the trampoline takes the words in the order f64Args and
// pointArgs give them (this, x bits, y bits, out), so the tests call
// it directly. The trampoline's own register moves need a caller that
// fills D registers: gate A0 and the E2E tests with a real UIA client.
//
// On amd64 SyscallN also copies the first four words into XMM0-XMM3,
// so the trampolines run as UIA would call them; 386 has none.
func callTarget(fn uintptr) uintptr {
	if hostABI != abiARM64 {
		return fn
	}
	for k := range trampSlots[hostABI] {
		if fn == trampEntry(k) {
			return trampThunks[k]
		}
	}
	return fn
}
