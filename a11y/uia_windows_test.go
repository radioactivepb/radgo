package a11y

import (
	"errors"
	"slices"
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

// TestUIAFindProcsMissing: a missing function or DLL gives an error that
// matches a11y.ErrUnsupported and errors.ErrUnsupported (review 5992,
// finding 1), as Open's errors do on Linux and macOS.
func TestUIAFindProcsMissing(t *testing.T) {
	for name, p := range map[string]*win32.Proc{
		"function": oleAutDLL.Proc("RaduiNoSuchFunction"),
		"DLL":      win32.NewDLL("radui-no-such-dll.dll").Proc("F"),
	} {
		err := findProcs([]*win32.Proc{procSysFreeString, p})
		if err == nil {
			t.Fatalf("missing %s: no error", name)
		}
		if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("missing %s: %v does not match a11y.ErrUnsupported and errors.ErrUnsupported", name, err)
		}
	}
	if err := findProcs([]*win32.Proc{procSysFreeString}); err != nil {
		t.Errorf("present function: %v", err)
	}
}

// TestUIAWindowsAlloc runs the real OLE Automation allocator and the
// UIA functions that need no window: loading, BSTR and SAFEARRAY round
// trips, VariantClear of our own object, and a VT_UNKNOWN array's
// references (section 11). Runs on any Windows, no RADUI_E2E needed.
func TestUIAWindowsAlloc(t *testing.T) {
	if err := loadUIA(); err != nil {
		t.Skipf("UI Automation not available: %v", err)
	}
	checkLive(t)
	for _, s := range []string{"", "abc", "a\x00b", "é😀z"} {
		b := newBSTR(s)
		if b == 0 {
			t.Fatalf("SysAllocStringLen(%q) failed", s)
		}
		if got, ok := bstrString(b, maxInUnits); !ok || got != s {
			t.Errorf("BSTR %q came back as %q %v", s, got, ok)
		}
		var v variant
		v.setPtr(vtBSTR, b)
		clearVariant(&v) // SysFreeString through VariantClear
		if v.vt != vtEmpty {
			t.Errorf("VariantClear left vt %d", v.vt)
		}
	}
	sa := newInt32Array([]int32{3, -2, 7})
	if sa == 0 {
		t.Fatal("SafeArrayCreateVector(VT_I4) failed")
	}
	h := *(*safeArray)(ptrAt(sa))
	if h.dims != 1 || h.elemSize != 4 || h.count != 3 || h.lbound != 0 {
		t.Errorf("VT_I4 array header %+v", h)
	} else if got := unsafe.Slice((*int32)(ptrAt(h.data)), 3); !slices.Equal(got, []int32{3, -2, 7}) {
		t.Errorf("VT_I4 array holds %v", got)
	}
	outside.destroyArray(sa)
	sa = newFloat64Array([]float64{0.375, -1})
	if sa == 0 {
		t.Fatal("SafeArrayCreateVector(VT_R8) failed")
	}
	outside.destroyArray(sa)

	// SafeArrayPutElement takes a reference on each VT_UNKNOWN element
	// (through our AddRef thunk) and SafeArrayDestroy drops it.
	root := newRoot(elemKey{hwnd: 1, id: 1, role: RoleWindow}, nil)
	el := newElement(elemKey{hwnd: 1, id: 2, role: RoleSlider}, root, nil)
	sa = newUnknownArray([]*comObject{el, root})
	if sa == 0 {
		t.Fatal("SafeArrayCreateVector(VT_UNKNOWN) failed")
	}
	if el.refs.Load() != 2 || root.refs.Load() != 3 {
		t.Errorf("after the array: element %d, root %d references; want 2 and 3", el.refs.Load(), root.refs.Load())
	}
	outside.destroyArray(sa)
	if el.refs.Load() != 1 || root.refs.Load() != 2 {
		t.Errorf("after SafeArrayDestroy: element %d, root %d references; want 1 and 2", el.refs.Load(), root.refs.Load())
	}
	var v variant
	v.setUnknown(el)
	el.release()
	clearVariant(&v) // releases the last reference, through our Release thunk
	root.release()
}
