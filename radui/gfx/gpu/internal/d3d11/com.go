//go:build windows

package d3d11

import (
	"fmt"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// object is a COM object, or zero for none.
type object uintptr

// call calls the method in a slot of the object's table and returns what it
// returned. A pointer among the arguments has to be converted in the call
// itself: the pragma then keeps what it points to alive and in its place.
//
//go:uintptrescapes
func (o object) call(slot int, args ...uintptr) uintptr {
	var a [12]uintptr
	a[0] = uintptr(o)
	n := 1 + copy(a[1:], args)
	table := *win32.FromLParam[uintptr](uintptr(o))
	r, _, _ := syscall.SyscallN(*win32.FromLParam[uintptr](table + uintptr(slot)*unsafe.Sizeof(table)), a[:n]...)
	return r
}

// try is call for a method that returns an HRESULT.
//
//go:uintptrescapes
func (o object) try(what string, slot int, args ...uintptr) error {
	return check(what, o.call(slot, args...))
}

func (o object) release() {
	if o != 0 {
		o.call(2)
	}
}

// query returns another interface of the object, to be released.
func (o object) query(id *syscall.GUID) (object, error) {
	var x object
	return x, o.try("QueryInterface", 0, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&x)))
}

// callError is a call that failed.
type callError struct {
	what   string
	result win32.HRESULT
}

func (e *callError) Error() string { return fmt.Sprintf("%s: %v", e.what, e.result) }

func check(what string, r uintptr) error {
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return &callError{what, hr}
	}
	return nil
}
