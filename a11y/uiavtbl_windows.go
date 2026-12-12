package a11y

import "syscall"

// fillVtables puts one syscall.NewCallback thunk in every slot of every
// vtable: about a hundred, far below the runtime's limit of 2000, and
// never freed, so a late call never lands in freed code (section 8.3).
// Each thunk knows its interface and slot and takes exactly as many
// words as the method's form on this architecture has (section 10.1); on
// 386 that is the number of stack words the stdcall callee pops.
//
// A method that receives a double in a floating-point register on amd64
// or arm64 gets an assembly trampoline (section 10.1, uiatramp_*): the
// thunk goes into trampThunks and the vtable slot holds the trampoline,
// which moves the double's bits into the integer register the thunk
// reads and jumps to it. trampThunks is written before the vtable is
// published (newObject runs this under vtablesOnce before any object
// exists), so a trampoline never jumps through an empty word.
func fillVtables() {
	for i := range nIfaces {
		for s := range comIfaces[i].methods {
			m := &comIfaces[i].methods[s]
			cb := syscall.NewCallback(thunk(i, s, wordsOf(m, hostABI)))
			if !needsTrampoline(hostABI, m.ps) {
				vtables[i][s] = cb
				continue
			}
			k := trampIndex(hostABI, i, s)
			if k < 0 || k >= len(trampThunks) {
				panic("a11y: UIA method " + comIfaces[i].methods[s].name + " needs a trampoline this architecture lacks")
			}
			trampThunks[k] = cb
			vtables[i][s] = trampEntry(k)
		}
	}
}

// thunk returns a callback of n word arguments, this included, that
// passes them to dispatch. The longest form is FindAttribute on 386:
// this, the attribute, four words of VARIANT, backward and the out
// pointer.
func thunk(i ifaceIndex, s, n int) any {
	switch n {
	case 1:
		return func(t uintptr) uintptr { return dispatch(i, s, t, nil) }
	case 2:
		return func(t, a uintptr) uintptr { return dispatch(i, s, t, []uintptr{a}) }
	case 3:
		return func(t, a, b uintptr) uintptr { return dispatch(i, s, t, []uintptr{a, b}) }
	case 4:
		return func(t, a, b, c uintptr) uintptr { return dispatch(i, s, t, []uintptr{a, b, c}) }
	case 5:
		return func(t, a, b, c, d uintptr) uintptr { return dispatch(i, s, t, []uintptr{a, b, c, d}) }
	case 6:
		return func(t, a, b, c, d, e uintptr) uintptr { return dispatch(i, s, t, []uintptr{a, b, c, d, e}) }
	case 7:
		return func(t, a, b, c, d, e, f uintptr) uintptr { return dispatch(i, s, t, []uintptr{a, b, c, d, e, f}) }
	case 8:
		return func(t, a, b, c, d, e, f, g uintptr) uintptr {
			return dispatch(i, s, t, []uintptr{a, b, c, d, e, f, g})
		}
	}
	panic("a11y: no UIA thunk of this arity")
}
