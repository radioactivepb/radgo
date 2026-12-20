//go:build !windows

package a11y

// Off Windows a vtable slot cannot hold machine code that a C caller
// could jump to (that needs cgo or assembly), so it holds a token naming
// the interface and slot. The tests' fake client reads the object's
// vtable word and the slot from memory exactly as a COM client does, and
// resolves the token to dispatch (UIA_DESIGN.md section 12.1 item 2).

const fakeCodeBase = 0x7AC00000

func fillVtables() {
	for i := range nIfaces {
		for s := range comIfaces[i].methods {
			vtables[i][s] = fakeCodeBase | uintptr(i)<<8 | uintptr(s)
		}
	}
}
