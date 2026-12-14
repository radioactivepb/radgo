//go:build !windows

package a11y

import "fmt"

// comCall calls slot of the COM interface pointer this, as a client
// does: it reads the object's vtable word and the slot's entry from
// memory. Off Windows the entry is a token naming the interface and slot
// (uiavtbl_other.go), resolved here to the Go function behind it. args
// are the argument words after this, in the host's form.
func comCall(this uintptr, slot int, args ...uintptr) uintptr {
	vt := readWord(this)
	if vt == 0 {
		panic(fmt.Sprintf("comCall: no vtable at %#x", this))
	}
	code := readWord(vt + uintptr(slot)*ptrSize)
	i, s, ok := fakeCode(code)
	if !ok || s != slot {
		panic(fmt.Sprintf("comCall: slot %d of the vtable at %#x holds %#x, not a method", slot, vt, code))
	}
	return dispatch(i, s, this, args)
}

// fakeCode decodes a token written by fillVtables.
func fakeCode(code uintptr) (i ifaceIndex, slot int, ok bool) {
	if code&^0xFFFF != fakeCodeBase {
		return 0, 0, false
	}
	i, slot = ifaceIndex(code>>8&0xFF), int(code&0xFF)
	if i >= nIfaces || slot >= len(comIfaces[i].methods) {
		return 0, 0, false
	}
	return i, slot, true
}
