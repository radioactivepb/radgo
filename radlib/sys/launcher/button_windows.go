//go:build windows

package launcher

import (
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Explorer makes a window's task bar button anew when a hidden window is
// shown again and when Explorer restarts, and tells the window with the
// TaskbarButtonCreated message. The window is the application's, so the
// Entry hears of it through two hooks on the window's thread, one for sent
// and one for posted messages. A hook, unlike a subclass, can be taken off
// again in any order.

var (
	user32                       = win32.NewDLL("user32.dll")
	procSetWindowsHookExW        = user32.Proc("SetWindowsHookExW")
	procCallNextHookEx           = user32.Proc("CallNextHookEx")
	procUnhookWindowsHookEx      = user32.Proc("UnhookWindowsHookEx")
	procGetWindowThreadProcessID = user32.Proc("GetWindowThreadProcessId")
)

const (
	whGetMessage  = 3
	whCallWndProc = 4
	pmRemove      = 1
)

// cwpStruct is CWPSTRUCT, what a WH_CALLWNDPROC hook is given.
type cwpStruct struct {
	lParam, wParam uintptr
	message        uint32
	hwnd           win32.HWND
}

// buttons are the windows watched, for the hooks, which are one pair of
// callbacks for the whole program: callbacks are never freed.
var buttons struct {
	sync.Mutex
	watched map[win32.HWND][]*buttonWatch
}

// buttonMessage is the number of TaskbarButtonCreated.
var buttonMessage atomic.Uint32

// buttonWatch is one Entry's watch on its window.
type buttonWatch struct {
	hwnd  win32.HWND
	wake  win32.Handle // set when made is
	made  atomic.Bool  // a new button was made
	hooks []uintptr
}

var buttonHooks = sync.OnceValue(func() [2]uintptr {
	return [2]uintptr{syscall.NewCallback(sentHook), syscall.NewCallback(postedHook)}
})

// hookPointer is the structure a hook's lParam points to.
func hookPointer(lp uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&lp)) }

func sentHook(code, wp, lp uintptr) uintptr {
	if int32(code) >= 0 {
		m := (*cwpStruct)(hookPointer(lp))
		buttonMade(m.hwnd, m.message)
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
	return r
}

func postedHook(code, wp, lp uintptr) uintptr {
	// A message only looked at (PM_NOREMOVE) comes again.
	if int32(code) >= 0 && wp == pmRemove {
		m := (*win32.Msg)(hookPointer(lp))
		buttonMade(m.Hwnd, m.Message)
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
	return r
}

// buttonMade runs on the watched window's thread, so it only leaves word.
func buttonMade(h win32.HWND, msg uint32) {
	if msg != buttonMessage.Load() {
		return
	}
	buttons.Lock()
	defer buttons.Unlock()
	for _, w := range buttons.watched[h] {
		w.made.Store(true)
		win32.SetEvent(w.wake)
	}
}

// watchButton sets wake and made whenever h gets a new task bar button. It
// returns nil when h can't be watched: no window of this program.
func watchButton(h win32.HWND, wake win32.Handle) *buttonWatch {
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessID.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
	if tid == 0 || pid != uint32(os.Getpid()) {
		return nil
	}
	msg, err := win32.RegisterWindowMessage("TaskbarButtonCreated")
	if err != nil {
		return nil
	}
	buttonMessage.Store(msg)
	// An elevated program still hears from a normal Explorer.
	_ = win32.ChangeWindowMessageFilterEx(h, msg, win32.MSGFLT_ALLOW)

	w := &buttonWatch{hwnd: h, wake: wake}
	buttons.Lock()
	if buttons.watched == nil {
		buttons.watched = map[win32.HWND][]*buttonWatch{}
	}
	buttons.watched[h] = append(buttons.watched[h], w)
	buttons.Unlock()
	callbacks := buttonHooks()
	for i, kind := range []uintptr{whCallWndProc, whGetMessage} {
		if hook, _, _ := procSetWindowsHookExW.Call(kind, callbacks[i], 0, tid); hook != 0 {
			w.hooks = append(w.hooks, hook)
		}
	}
	return w
}

// stop ends the watch; wake is not set again once it has returned.
func (w *buttonWatch) stop() {
	buttons.Lock()
	list := slices.DeleteFunc(buttons.watched[w.hwnd], func(o *buttonWatch) bool { return o == w })
	if len(list) == 0 {
		delete(buttons.watched, w.hwnd)
	} else {
		buttons.watched[w.hwnd] = list
	}
	buttons.Unlock()
	for _, hook := range w.hooks {
		procUnhookWindowsHookEx.Call(hook)
	}
}
