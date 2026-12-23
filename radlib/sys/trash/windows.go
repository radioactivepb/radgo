//go:build windows

package trash

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	clsidFileOperation     = wincom.MustGUID("{3AD05575-8857-4850-9277-11B85BDB8E09}")
	iidFileOperation       = wincom.MustGUID("{947AAB5F-0A5C-4C13-B4D6-4BF7836FC9F8}")
	iidShellItem           = wincom.MustGUID("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
	iidProgressSink        = wincom.MustGUID("{04B0F1A7-9490-44BC-96E1-4296A31252E2}")
	shell32                = win32.NewDLL("shell32.dll")
	procSHCreateItemParsed = shell32.Proc("SHCreateItemFromParsingName")
)

const (
	sOK    = 0
	eAbort = 0x80004004

	fofAllowUndo         = 0x40
	fofNoUI              = 0x614 // FOF_SILENT | FOF_NOCONFIRMATION | FOF_NOERRORUI | FOF_NOCONFIRMMKDIR
	fofxRecycleOnDelete  = 0x00080000
	fofxAddUndoRecord    = 0x20000000
	tsfDeleteRecycleIfOK = 0x80 // TSF_DELETE_RECYCLE_IF_POSSIBLE

	// IFileOperation vtable slots.
	mSetOperationFlags       = 5
	mDeleteItem              = 18
	mPerformOperations       = 21
	mGetAnyOperationsAborted = 22
)

// Calls are serialised by mu.
var mu sync.Mutex

// sinkState is what the progress sink of one move reports. The shell
// calls the sink only inside PerformOperations, on the calling thread.
type sinkState struct {
	refused bool          // a delete would not have gone to the Recycle Bin
	hr      win32.HRESULT // first failure reported by PostDeleteItem
}

// progressSink is the IFileOperationProgressSink each move makes; Methods
// is in vtable order. It is not agile: the shell must call it in this
// single-threaded apartment.
var progressSink = &wincom.Interface{
	IID:      iidProgressSink,
	NotAgile: true,
	Methods: []any{
		func(this uintptr) uintptr { return sOK },                   // StartOperations
		func(this, hr uintptr) uintptr { return sOK },               // FinishOperations
		func(this, a, b, c uintptr) uintptr { return sOK },          // PreRenameItem
		func(this, a, b, c, d, e uintptr) uintptr { return sOK },    // PostRenameItem
		func(this, a, b, c, d uintptr) uintptr { return sOK },       // PreMoveItem
		func(this, a, b, c, d, e, f uintptr) uintptr { return sOK }, // PostMoveItem
		func(this, a, b, c, d uintptr) uintptr { return sOK },       // PreCopyItem
		func(this, a, b, c, d, e, f uintptr) uintptr { return sOK }, // PostCopyItem
		func(this, flags, item uintptr) uintptr { // PreDeleteItem
			// Without this flag the shell would delete the item for good
			// (no Recycle Bin on the drive, or the item is too large for it).
			st, _ := wincom.ObjectState(this).(*sinkState)
			if st == nil {
				return eAbort // never delete what cannot be reported
			}
			if uint32(flags)&tsfDeleteRecycleIfOK == 0 {
				st.refused = true
				return eAbort
			}
			return sOK
		},
		func(this, flags, item, hr, created uintptr) uintptr { // PostDeleteItem
			if st, _ := wincom.ObjectState(this).(*sinkState); st != nil && int32(hr) < 0 && st.hr == 0 {
				st.hr = win32.HRESULT(int32(hr))
			}
			return sOK
		},
		func(this, a, b, c uintptr) uintptr { return sOK },             // PreNewItem
		func(this, a, b, c, d, e, f, g uintptr) uintptr { return sOK }, // PostNewItem
		func(this, total, done uintptr) uintptr { return sOK },         // UpdateProgress
		func(this uintptr) uintptr { return sOK },                      // ResetTimer
		func(this uintptr) uintptr { return sOK },                      // PauseTimer
		func(this uintptr) uintptr { return sOK },                      // ResumeTimer
	},
}

// hrError turns a failed HRESULT into an error; HRESULT_FROM_WIN32 values
// become syscall.Errno, so errors.Is(err, fs.ErrNotExist) works.
func hrError(abs, what string, hr win32.HRESULT) error {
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
	for _, find := range []func() error{wincom.FindCoCreateInstance, procSHCreateItemParsed.Find} {
		if err := find(); err != nil {
			return fmt.Errorf("trash: %w", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()

	// COM on this thread, apartment threaded, balanced on success (S_OK,
	// or S_FALSE when already initialised); a thread already in the
	// multithreaded apartment (RPC_E_CHANGED_MODE) is used as it is.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED|win32.COINIT_DISABLE_OLE1DDE) == nil {
		defer win32.CoUninitialize()
	}

	// Made before the operation, so that the release here comes after the
	// operation's own.
	var st sinkState
	sink, err := wincom.NewObject(progressSink, &st)
	if err != nil {
		return fmt.Errorf("trash: %s: %w", abs, err)
	}
	defer wincom.Release(sink)

	op, err := wincom.CoCreateInstance(&clsidFileOperation, &iidFileOperation)
	if err != nil {
		var hr win32.HRESULT
		errors.As(err, &hr)
		return hrError(abs, "IFileOperation", hr)
	}
	defer wincom.Release(op)

	var item uintptr
	if hr, _, _ := procSHCreateItemParsed.Call(uintptr(unsafe.Pointer(path)), 0,
		uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == 0 {
		return hrError(abs, "SHCreateItemFromParsingName", win32.HRESULT(int32(hr)))
	}
	runtime.KeepAlive(path)
	defer wincom.Release(item)

	flags := uintptr(fofAllowUndo | fofNoUI | fofxRecycleOnDelete | fofxAddUndoRecord)
	if hr := wincom.Call(op, mSetOperationFlags, flags); hr < 0 {
		// Older shells reject the FOFX_ flags; FOF_ALLOWUNDO alone recycles.
		if hr := wincom.Call(op, mSetOperationFlags, fofAllowUndo|fofNoUI); hr < 0 {
			return hrError(abs, "SetOperationFlags", hr)
		}
	}
	if hr := wincom.Call(op, mDeleteItem, item, sink); hr < 0 {
		return hrError(abs, "DeleteItem", hr)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash: %s: %w", abs, err)
	}
	hr := wincom.Call(op, mPerformOperations)
	if st.refused {
		return fmt.Errorf("trash: %s: %w", abs, ErrNoTrash)
	}
	if hr < 0 {
		return hrError(abs, "PerformOperations", hr)
	}
	if st.hr != 0 {
		return hrError(abs, "delete", st.hr)
	}
	var aborted int32
	if hr := wincom.Call(op, mGetAnyOperationsAborted, uintptr(unsafe.Pointer(&aborted))); hr >= 0 && aborted != 0 {
		return fmt.Errorf("trash: %s: the shell stopped the operation", abs)
	}
	return nil
}
