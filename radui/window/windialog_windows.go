//go:build windows

package window

import (
	"sync"
	"syscall"
	"time"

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
	since  time.Time    // when it closed
	keep   []*winWindow // closed windows to destroy when it has
}

var (
	user32dialog          = win32.NewDLL("user32.dll")
	procEnumThreadWindows = user32dialog.Proc("EnumThreadWindows")
)

const (
	idOK     = 1
	idCancel = 2
	idNo     = 7

	tdmClickButton = 0x0400 + 102 // TDM_CLICK_BUTTON

	// okAfter is how long a question may stay up, once the dialog is to
	// close, before OK is pressed in it too.
	okAfter = 500 * time.Millisecond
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
	_ = win32.SetTimer(b.msgWin, modalTimer, uint32(max(d.owner.pace.interval.Milliseconds(), 1)))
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
		pressCancel(d.owner.hwnd, time.Since(d.since) > okAfter)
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
	if !d.cancel {
		d.cancel, d.since = true, time.Now()
	}
	d.keep = append(d.keep, ww)
	ww.endSizeMove()
	hwndTable.Store(ww.hwnd, closedWindow{popup: ww.popup != nil})
	win32.ShowWindow(ww.hwnd, win32.SW_HIDE)
	pressCancel(d.owner.hwnd, false)
	return true
}

// closedWindow handles the messages of a window the app has closed and
// that waits for a dialog. Only UI Automation (globalProc) still hears
// of it.
type closedWindow struct{ popup bool }

func (closedWindow) handle(_ win32.HWND, msg uint32, _, _ uintptr) (uintptr, bool) {
	return 0, msg == win32.WM_CLOSE
}

// pressCancel closes the dialogs that owner owns on this thread: the file
// dialog, or the question it shows, such as whether to replace the file.
// While a question is up the dialog under it is disabled, and waits. ok
// says to press OK in a question too, for one that has nothing else.
func pressCancel(owner win32.HWND, ok bool) {
	for _, h := range ownedDialogs(win32.GetCurrentThreadId(), owner) {
		if !win32.IsWindowEnabled(h) {
			continue
		}
		answers := []uintptr{idCancel, idNo}
		question := win32.GetWindow(h, win32.GW_OWNER) != owner
		if question && ok {
			answers = append(answers, idOK)
		}
		for _, id := range answers {
			_ = win32.PostMessage(h, win32.WM_COMMAND, id, 0)
			if question {
				// Since Vista the questions are task dialogs, which take no
				// WM_COMMAND. The number means something else to the file
				// dialog itself (CDM_GETFOLDERPATH), so never there.
				_ = win32.PostMessage(h, tdmClickButton, id, 0)
			}
		}
	}
}

// ownedDialogs returns the visible windows of thread that owner owns,
// directly or not, and that are not this package's.
func ownedDialogs(thread uint32, owner win32.HWND) []win32.HWND {
	enumDialogs.Lock()
	defer enumDialogs.Unlock()
	enumDialogs.found = nil
	procEnumThreadWindows.Call(uintptr(thread), enumDialogsProc(), uintptr(owner))
	return enumDialogs.found
}

// enumDialogs is what the callback of ownedDialogs has found.
var enumDialogs struct {
	sync.Mutex
	found []win32.HWND
}

// enumDialogsProc is the EnumThreadWindows callback of ownedDialogs; it is
// made once (callbacks are never freed).
var enumDialogsProc = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd, owner uintptr) uintptr {
		h := win32.HWND(hwnd)
		if _, ours := hwndTable.Load(h); ours || !win32.IsWindowVisible(h) {
			return 1
		}
		for o := win32.GetWindow(h, win32.GW_OWNER); o != 0; o = win32.GetWindow(o, win32.GW_OWNER) {
			if o == win32.HWND(owner) {
				enumDialogs.found = append(enumDialogs.found, h)
				break
			}
		}
		return 1
	})
})
