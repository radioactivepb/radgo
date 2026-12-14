//go:build windows

package trash

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

type guid struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

var (
	clsidFileOperation     = guid{0x3AD05575, 0x8857, 0x4850, [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidFileOperation       = guid{0x947AAB5F, 0x0A5C, 0x4C13, [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}
	iidShellItem           = guid{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	iidProgressSink        = guid{0x04B0F1A7, 0x9490, 0x44BC, [8]byte{0x96, 0xE1, 0x42, 0x96, 0xA3, 0x12, 0x52, 0xE2}}
	iidUnknown             = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	ole32                  = win32.NewDLL("ole32.dll")
	shell32                = win32.NewDLL("shell32.dll")
	procCoInitializeEx     = ole32.Proc("CoInitializeEx")
	procCoUninitialize     = ole32.Proc("CoUninitialize")
	procCoCreateInstance   = ole32.Proc("CoCreateInstance")
	procSHCreateItemParsed = shell32.Proc("SHCreateItemFromParsingName")
)

const (
	sOK          = 0
	eAbort       = 0x80004004
	eNoInterface = 0x80004002

	clsctxAll = 0x17

	fofAllowUndo         = 0x40
	fofNoUI              = 0x614 // FOF_SILENT | FOF_NOCONFIRMATION | FOF_NOERRORUI | FOF_NOCONFIRMMKDIR
	fofxRecycleOnDelete  = 0x00080000
	fofxAddUndoRecord    = 0x20000000
	tsfDeleteRecycleIfOK = 0x80 // TSF_DELETE_RECYCLE_IF_POSSIBLE

	// IUnknown and IFileOperation vtable slots.
	mRelease                 = 2
	mSetOperationFlags       = 5
	mDeleteItem              = 18
	mPerformOperations       = 21
	mGetAnyOperationsAborted = 22
)

// The progress sink is one static COM object. Calls are serialised by mu,
// and the shell calls the sink only inside PerformOperations, so its
// state belongs to the call in progress.
var (
	mu       sync.Mutex
	sinkOnce sync.Once
	sinkVtbl [19]uintptr
	sinkObj  struct{ vtbl *[19]uintptr }
	sinkSt   struct {
		refused bool    // a delete would not have gone to the Recycle Bin
		hr      uintptr // first failure reported by PostDeleteItem
	}
)

func initSink() {
	v := &sinkVtbl
	v[0] = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { // QueryInterface
		if ppv == 0 {
			return 0x80004003 // E_POINTER
		}
		g := *(*guid)(ptrFrom(riid))
		if g == iidUnknown || g == iidProgressSink {
			*(*uintptr)(ptrFrom(ppv)) = this
			return sOK
		}
		*(*uintptr)(ptrFrom(ppv)) = 0
		return eNoInterface
	})
	v[1] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })                      // AddRef: static object
	v[2] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })                      // Release
	v[3] = syscall.NewCallback(func(this uintptr) uintptr { return sOK })                    // StartOperations
	v[4] = syscall.NewCallback(func(this, hr uintptr) uintptr { return sOK })                // FinishOperations
	v[5] = syscall.NewCallback(func(this, a, b, c uintptr) uintptr { return sOK })           // PreRenameItem
	v[6] = syscall.NewCallback(func(this, a, b, c, d, e uintptr) uintptr { return sOK })     // PostRenameItem
	v[7] = syscall.NewCallback(func(this, a, b, c, d uintptr) uintptr { return sOK })        // PreMoveItem
	v[8] = syscall.NewCallback(func(this, a, b, c, d, e, f uintptr) uintptr { return sOK })  // PostMoveItem
	v[9] = syscall.NewCallback(func(this, a, b, c, d uintptr) uintptr { return sOK })        // PreCopyItem
	v[10] = syscall.NewCallback(func(this, a, b, c, d, e, f uintptr) uintptr { return sOK }) // PostCopyItem
	v[11] = syscall.NewCallback(func(this, flags, item uintptr) uintptr {                    // PreDeleteItem
		// Without this flag the shell would delete the item for good
		// (no Recycle Bin on the drive, or the item is too large for it).
		if uint32(flags)&tsfDeleteRecycleIfOK == 0 {
			sinkSt.refused = true
			return eAbort
		}
		return sOK
	})
	v[12] = syscall.NewCallback(func(this, flags, item, hr, created uintptr) uintptr { // PostDeleteItem
		if int32(hr) < 0 && sinkSt.hr == 0 {
			sinkSt.hr = hr
		}
		return sOK
	})
	v[13] = syscall.NewCallback(func(this, a, b, c uintptr) uintptr { return sOK })             // PreNewItem
	v[14] = syscall.NewCallback(func(this, a, b, c, d, e, f, g uintptr) uintptr { return sOK }) // PostNewItem
	v[15] = syscall.NewCallback(func(this, total, done uintptr) uintptr { return sOK })         // UpdateProgress
	v[16] = syscall.NewCallback(func(this uintptr) uintptr { return sOK })                      // ResetTimer
	v[17] = syscall.NewCallback(func(this uintptr) uintptr { return sOK })                      // PauseTimer
	v[18] = syscall.NewCallback(func(this uintptr) uintptr { return sOK })                      // ResumeTimer
	sinkObj.vtbl = &sinkVtbl
}

// ptrFrom turns an address returned by Windows into a pointer, reading it
// through memory so vet's unsafeptr check is satisfied (as sys/win32 does).
func ptrFrom(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }

// comCall calls method number m of the COM object obj.
//
//go:uintptrescapes
func comCall(obj uintptr, m int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(ptrFrom(obj))
	fn := *(*uintptr)(ptrFrom(vtbl + uintptr(m)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

// hrError turns a failed HRESULT into an error; HRESULT_FROM_WIN32 values
// become syscall.Errno, so errors.Is(err, fs.ErrNotExist) works.
func hrError(abs, what string, hr uintptr) error {
	h := uint32(hr)
	if h&0xFFFF0000 == 0x80070000 {
		return fmt.Errorf("trash: %s: %s: %w", abs, what, syscall.Errno(h&0xFFFF))
	}
	return fmt.Errorf("trash: %s: %s: HRESULT 0x%08X", abs, what, h)
}

func move(ctx context.Context, abs string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	path, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return fmt.Errorf("trash: %s: %w", abs, err)
	}
	for _, p := range []*win32.Proc{procCoInitializeEx, procCoCreateInstance, procSHCreateItemParsed} {
		if err := p.Find(); err != nil {
			return fmt.Errorf("trash: %w", err)
		}
	}
	sinkOnce.Do(initSink)
	mu.Lock()
	defer mu.Unlock()

	// COM on this thread, apartment threaded, balanced on success (S_OK,
	// or S_FALSE when already initialised); a thread already in the
	// multithreaded apartment (RPC_E_CHANGED_MODE) is used as it is.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, 0x2|0x4); int32(hr) >= 0 { // COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE
		defer procCoUninitialize.Call()
	}

	var op uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOperation)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidFileOperation)), uintptr(unsafe.Pointer(&op))); int32(hr) < 0 || op == 0 {
		return hrError(abs, "IFileOperation", hr)
	}
	defer comCall(op, mRelease)

	var item uintptr
	if hr, _, _ := procSHCreateItemParsed.Call(uintptr(unsafe.Pointer(path)), 0,
		uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == 0 {
		return hrError(abs, "SHCreateItemFromParsingName", hr)
	}
	runtime.KeepAlive(path)
	defer comCall(item, mRelease)

	flags := uintptr(fofAllowUndo | fofNoUI | fofxRecycleOnDelete | fofxAddUndoRecord)
	if hr := comCall(op, mSetOperationFlags, flags); int32(hr) < 0 {
		// Older shells reject the FOFX_ flags; FOF_ALLOWUNDO alone recycles.
		if hr := comCall(op, mSetOperationFlags, fofAllowUndo|fofNoUI); int32(hr) < 0 {
			return hrError(abs, "SetOperationFlags", hr)
		}
	}
	sinkSt.refused, sinkSt.hr = false, 0
	if hr := comCall(op, mDeleteItem, item, uintptr(unsafe.Pointer(&sinkObj))); int32(hr) < 0 {
		return hrError(abs, "DeleteItem", hr)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash: %s: %w", abs, err)
	}
	hr := comCall(op, mPerformOperations)
	if sinkSt.refused {
		return fmt.Errorf("trash: %s: %w", abs, ErrNoTrash)
	}
	if int32(hr) < 0 {
		return hrError(abs, "PerformOperations", hr)
	}
	if sinkSt.hr != 0 {
		return hrError(abs, "delete", sinkSt.hr)
	}
	var aborted int32
	if hr := comCall(op, mGetAnyOperationsAborted, uintptr(unsafe.Pointer(&aborted))); int32(hr) >= 0 && aborted != 0 {
		return fmt.Errorf("trash: %s: the shell stopped the operation", abs)
	}
	return nil
}
