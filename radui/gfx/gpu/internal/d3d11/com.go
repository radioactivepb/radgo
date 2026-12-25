//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"sync/atomic"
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

// ErrDriver is an error of a card whose driver fails.
var ErrDriver error = &callError{"D3D11CreateDevice", win32.HRESULT(-(1<<32 - driverInternalError))}

// ErrNoCard is the error of [Open] if Windows has no card.
var ErrNoCard = errors.New("there is no graphics card")

// hadCard says that this process has opened a card.
var hadCard atomic.Bool

// HadCard has [Away] know that the app has had a card in another process.
func HadCard() { hadCard.Store(true) }

// Passing reports whether err, from [Open], may be gone the next time: the
// card was lost meanwhile or away, or there was no memory. What else fails
// will fail again.
func Passing(err error) bool {
	switch code(err) {
	case deviceRemoved, deviceHung, deviceReset, driverInternalError, outOfMemory:
		return true
	}
	return Away(err)
}

// Away reports whether err, from [Open], says nothing against the card.
// While Windows updates a driver, which can take minutes, it has no card or
// one that can't be opened, for whatever reason it gives. So once a card did
// open, all errors of Windows are of this kind but those of a driver that
// fails.
func Away(err error) bool {
	switch code(err) {
	case outOfMemory:
		return true
	case deviceHung, driverInternalError:
		return false
	case 0:
		return errors.Is(err, ErrNoCard) && hadCard.Load()
	}
	return hadCard.Load()
}

// code returns the result of the call that failed with err, or 0.
func code(err error) uint32 {
	if c := (*callError)(nil); errors.As(err, &c) {
		return uint32(c.result)
	}
	return 0
}
