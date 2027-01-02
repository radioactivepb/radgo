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

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	// CLSID_TaskbarList and IID_ITaskbarList3 (shobjidl_core.h).
	clsidTaskbarList  = win32.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11d0, Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3   = win32.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
	errNoTaskbarList3 = errors.New("launcher: ITaskbarList3 is not available")
)

const (
	// ITaskbarList, ITaskbarList2 and ITaskbarList3 vtable slots.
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
// ITaskbarList3; reqs carries calls to it, and wake (an auto-reset
// event) tells the thread to look at reqs. The thread waits with
// MsgWaitForMultipleObjectsEx and dispatches its window messages, as an
// STA thread must for COM's own hidden window.
type taskbar struct {
	hwnd win32.HWND
	reqs chan func()
	wake win32.Handle
	done chan struct{}
	list uintptr // ITaskbarList3*, used on the thread only
	// shown is the count and progress last shown, to send again to a
	// new button; redrawn, if set by a test, hears of each time. Both
	// are used on the thread only.
	shown   state
	redrawn func(error)
	button  *buttonWatch // nil for another program's window

	// flash runs FlashWindowEx on the caller's goroutine, never on the
	// COM thread (#571): see flasher.
	flash flasher
}

func newBackend(ctx context.Context, o *Options) (backend, error) {
	if o.Window == 0 {
		return nil, errors.New("launcher: Options.Window is 0; Windows needs the window's HWND")
	}
	if wincom.FindCoCreateInstance() != nil {
		return nil, ErrUnavailable
	}
	wake, err := win32.CreateEvent(false, false)
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	t := &taskbar{hwnd: win32.HWND(o.Window), reqs: make(chan func(), 1), wake: wake, done: make(chan struct{}), shown: initialState()}
	t.flash.fn = t.flashWindow
	started := make(chan error, 1)
	go t.loop(started)
	select {
	case err := <-started:
		if err != nil {
			<-t.done
			win32.CloseHandle(wake)
			return nil, err
		}
		return t, nil
	case <-ctx.Done():
		// The thread still starts; let it finish and go, showing
		// nothing and clearing nothing.
		go func() {
			if <-started == nil {
				t.stop()
				return
			}
			<-t.done
			win32.CloseHandle(wake)
		}()
		return nil, ctx.Err()
	}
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
	var err error
	t.list, err = newTaskbarList()
	if err != nil {
		started <- errors.Join(ErrUnavailable, err)
		return
	}
	defer func() { wincom.Release(t.list) }() // redraw replaces it
	if t.button = watchButton(t.hwnd, t.wake); t.button != nil {
		defer t.button.stop() // before wake is closed
	}
	started <- nil
	var m win32.Msg
	for {
		// MWMO_INPUTAVAILABLE: also wake for messages already in the
		// queue that an earlier PeekMessage saw but left.
		if _, err := win32.MsgWaitForMultipleObjectsEx([]win32.Handle{t.wake}, win32.INFINITE,
			win32.QS_ALLINPUT, win32.MWMO_INPUTAVAILABLE); err != nil {
			// Not expected; serve requests without pumping rather
			// than spin.
			for f := range t.reqs {
				f()
			}
			return
		}
		for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
			win32.TranslateMessage(&m)
			win32.DispatchMessage(&m)
		}
	drain:
		for {
			select {
			case f, ok := <-t.reqs:
				if !ok {
					return
				}
				f()
			default:
				break drain
			}
		}
		if t.button != nil && t.button.made.Swap(false) {
			t.redraw()
		}
	}
}

// newTaskbarList makes an ITaskbarList3 and initializes it, which ties it
// to the task bar there is now.
func newTaskbarList() (uintptr, error) {
	list, err := wincom.CoCreateInstanceInproc(&clsidTaskbarList, &iidTaskbarList3)
	if err != nil {
		return 0, errNoTaskbarList3
	}
	if hr := wincom.Call(list, mHrInit); hr.Failed() {
		wincom.Release(list)
		return 0, fmt.Errorf("launcher: ITaskbarList3.HrInit: %w", hr)
	}
	return list, nil
}

// redraw shows the count and the progress again, on a new task bar button.
func (t *taskbar) redraw() {
	// After a restart of Explorer the old object may speak to the task
	// bar that is gone.
	if list, err := newTaskbarList(); err == nil {
		wincom.Release(t.list)
		t.list = list
	}
	var errs []error
	if t.shown.count > 0 {
		errs = append(errs, t.overlay(t.shown.count))
	}
	if t.shown.progress >= 0 {
		errs = append(errs, t.progress(t.shown.progress))
	}
	if t.redrawn != nil {
		t.redrawn(errors.Join(errs...))
	}
}

// send hands f to the COM thread.
func (t *taskbar) send(f func()) {
	t.reqs <- f
	win32.SetEvent(t.wake)
}

// do runs f on the COM thread and returns its error.
func (t *taskbar) do(f func() error) error {
	ch := make(chan error, 1)
	t.send(func() { ch <- f() })
	return <-ch
}

// apply runs the COM calls on the COM thread and waits for them; the
// flash is only recorded here and done by flush, which Entry calls with
// its lock released.
//
// SetOverlayIcon and SetProgressState talk to Explorer's task bar, not
// to the window, so the caller may wait for them: no documentation says
// they send to the window (Microsoft documents none; Wine stubs them).
// FlashWindowEx does send to it (WM_NCACTIVATE: synchronously in
// ReactOS for a stop, as a notify message in Wine), so it never runs on
// the COM thread while the window's own thread waits there (#571).
func (t *taskbar) apply(st state, what field) error {
	if what&fieldUrgent != 0 {
		t.flash.request(st.urgent)
	}
	if what&(fieldCount|fieldProgress) == 0 {
		return nil
	}
	return t.do(func() error {
		var errs []error
		if what&fieldCount != 0 {
			err := t.overlay(st.count)
			if err == nil {
				t.shown.count = st.count
			}
			errs = append(errs, err)
		}
		if what&fieldProgress != 0 {
			err := t.progress(st.progress)
			if err == nil {
				t.shown.progress = st.progress
			}
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	})
}

func (t *taskbar) flush() { t.flash.flush() }

// flashWindow flashes the task bar button until the window comes to the
// foreground, or stops the flash.
func (t *taskbar) flashWindow(on bool) {
	flags := uint32(win32.FLASHW_STOP)
	if on {
		flags = win32.FLASHW_TRAY | win32.FLASHW_TIMERNOFG
	}
	win32.FlashWindowEx(t.hwnd, flags, 0, 0)
}

// overlay shows n on the task bar button as an overlay icon, or takes
// the overlay away for 0. The task bar keeps a copy of the icon.
func (t *taskbar) overlay(n int) error {
	if n <= 0 {
		return hrErr("SetOverlayIcon", wincom.Call(t.list, mSetOverlayIcon, uintptr(t.hwnd), 0, 0))
	}
	icon, err := winshell.CreateIcon(badgeImage(n, winshell.SmallIconSize()), winshell.SmallIconSize())
	if err != nil {
		return fmt.Errorf("launcher: overlay icon: %w", err)
	}
	defer win32.DestroyIcon(icon)
	desc, _ := syscall.UTF16PtrFromString(strconv.Itoa(n)) // read out by screen readers
	hr := wincom.Call(t.list, mSetOverlayIcon, uintptr(t.hwnd), uintptr(icon), uintptr(unsafe.Pointer(desc)))
	runtime.KeepAlive(desc)
	return hrErr("SetOverlayIcon", hr)
}

// progress shows a bar p full on the task bar button, or none for p < 0.
func (t *taskbar) progress(p float64) error {
	if p < 0 {
		return hrErr("SetProgressState", wincom.Call(t.list, mSetProgressState, uintptr(t.hwnd), tbpfNoProgress))
	}
	if hr := wincom.Call(t.list, mSetProgressState, uintptr(t.hwnd), tbpfNormal); hr.Failed() {
		return hrErr("SetProgressState", hr)
	}
	args := append([]uintptr{uintptr(t.hwnd)}, u64(uint64(p*progressScale))...)
	args = append(args, u64(progressScale)...)
	return hrErr("SetProgressValue", wincom.Call(t.list, mSetProgressValue, args...))
}

func hrErr(what string, hr win32.HRESULT) error {
	if hr.Failed() {
		return fmt.Errorf("launcher: ITaskbarList3.%s: %w", what, hr)
	}
	return nil
}

// close clears only the fields st set (the flash is stopped by the
// flush Entry.Close runs after this), so that closing an Entry that
// never asked for attention does not stop a flash that, say,
// Window.RequestAttention started on the same window.
func (t *taskbar) close(st state) error {
	var err error
	if what := st.set(); what != 0 {
		err = t.apply(initialState(), what)
	}
	t.stop()
	return err
}

// stop ends the COM thread and frees what it used.
func (t *taskbar) stop() {
	close(t.reqs)
	win32.SetEvent(t.wake)
	<-t.done
	win32.CloseHandle(t.wake)
}
