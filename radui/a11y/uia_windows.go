package a11y

// The Windows binding of the UIA provider (UIA_DESIGN.md section 11 and
// slice 3 of section 13): the real OLE Automation allocator and the
// UIAutomationCore functions behind uiaOS. Nothing reaches this code in
// a shipped build until slice 4 switches Open over; gate A0 drives it.
//
// The DLLs are loaded from System32 with radlib's win32.NewDLL. radlib
// sys/win32 has none of these functions, so they are declared here and
// stay unexported; they move to radlib's sys/com through a radlib PR
// when that package exists (section 14, decision 2).

import (
	"sync"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	uiaCoreDLL = win32.NewDLL("UIAutomationCore.dll")
	oleAutDLL  = win32.NewDLL("oleaut32.dll")

	procUiaReturnRawElementProvider   = uiaCoreDLL.Proc("UiaReturnRawElementProvider")
	procUiaHostProviderFromHwnd       = uiaCoreDLL.Proc("UiaHostProviderFromHwnd")
	procUiaRaiseAutomationEvent       = uiaCoreDLL.Proc("UiaRaiseAutomationEvent")
	procUiaRaiseStructureChangedEvent = uiaCoreDLL.Proc("UiaRaiseStructureChangedEvent")
	procUiaClientsAreListening        = uiaCoreDLL.Proc("UiaClientsAreListening")
	procUiaDisconnectProvider         = uiaCoreDLL.Proc("UiaDisconnectProvider") // Windows 8 and later
	procUiaRaisePropertyChangedEvent  = uiaCoreDLL.Proc("UiaRaiseAutomationPropertyChangedEvent")
	procUiaGetReservedNotSupported    = uiaCoreDLL.Proc("UiaGetReservedNotSupportedValue")
	procUiaGetReservedMixed           = uiaCoreDLL.Proc("UiaGetReservedMixedAttributeValue")
	procUiaRaiseNotificationEvent     = uiaCoreDLL.Proc("UiaRaiseNotificationEvent") // Windows 10 1709; optional
	procSysAllocStringLen             = oleAutDLL.Proc("SysAllocStringLen")
	procSysFreeString                 = oleAutDLL.Proc("SysFreeString")
	procSafeArrayCreateVector         = oleAutDLL.Proc("SafeArrayCreateVector")
	procSafeArrayPutElement           = oleAutDLL.Proc("SafeArrayPutElement")
	procSafeArrayDestroy              = oleAutDLL.Proc("SafeArrayDestroy")
	procVariantClear                  = oleAutDLL.Proc("VariantClear")
	requiredUIAProcs                  = []*win32.Proc{
		procUiaReturnRawElementProvider, procUiaHostProviderFromHwnd, procUiaRaiseAutomationEvent,
		procUiaRaiseStructureChangedEvent, procUiaClientsAreListening, procUiaDisconnectProvider,
		procSysAllocStringLen, procSysFreeString, procSafeArrayCreateVector,
		procSafeArrayPutElement, procSafeArrayDestroy, procVariantClear,
		procUiaRaisePropertyChangedEvent, procUiaGetReservedNotSupported, procUiaGetReservedMixed,
	}

	loadOnce sync.Once
	loadErr  error
)

// loadUIA loads UIAutomationCore.dll and oleaut32.dll and finds every
// function the provider calls; on success it makes the real system the
// one the provider calls out to. It runs once; later calls return the
// first result. A missing DLL or function is an error wrapping
// ErrUnsupported (section 3.3, Open). It must run before the hook is
// installed and before any object is handed to UIA, so every thread
// that can reach outside sees it set.
func loadUIA() error {
	loadOnce.Do(func() {
		if loadErr = findProcs(requiredUIAProcs); loadErr == nil {
			outside = winUIA{}
		}
	})
	return loadErr
}

// findProcs finds every proc in ps. The first that is missing, or whose
// DLL is, gives an error wrapping ErrUnsupported (uiaLoadError).
func findProcs(ps []*win32.Proc) error {
	for _, p := range ps {
		if err := p.Find(); err != nil {
			return uiaLoadError(err)
		}
	}
	return nil
}

// winUIA is uiaOS on Windows. Every pointer it passes in is borrowed by
// the callee for the length of the call (section 8.3). Go memory passed
// to a system function is converted to uintptr in the call expression
// itself, so it stays alive and in place until the call returns.
type winUIA struct{}

// hresultOf turns a function's return register into an HRESULT: only the low 32
// bits are defined on 64-bit Windows (section 10.2).
func hresultOf(r uintptr) hresult { return hresult(uint32(r)) }

func (winUIA) bstr(s string) uintptr {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		r, _, _ := procSysAllocStringLen.Call(0, 0)
		return r
	}
	r, _, _ := procSysAllocStringLen.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	return r
}

func (winUIA) freeBSTR(b uintptr) {
	if b != 0 {
		procSysFreeString.Call(b)
	}
}

// vector makes a one-dimensional SAFEARRAY of n elements of type vt
// with lower bound 0, and fills it with put, which is given the index
// of each element. On any failure the array is destroyed and 0 is
// returned.
func vector(vt uint16, n int, put func(sa uintptr, idx *int32) uintptr) uintptr {
	sa, _, _ := procSafeArrayCreateVector.Call(uintptr(vt), 0, uintptr(uint32(n)))
	if sa == 0 {
		return 0
	}
	for k := range n {
		idx := int32(k)
		if hresultOf(put(sa, &idx)) != sOK {
			procSafeArrayDestroy.Call(sa)
			return 0
		}
	}
	return sa
}

func (winUIA) int32Array(v []int32) uintptr {
	return vector(vtI4, len(v), func(sa uintptr, idx *int32) uintptr {
		r, _, _ := procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(idx)), uintptr(unsafe.Pointer(&v[*idx])))
		return r
	})
}

func (winUIA) float64Array(v []float64) uintptr {
	return vector(vtR8, len(v), func(sa uintptr, idx *int32) uintptr {
		r, _, _ := procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(idx)), uintptr(unsafe.Pointer(&v[*idx])))
		return r
	})
}

// unknownArray: for VT_UNKNOWN the element is the interface pointer
// itself, not a pointer to it, and SafeArrayPutElement takes its own
// reference on it (AddRef on our object, through its vtable).
func (winUIA) unknownArray(ps []uintptr) uintptr {
	return vector(vtUnknown, len(ps), func(sa uintptr, idx *int32) uintptr {
		r, _, _ := procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(idx)), ps[*idx])
		return r
	})
}

func (winUIA) destroyArray(sa uintptr) {
	if sa != 0 {
		procSafeArrayDestroy.Call(sa)
	}
}

func (winUIA) clearVariant(v *variant) {
	procVariantClear.Call(uintptr(unsafe.Pointer(v)))
}

func (winUIA) returnRawElementProvider(hwnd, wp, lp, p uintptr) uintptr {
	r, _, _ := procUiaReturnRawElementProvider.Call(hwnd, wp, lp, p)
	return r
}

func (winUIA) hostProviderFromHwnd(hwnd uintptr) (uintptr, hresult) {
	var p uintptr
	r, _, _ := procUiaHostProviderFromHwnd.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	if hresultOf(r) != sOK {
		return 0, hresultOf(r)
	}
	return p, sOK
}

func (winUIA) disconnectProvider(p uintptr) hresult {
	r, _, _ := procUiaDisconnectProvider.Call(p)
	return hresultOf(r)
}

func (winUIA) raiseAutomationEvent(p uintptr, id int32) hresult {
	r, _, _ := procUiaRaiseAutomationEvent.Call(p, uintptr(id))
	return hresultOf(r)
}

func (winUIA) raiseStructureChangedEvent(p uintptr, kind int32, rid []int32) hresult {
	if len(rid) == 0 {
		r, _, _ := procUiaRaiseStructureChangedEvent.Call(p, uintptr(kind), 0, 0)
		return hresultOf(r)
	}
	r, _, _ := procUiaRaiseStructureChangedEvent.Call(p, uintptr(kind), uintptr(unsafe.Pointer(&rid[0])), uintptr(len(rid)))
	return hresultOf(r)
}

func (winUIA) raisePropertyChangedEvent(p uintptr, id int32, old, new *variant) hresult {
	// A VARIANT is passed by value: on 386 as its four stack words, on
	// amd64 and arm64 (over 16 bytes) as a pointer to a copy the caller
	// owns (section 10.2).
	if ptrSize == 4 {
		o := (*[4]uintptr)(unsafe.Pointer(old))
		n := (*[4]uintptr)(unsafe.Pointer(new))
		r, _, _ := procUiaRaisePropertyChangedEvent.Call(p, uintptr(id), o[0], o[1], o[2], o[3], n[0], n[1], n[2], n[3])
		return hresultOf(r)
	}
	oc, nc := *old, *new
	r, _, _ := procUiaRaisePropertyChangedEvent.Call(p, uintptr(id), uintptr(unsafe.Pointer(&oc)), uintptr(unsafe.Pointer(&nc)))
	return hresultOf(r)
}

func (winUIA) raiseNotificationEvent(p uintptr, kind, processing int32, text, activity uintptr) hresult {
	if procUiaRaiseNotificationEvent.Find() != nil {
		return uiaENotSupported
	}
	r, _, _ := procUiaRaiseNotificationEvent.Call(p, uintptr(kind), uintptr(processing), text, activity)
	return hresultOf(r)
}

func (winUIA) clientsAreListening() bool {
	r, _, _ := procUiaClientsAreListening.Call()
	return uint32(r) != 0
}

func (winUIA) windowOrigin(hwnd uintptr) (x, y, scale float64) {
	pt := win32.ClientToScreen(win32.HWND(hwnd), win32.Point{})
	dpi := win32.GetDpiForWindow(win32.HWND(hwnd))
	if dpi == 0 {
		dpi = 96
	}
	return float64(pt.X), float64(pt.Y), float64(dpi) / 96
}

func (winUIA) notSupportedValue() uintptr {
	var p uintptr
	if r, _, _ := procUiaGetReservedNotSupported.Call(uintptr(unsafe.Pointer(&p))); hresultOf(r) != sOK {
		return 0
	}
	return p
}

func (winUIA) mixedValue() uintptr {
	var p uintptr
	if r, _, _ := procUiaGetReservedMixed.Call(uintptr(unsafe.Pointer(&p))); hresultOf(r) != sOK {
		return 0
	}
	return p
}

// clientsAreListening is UiaClientsAreListening: whether any UIA client
// in the system listens for events (section 7). False before loadUIA.
func clientsAreListening() bool {
	if loadUIA() != nil {
		return false
	}
	r, _, _ := procUiaClientsAreListening.Call()
	return uint32(r) != 0
}
