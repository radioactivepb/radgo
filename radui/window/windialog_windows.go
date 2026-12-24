//go:build windows

package window

import (
	"sync"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// File dialogs on Windows.
//
// The common dialogs run a modal loop of their own until the user
// answers. ShowFileDialog only queues one; pump runs it (runDialog) with
// the app's wait outstanding, as it runs a drag, and a timer lets the
// app go on meanwhile: App.Post, frames and the other windows. The timer
// and the wake-ups go to the message window, which outlives the owner.
//
// The app may close the owner, or itself, while the dialog is up.
// Destroying the owner would destroy the dialog under its own loop, so
// the owner is hidden, the dialog is cancelled, and the native window
// goes when the dialog has returned (keepForDialog).

// winDialog is a file dialog that ShowFileDialog asked for.
type winDialog struct {
	w  *Window
	id int
	fd FileDialog

	owner  *winWindow
	cancel bool         // the owner closed: the dialog is to close
	keep   []*winWindow // closed windows to destroy when it has
}

var (
	user32dialog          = win32.NewDLL("user32.dll")
	procEnumThreadWindows = user32dialog.Proc("EnumThreadWindows")
)

const (
	idCancel = 2
	idNo     = 7
)

// runDialog runs the first dialog waiting, from pump, and queues its
// answer.
func (b *winBackend) runDialog() {
	d := b.dialogs[0]
	b.dialogs = b.dialogs[1:]
	d.owner = ownedWin(d.w)
	if d.owner == nil || d.owner.destroyed {
		b.app.push(FileDialogEvent{Window: d.w, ID: d.id, Filter: -1, Err: ErrDialogCancelled})
		return
	}
	b.oleEnter() // COM stays while the dialog uses it, though the app closes
	b.dialog = d
	b.modal++
	_ = win32.SetTimer(b.msgWin, modalTimer, uint32(max(d.owner.interval.Milliseconds(), 1)))
	ev := showFileDialog(d.w, d.owner.hwnd, d.id, d.fd)
	_ = win32.KillTimer(b.msgWin, modalTimer)
	b.modal--
	b.dialog = nil
	b.oleExit()
	for _, ww := range d.keep {
		ww.destroy()
	}
	if b.closed {
		win32.DestroyWindow(b.msgWin) // close left it for the timer
		return                        // the app's goroutine no longer waits: leave its queue alone
	}
	if d.cancel { // also when the user was quicker
		ev = FileDialogEvent{Window: d.w, ID: d.id, Filter: -1, Err: ErrDialogCancelled}
	} else if !d.owner.destroyed {
		// The dialog enabled its owner, but a modal window may have
		// opened or closed over it meanwhile.
		win32.EnableWindow(d.owner.hwnd, d.owner.own.modals == 0)
	}
	b.app.push(ev)
}

// dialogTick is the timer of the open dialog.
func (b *winBackend) dialogTick() {
	if d := b.dialog; d != nil && d.cancel {
		// Every time: the dialog may not have been up yet, or may show a
		// question of its own first.
		pressCancel(d.owner.hwnd)
	}
	b.modalTick()
}

// dialogHolds reports whether an open dialog has ww disabled.
func (b *winBackend) dialogHolds(ww *winWindow) bool { return b.dialog != nil && b.dialog.owner == ww }

// keepForDialog reports whether ww, which is closing, has to stay until
// the open dialog has returned: it is the dialog's owner, or above it.
// ww is then hidden and handles no more messages, and the dialog is
// cancelled.
func (b *winBackend) keepForDialog(ww *winWindow) bool {
	d := b.dialog
	if d == nil {
		return false
	}
	h := d.owner.hwnd
	for h != 0 && h != ww.hwnd {
		h = win32.GetWindow(h, win32.GW_OWNER)
	}
	if h == 0 {
		return false
	}
	d.cancel = true
	d.keep = append(d.keep, ww)
	ww.endSizeMove()
	hwndTable.Store(ww.hwnd, closedWindow{popup: ww.popup != nil})
	win32.ShowWindow(ww.hwnd, win32.SW_HIDE)
	pressCancel(d.owner.hwnd)
	return true
}

// closedWindow handles the messages of a window the app has closed and
// that waits for a dialog. Only UI Automation (globalProc) still hears
// of it.
type closedWindow struct{ popup bool }

func (closedWindow) handle(_ win32.HWND, msg uint32, _, _ uintptr) (uintptr, bool) {
	return 0, msg == win32.WM_CLOSE
}

// pressCancel presses Cancel in the dialogs that owner owns on this
// thread, and No in a question that has no Cancel (replace the file?).
func pressCancel(owner win32.HWND) {
	procEnumThreadWindows.Call(uintptr(win32.GetCurrentThreadId()), cancelProc(), uintptr(owner))
}

// cancelProc is the EnumThreadWindows callback of pressCancel; it is
// made once (callbacks are never freed).
var cancelProc = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd, owner uintptr) uintptr {
		h := win32.HWND(hwnd)
		if _, ours := hwndTable.Load(h); ours || !win32.IsWindowVisible(h) {
			return 1
		}
		for o := win32.GetWindow(h, win32.GW_OWNER); o != 0; o = win32.GetWindow(o, win32.GW_OWNER) {
			if o == win32.HWND(owner) {
				_ = win32.PostMessage(h, win32.WM_COMMAND, idCancel, 0)
				_ = win32.PostMessage(h, win32.WM_COMMAND, idNo, 0)
				break
			}
		}
		return 1
	})
})
