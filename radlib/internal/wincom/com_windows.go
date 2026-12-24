//go:build windows

package wincom

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/internal/threadexit"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	ole32                       = win32.NewDLL("ole32.dll")
	procCoCreateInstance        = ole32.Proc("CoCreateInstance")
	procCoInitializeEx          = ole32.Proc("CoInitializeEx")
	procCoUninitialize          = ole32.Proc("CoUninitialize")
	procCoTaskMemAlloc          = ole32.Proc("CoTaskMemAlloc")
	procCoTaskMemFree           = ole32.Proc("CoTaskMemFree")
	combase                     = win32.NewDLL("combase.dll")
	procRoInitialize            = combase.Proc("RoInitialize")
	procRoUninitialize          = combase.Proc("RoUninitialize")
	procRoGetActivationFactory  = combase.Proc("RoGetActivationFactory")
	procRoActivateInstance      = combase.Proc("RoActivateInstance")
	procWindowsCreateString     = combase.Proc("WindowsCreateString")
	procWindowsDeleteString     = combase.Proc("WindowsDeleteString")
	procWindowsGetStringRawBuff = combase.Proc("WindowsGetStringRawBuffer")
)

// HRESULTs.
const (
	sOK            win32.HRESULT = 0
	eNoInterface   win32.HRESULT = -0x7FFFBFFE // 0x80004002 E_NOINTERFACE
	ePointer       win32.HRESULT = -0x7FFFBFFD // 0x80004003 E_POINTER
	rpcEChangedMod win32.HRESULT = -0x7FFEFEFA // 0x80010106 RPC_E_CHANGED_MODE

	clsctxInprocServer = 0x1  // CLSCTX_INPROC_SERVER
	clsctxAll          = 0x17 // CLSCTX_ALL
)

// Well-known interface IDs.
var (
	IIDIUnknown     = MustGUID("{00000000-0000-0000-C000-000000000046}")
	IIDIAgileObject = MustGUID("{94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90}")
	IIDIInspectable = MustGUID("{AF86E2E0-B12D-4c6a-9C5A-D7AA65101E90}")
)

// IUnknown's vtable slots; an interface's own methods start at 3 (6 for
// an IInspectable).
const (
	SlotQueryInterface = 0
	SlotAddRef         = 1
	SlotRelease        = 2
	SlotFirstMethod    = 3
	SlotFirstInspect   = 6
)

// Call calls method slot of the COM or WinRT object obj and returns its
// HRESULT. Out-parameters are passed as uintptr(unsafe.Pointer(&x)) in
// the argument list itself: Call is marked uintptrescapes, so every such
// x is put on the heap (which the garbage collector does not move) and
// kept alive until Call returns. Converting a pointer earlier and passing
// the uintptr variable is not safe.
//
//go:uintptrescapes
func Call(obj uintptr, slot int, args ...uintptr) win32.HRESULT {
	vtbl := *win32.FromLParam[uintptr](obj)
	fn := *win32.FromLParam[uintptr](vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0)))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return win32.HRESULT(int32(uint32(r)))
}

// Release calls IUnknown::Release; a zero obj is ignored.
func Release(obj uintptr) {
	if obj != 0 {
		Call(obj, SlotRelease)
	}
}

// AddRef calls IUnknown::AddRef.
func AddRef(obj uintptr) { Call(obj, SlotAddRef) }

// QueryInterface asks obj for another of its interfaces; release the
// result.
func QueryInterface(obj uintptr, iid *GUID) (uintptr, error) {
	var out uintptr
	if hr := Call(obj, SlotQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); hr < 0 {
		return 0, hr
	}
	if out == 0 {
		return 0, eNoInterface
	}
	return out, nil
}

// CoCreateInstance creates a COM object (CLSCTX_ALL); release it.
func CoCreateInstance(clsid, iid *GUID) (uintptr, error) {
	return coCreateInstance(clsid, iid, clsctxAll)
}

// CoCreateInstanceInproc is CoCreateInstance for a class that must be a
// DLL loaded into this process (CLSCTX_INPROC_SERVER), never one served
// by another process.
func CoCreateInstanceInproc(clsid, iid *GUID) (uintptr, error) {
	return coCreateInstance(clsid, iid, clsctxInprocServer)
}

func coCreateInstance(clsid, iid *GUID, clsctx uintptr) (uintptr, error) {
	if err := procCoCreateInstance.Find(); err != nil {
		return 0, err
	}
	var out uintptr
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctx,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return 0, hr
	}
	if out == 0 {
		return 0, eNoInterface
	}
	return out, nil
}

// FindCoCreateInstance reports why CoCreateInstance cannot be called, or
// nil, for a caller that must know before it starts a thread.
func FindCoCreateInstance() error { return procCoCreateInstance.Find() }

// RoInitialize puts the calling OS thread, which the caller has locked,
// in the multithreaded apartment for WinRT, and returns RoInitialize's
// HRESULT; the error says that it cannot be called at all. Thread does
// this for a thread of its own; this is for code that runs on its
// caller's goroutine.
func RoInitialize() (win32.HRESULT, error) {
	if err := procRoInitialize.Find(); err != nil {
		return 0, err
	}
	r, _, _ := procRoInitialize.Call(1) // RO_INIT_MULTITHREADED
	return win32.HRESULT(int32(uint32(r))), nil
}

// ErrClosed is returned by Thread.Run after Close.
var ErrClosed = errors.New("wincom: thread closed")

// Thread is a goroutine locked to an OS thread that is in the
// multithreaded apartment (CoInitializeEx, or RoInitialize for WinRT).
// Run executes functions there, one at a time.
type Thread struct {
	work   chan func()
	closed chan struct{}
	exited chan struct{}
	once   sync.Once
}

// StartThread starts a thread; winrt initializes it with RoInitialize
// instead of CoInitializeEx.
func StartThread(winrt bool) (*Thread, error) {
	var err error
	// An OS thread that other code left in a single-threaded apartment
	// answers RPC_E_CHANGED_MODE. The goroutine then exits still locked,
	// which ends that thread, and the next try gets another.
	for try := 0; try < 3; try++ {
		t := &Thread{work: make(chan func()), closed: make(chan struct{}), exited: make(chan struct{})}
		started := make(chan error, 1)
		go t.loop(winrt, started)
		if err = <-started; err == nil {
			return t, nil
		}
		if !errors.Is(err, rpcEChangedMod) {
			break
		}
	}
	return nil, err
}

func (t *Thread) loop(winrt bool, started chan<- error) {
	runtime.LockOSThread()
	// No UnlockOSThread: the thread ends with the goroutine, so no other
	// goroutine runs on a thread whose apartment this one changed. Where a
	// thread may not end (package threadexit), it is used again once its
	// apartment is left, and kept idle if it was never ours to set up.
	entered := false
	defer func() {
		if entered {
			threadexit.Unlock()
		} else {
			threadexit.Park()
		}
	}()
	defer close(t.exited)
	var r uintptr
	var p *win32.Proc = procCoInitializeEx
	if winrt {
		p = procRoInitialize
	}
	if err := p.Find(); err != nil {
		started <- err
		return
	}
	if winrt {
		r, _, _ = procRoInitialize.Call(1) // RO_INIT_MULTITHREADED
	} else {
		r, _, _ = procCoInitializeEx.Call(0, win32.COINIT_MULTITHREADED)
	}
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		started <- fmt.Errorf("wincom: initializing COM: %w", hr)
		return
	}
	started <- nil
	entered = true
	defer func() {
		if winrt {
			procRoUninitialize.Call()
		} else {
			procCoUninitialize.Call()
		}
	}()
	for {
		select {
		case f := <-t.work:
			f()
		case <-t.closed:
			return
		}
	}
}

// Run executes f on the thread and returns its error, or ctx's error if
// ctx ends first (f may then still run later), or ErrClosed.
func (t *Thread) Run(ctx context.Context, f func() error) error {
	res := make(chan error, 1)
	select {
	case t.work <- func() { res <- f() }:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.closed:
		return ErrClosed
	}
	select {
	case err := <-res:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close ends the thread after the function it runs, if any, returns.
func (t *Thread) Close() {
	t.once.Do(func() { close(t.closed) })
	<-t.exited
}

// HString is a WinRT string. Free it.
type HString uintptr

// NewHString makes a WinRT string; s must not hold a NUL.
func NewHString(s string) (HString, error) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	if err := procWindowsCreateString.Find(); err != nil {
		return 0, err
	}
	var h uintptr
	r, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return 0, fmt.Errorf("wincom: WindowsCreateString: %w", hr)
	}
	return HString(h), nil
}

// String returns the string's text; the zero HString is "".
func (h HString) String() string {
	if h == 0 {
		return ""
	}
	var n uint32
	p, _, _ := procWindowsGetStringRawBuff.Call(uintptr(h), uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(win32.FromLParam[uint16](p), n))
}

// Free deletes the string; the zero HString is ignored.
func (h HString) Free() {
	if h != 0 {
		procWindowsDeleteString.Call(uintptr(h))
	}
}

// ActivationFactory returns the activation factory or statics interface
// iid of a WinRT class; release it.
func ActivationFactory(class string, iid *GUID) (uintptr, error) {
	h, err := NewHString(class)
	if err != nil {
		return 0, err
	}
	defer h.Free()
	var f uintptr
	r, _, _ := procRoGetActivationFactory.Call(uintptr(h), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return 0, fmt.Errorf("wincom: %s: %w", class, hr)
	}
	if f == 0 {
		return 0, fmt.Errorf("wincom: %s: no factory", class)
	}
	return f, nil
}

// ActivateInstance makes an instance of a WinRT class with its default
// constructor and returns its IInspectable; release it.
func ActivateInstance(class string) (uintptr, error) {
	h, err := NewHString(class)
	if err != nil {
		return 0, err
	}
	defer h.Free()
	var obj uintptr
	r, _, _ := procRoActivateInstance.Call(uintptr(h), uintptr(unsafe.Pointer(&obj)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return 0, fmt.Errorf("wincom: %s: %w", class, hr)
	}
	if obj == 0 {
		return 0, fmt.Errorf("wincom: %s: no instance", class)
	}
	return obj, nil
}
