//go:build windows

package launcher

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/internal/winshell"
	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

var (
	// CLSID_TaskbarList and IID_ITaskbarList3 (shobjidl_core.h).
	clsidTaskbarList  = win32.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11d0, Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3   = win32.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
	ole32             = win32.NewDLL("ole32.dll")
	procCoCreateInst  = ole32.Proc("CoCreateInstance")
	errNoTaskbarList3 = errors.New("launcher: ITaskbarList3 is not available")
)

const (
	clsctxInprocServer = 0x1

	// IUnknown, ITaskbarList, ITaskbarList2 and ITaskbarList3 vtable
	// slots.
	mRelease          = 2
	mHrInit           = 3
	mSetProgressValue = 9
	mSetProgressState = 10
	mSetOverlayIcon   = 18

	// TBPFLAG values.
	tbpfNoProgress = 0x0
	tbpfNormal     = 0x2

	// progressScale is the total SetProgressValue is given.
	progressScale = 10000
)

// taskbar shows the state on a window's task bar button. COM calls run
// on a thread of its own, in a single-threaded apartment that owns the
// ITaskbarList3; reqs carries calls to it.
type taskbar struct {
	hwnd win32.HWND
	reqs chan func()
	done chan struct{}
	list uintptr // ITaskbarList3*, used on the thread only
}

func newBackend(ctx context.Context, o *Options) (backend, error) {
	if o.Window == 0 {
		return nil, errors.New("launcher: Options.Window is 0; Windows needs the window's HWND")
	}
	if procCoCreateInst.Find() != nil {
		return nil, ErrUnavailable
	}
	t := &taskbar{hwnd: win32.HWND(o.Window), reqs: make(chan func()), done: make(chan struct{})}
	started := make(chan error, 1)
	go t.loop(started)
	select {
	case err := <-started:
		if err != nil {
			return nil, err
		}
		return t, nil
	case <-ctx.Done():
		// The thread still starts; let it finish and go.
		go func() {
			if <-started == nil {
				t.close()
			}
		}()
		return nil, ctx.Err()
	}
}

// ptrFrom turns an address Windows gave into a pointer, through memory
// so vet's unsafeptr check is satisfied (as sys/win32 does).
func ptrFrom(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }

// comCall calls method number m of the COM object obj and returns its
// HRESULT.
//
//go:uintptrescapes
func comCall(obj uintptr, m int, args ...uintptr) win32.HRESULT {
	vtbl := *(*uintptr)(ptrFrom(obj))
	fn := *(*uintptr)(ptrFrom(vtbl + uintptr(m)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return win32.HRESULT(int32(uint32(r)))
}

// u64 passes a ULONGLONG argument: one register on 64-bit Windows, two
// stack slots (low word first) on 32-bit.
func u64(v uint64) []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		return []uintptr{uintptr(v)}
	}
	return []uintptr{uintptr(uint32(v)), uintptr(v >> 32)}
}

func (t *taskbar) loop(started chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	if err := win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED | win32.COINIT_DISABLE_OLE1DDE); err == nil {
		defer win32.CoUninitialize()
	}
	hr, _, _ := procCoCreateInst.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&t.list)))
	if win32.HRESULT(int32(uint32(hr))).Failed() || t.list == 0 {
		started <- errors.Join(ErrUnavailable, errNoTaskbarList3)
		return
	}
	defer comCall(t.list, mRelease)
	if hr := comCall(t.list, mHrInit); hr.Failed() {
		started <- errors.Join(ErrUnavailable, fmt.Errorf("launcher: ITaskbarList3.HrInit: %w", hr))
		return
	}
	started <- nil
	for f := range t.reqs {
		f()
	}
}

// do runs f on the COM thread and returns its error.
func (t *taskbar) do(f func() error) error {
	ch := make(chan error, 1)
	t.reqs <- func() { ch <- f() }
	return <-ch
}

func (t *taskbar) apply(st state, what field) error {
	return t.do(func() error {
		var errs []error
		if what&fieldCount != 0 {
			errs = append(errs, t.overlay(st.count))
		}
		if what&fieldProgress != 0 {
			errs = append(errs, t.progress(st.progress))
		}
		if what&fieldUrgent != 0 {
			flags := uint32(win32.FLASHW_STOP)
			if st.urgent {
				flags = win32.FLASHW_TRAY | win32.FLASHW_TIMERNOFG
			}
			win32.FlashWindowEx(t.hwnd, flags, 0, 0)
		}
		return errors.Join(errs...)
	})
}

// overlay shows n on the task bar button as an overlay icon, or takes
// the overlay away for 0. The task bar keeps a copy of the icon.
func (t *taskbar) overlay(n int) error {
	if n <= 0 {
		return hrErr("SetOverlayIcon", comCall(t.list, mSetOverlayIcon, uintptr(t.hwnd), 0, 0))
	}
	icon, err := winshell.CreateIcon(badgeImage(n, winshell.SmallIconSize()), winshell.SmallIconSize())
	if err != nil {
		return fmt.Errorf("launcher: overlay icon: %w", err)
	}
	defer win32.DestroyIcon(icon)
	desc, _ := syscall.UTF16PtrFromString(strconv.Itoa(n)) // read out by screen readers
	hr := comCall(t.list, mSetOverlayIcon, uintptr(t.hwnd), uintptr(icon), uintptr(unsafe.Pointer(desc)))
	runtime.KeepAlive(desc)
	return hrErr("SetOverlayIcon", hr)
}

// progress shows a bar p full on the task bar button, or none for p < 0.
func (t *taskbar) progress(p float64) error {
	if p < 0 {
		return hrErr("SetProgressState", comCall(t.list, mSetProgressState, uintptr(t.hwnd), tbpfNoProgress))
	}
	if hr := comCall(t.list, mSetProgressState, uintptr(t.hwnd), tbpfNormal); hr.Failed() {
		return hrErr("SetProgressState", hr)
	}
	args := append([]uintptr{uintptr(t.hwnd)}, u64(uint64(p*progressScale))...)
	args = append(args, u64(progressScale)...)
	return hrErr("SetProgressValue", comCall(t.list, mSetProgressValue, args...))
}

func hrErr(what string, hr win32.HRESULT) error {
	if hr.Failed() {
		return fmt.Errorf("launcher: ITaskbarList3.%s: %w", what, hr)
	}
	return nil
}

func (t *taskbar) close() error {
	err := t.apply(initialState(), fieldAll)
	close(t.reqs)
	<-t.done
	return err
}
