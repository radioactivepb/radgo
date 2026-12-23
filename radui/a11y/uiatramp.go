package a11y

// trampSlot names one vtable slot.
type trampSlot struct {
	i    ifaceIndex
	slot int
}

// trampSlots lists, for each architecture, the vtable slots whose entry
// is a Go assembly trampoline instead of a plain syscall.NewCallback
// thunk (UIA_DESIGN.md sections 10.1 and 10.1a): the methods that receive
// a double, or a UiaPoint, in floating-point registers. The order is the
// order of the trampolines in uiatramp_windows_<arch>.s: trampoline k
// jumps through trampThunks[k] and serves trampSlots[hostABI][k].
//
// No build tag, so the Linux tests compare it with needsTrampoline for
// every architecture; uiatramp_windows_test.go checks on Windows that
// the assembly provides exactly these.
var trampSlots = [nABI][]trampSlot{
	abi386: nil, // stdcall: doubles arrive as stack words
	abiAMD64: {
		{uiFragmentRoot, 3}, // ElementProviderFromPoint(x XMM1, y XMM2, out R9)
		{uiRangeValue, 3},   // SetValue(value XMM1)
		{uiScroll, 4},       // SetScrollPercent(h XMM1, v XMM2)
		// ITextProvider::RangeFromPoint gets its UiaPoint as a pointer to a copy.
	},
	abiARM64: {
		{uiFragmentRoot, 3}, // ElementProviderFromPoint(x D0, y D1, out X1)
		{uiRangeValue, 3},   // SetValue(value D0)
		{uiText, 6},         // RangeFromPoint(UiaPoint in D0 and D1, out X1)
		{uiScroll, 4},       // SetScrollPercent(h D0, v D1)
	},
}

// trampIndex is k such that trampSlots[a][k] is slot s of interface i,
// or -1.
func trampIndex(a abi, i ifaceIndex, s int) int {
	for k, t := range trampSlots[a] {
		if t.i == i && t.slot == s {
			return k
		}
	}
	return -1
}
