//go:build windows

package wincom

import (
	"context"
	"errors"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// testItf has one method after IUnknown's: Add(this, n, out *uintptr).
var testItf = &Interface{
	IID: MustGUID("{6b9c2d0e-3f4a-4e1b-9a7c-2d5e8f1a0b3c}"),
	Methods: []any{
		func(this, n, out uintptr) uintptr {
			base, _ := ObjectState(this).(uintptr)
			*win32.FromLParam[uintptr](out) = base + n
			return 0
		},
	},
}

// TestObjectThroughCOM calls a Go object through its vtable as Windows
// would: QueryInterface, a method, AddRef and Release.
func TestObjectThroughCOM(t *testing.T) {
	before := objects.len()
	obj, err := NewObject(testItf, uintptr(40))
	if err != nil {
		t.Fatal(err)
	}
	var got uintptr
	if hr := Call(obj, SlotFirstMethod, 2, uintptr(unsafe.Pointer(&got))); hr != 0 || got != 42 {
		t.Fatalf("Add = %d, %v", got, hr)
	}
	for _, iid := range []GUID{IIDIUnknown, IIDIAgileObject, testItf.IID} {
		p, err := QueryInterface(obj, &iid)
		if err != nil || p != obj {
			t.Errorf("QueryInterface(%s) = %#x, %v", FormatGUID(iid), p, err)
			continue
		}
		Release(p)
	}
	if _, err := QueryInterface(obj, &IIDIInspectable); !errors.Is(err, eNoInterface) {
		t.Errorf("QueryInterface(IInspectable) = %v, want E_NOINTERFACE", err)
	}
	AddRef(obj)
	if n := Call(obj, SlotRelease); n != 1 {
		t.Errorf("Release returned %d, want 1", n)
	}
	Release(obj)
	if ObjectState(obj) != nil || objects.len() != before {
		t.Error("object still alive after its last Release")
	}
}

// TestObjectNotAgile: an Interface that is NotAgile answers for itself
// and IUnknown, not IAgileObject.
func TestObjectNotAgile(t *testing.T) {
	itf := &Interface{IID: testItf.IID, NotAgile: true}
	obj, err := NewObject(itf, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer Release(obj)
	for _, iid := range []GUID{IIDIUnknown, itf.IID} {
		p, err := QueryInterface(obj, &iid)
		if err != nil || p != obj {
			t.Errorf("QueryInterface(%s) = %#x, %v", FormatGUID(iid), p, err)
			continue
		}
		Release(p)
	}
	if _, err := QueryInterface(obj, &IIDIAgileObject); !errors.Is(err, eNoInterface) {
		t.Errorf("QueryInterface(IAgileObject) = %v, want E_NOINTERFACE", err)
	}
}

func TestThread(t *testing.T) {
	for _, winrt := range []bool{false, true} {
		th, err := StartThread(winrt)
		if err != nil {
			t.Fatal(err)
		}
		ran := false
		if err := th.Run(context.Background(), func() error { ran = true; return nil }); err != nil || !ran {
			t.Errorf("Run = %v, ran %v", err, ran)
		}
		want := errors.New("x")
		if err := th.Run(context.Background(), func() error { return want }); err != want {
			t.Errorf("Run error = %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		err = th.Run(ctx, func() error { time.Sleep(50 * time.Millisecond); return nil })
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Run past its deadline = %v", err)
		}
		th.Close()
		th.Close()
		if err := th.Run(context.Background(), func() error { return nil }); err != ErrClosed {
			t.Errorf("Run after Close = %v", err)
		}
	}
}

func TestHString(t *testing.T) {
	for _, s := range []string{"", "Windows.UI.Notifications.ToastNotificationManager", "ünï 😀"} {
		h, err := NewHString(s)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.String(); got != s {
			t.Errorf("HString(%q) reads %q", s, got)
		}
		h.Free()
	}
	if _, err := NewHString("a\x00b"); err == nil {
		t.Error("a NUL was accepted")
	}
}

func TestActivationFactoryMissing(t *testing.T) {
	th, err := StartThread(true)
	if err != nil {
		t.Fatal(err)
	}
	defer th.Close()
	th.Run(context.Background(), func() error {
		if _, err := ActivationFactory("Radlib.No.Such.Class", &IIDIInspectable); err == nil {
			t.Error("a missing class has a factory")
		}
		return nil
	})
}
