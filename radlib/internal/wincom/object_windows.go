//go:build windows

package wincom

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// objects are the live objects NewObject made.
var objects objTable

// The IUnknown methods every Interface's vtable starts with, made once
// per process.
var (
	unknownOnce sync.Once
	unknownFns  [3]uintptr
)

func unknownVtbl() [3]uintptr {
	unknownOnce.Do(func() {
		unknownFns = [3]uintptr{
			syscall.NewCallback(objQueryInterface),
			syscall.NewCallback(objAddRef),
			syscall.NewCallback(objRelease),
		}
	})
	return unknownFns
}

// vtable returns the interface's vtable, made at first use.
func (itf *Interface) vtable() ([]uintptr, error) {
	itf.once.Do(func() {
		u := unknownVtbl()
		v := append([]uintptr{}, u[:]...)
		for _, m := range itf.Methods {
			var cb uintptr
			func() {
				defer func() {
					if recover() != nil {
						itf.err = errors.New("wincom: an Interface method is not a callback function")
					}
				}()
				cb = syscall.NewCallback(m)
			}()
			if itf.err != nil {
				return
			}
			v = append(v, cb)
		}
		itf.vtbl = v
	})
	return itf.vtbl, itf.err
}

// NewObject makes a COM object that implements itf with Go functions and
// carries state (ObjectState returns it). It answers QueryInterface for
// IUnknown, itf.IID and, unless itf.NotAgile, IAgileObject (so WinRT may
// call it from any thread: its methods must be safe for that). It has one
// reference, the caller's; when the last is released its memory is freed.
// Its address is outside the Go heap, so Windows may keep it as long as it
// likes.
func NewObject(itf *Interface, state any) (uintptr, error) {
	vtbl, err := itf.vtable()
	if err != nil {
		return 0, err
	}
	p, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
	if p == 0 {
		return 0, errors.New("wincom: CoTaskMemAlloc failed")
	}
	*win32.FromLParam[uintptr](p) = uintptr(unsafe.Pointer(&vtbl[0]))
	objects.add(p, itf, state)
	return p, nil
}

// ObjectState returns the state of an object NewObject made, or nil for
// any other address (or one already freed).
func ObjectState(this uintptr) any {
	if e := objects.lookup(this); e != nil {
		return e.state
	}
	return nil
}

func objQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return hresult(ePointer)
	}
	out := win32.FromLParam[uintptr](ppv)
	*out = 0
	e := objects.lookup(this)
	if e == nil || riid == 0 {
		return hresult(eNoInterface)
	}
	g := *win32.FromLParam[GUID](riid)
	if g != IIDIUnknown && g != e.itf.IID && (g != IIDIAgileObject || e.itf.NotAgile) {
		return hresult(eNoInterface)
	}
	if objects.addRef(this) == 0 {
		return hresult(eNoInterface)
	}
	*out = this
	return hresult(sOK)
}

func objAddRef(this uintptr) uintptr { return uintptr(objects.addRef(this)) }

func objRelease(this uintptr) uintptr {
	n, free := objects.release(this)
	if free {
		procCoTaskMemFree.Call(this)
	}
	return uintptr(n)
}

// hresult returns h as a callback's return value.
func hresult(h win32.HRESULT) uintptr { return uintptr(uint32(h)) }
