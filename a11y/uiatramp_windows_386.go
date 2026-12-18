package a11y

// windows/386 needs no trampoline: stdcall passes a double as two stack
// words and a UiaPoint as four, which a syscall.NewCallback thunk
// receives as plain words (UIA_DESIGN.md section 10.1a).

// trampThunks has no entries on 386.
var trampThunks [0]uintptr

// trampEntry is never called on 386, where trampSlots is empty.
func trampEntry(k int) uintptr { panic("a11y: no UIA trampolines on windows/386") }
