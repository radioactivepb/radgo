package widget

import (
	"errors"
	"math"
	"runtime"

	"git.radon.win/radon/radgo/radui/window"
)

// Dialogs of a program with no window of its own (NewDialogRoot,
// App.DialogRoot), such as a tray program.
//
// Their Root has a host that draws nothing and only knows the
// window.App. Each of its dialogs opens a dialog window (dialogwindow.go)
// with no owner, unless SetDialogOwner named a window of the program's
// own, whose Root then knows nothing of the dialog either: the window
// is found through the noWindowHost's Root first (rootSet.rootOf).
// A window with no owner is in no Owner chain that leads to a
// Root, so a loop asks its Roots without a window whose it is
// (rootSet.rootOf), and Step ignores the events of every other window.

// noWindowHost is the host of a Root that has no window.
type noWindowHost struct {
	sizingHost // draws nothing, 1 by 1
	app        *window.App
	owner      *window.Window // SetDialogOwner, or nil
}

// postLoop wakes the app's loop (loopHost).
func (h *noWindowHost) postLoop(ev window.Event) { h.app.Post(ev) }

// hostClosed is false: there is no window that could close (loopHost).
func (h *noWindowHost) hostClosed() bool { return false }

// Monitor is the primary monitor, which limits the size of a dialog
// (monitorHost).
func (h *noWindowHost) Monitor() (window.Monitor, bool) {
	ms, err := h.app.Monitors()
	if err != nil || len(ms) == 0 {
		return window.Monitor{}, false
	}
	return ms[0], true
}

// openDialog opens a dialog's window. It belongs to the SetDialogOwner
// window while that one shows. Else it is an ordinary window that the
// window system places, in the middle of the screen in most cases.
// Windows would put it where the next document window goes, near the
// top left corner, so there it is centered as message boxes are.
func (h *noWindowHost) openDialog(title string, width, height int) (dialogWinHost, error) {
	o := window.Options{Title: title, Width: width, Height: height}
	var w *window.Window
	var err error = window.ErrBadOwner
	if h.owner != nil && h.owner.Visible() {
		owned := o
		owned.Owner = h.owner // which places it too
		w, err = h.app.NewWindow(owned)
	}
	if errors.Is(err, window.ErrBadOwner) {
		if m, ok := h.Monitor(); ok && runtime.GOOS == "windows" {
			o = centered(o, m)
		}
		w, err = h.app.NewWindow(o)
	}
	if err != nil {
		return nil, err
	}
	w.Activate("") // the program is usually in the background
	return w, nil
}

// centered returns o with the position that centers its window in m's
// work area. The title bar's height is not known yet; 30 is close.
func centered(o window.Options, m window.Monitor) window.Options {
	r := m.WorkArea
	if r.Empty() {
		return o
	}
	o.Positioned = true
	o.ScreenX = int(math.Round(r.X + (r.W-float64(o.Width))/2))
	o.ScreenY = int(math.Round(r.Y + (r.H-float64(o.Height)-30)/2))
	return o
}

// windowless reports whether r is a Root without a window
// (NewDialogRoot).
func (r *Root) windowless() bool {
	_, ok := r.host.(*noWindowHost)
	return ok
}

// windowApp returns the window.App that r's host belongs to, or nil for
// an offscreen host.
func (r *Root) windowApp() *window.App {
	switch h := r.host.(type) {
	case *window.Window:
		return h.App()
	case *noWindowHost:
		return h.app
	}
	return nil
}

// SetDialogOwner says which window the dialogs of a Root without a
// window (NewDialogRoot, App.DialogRoot) belong to, for a program that
// has a window some of the time, such as a tray program's settings or
// main window. While w shows, each dialog window opened from then on is
// owned by it (window.Options.Owner): the desktop places the dialog
// over w and keeps it above (sway still raises a window that is
// clicked), and it hides and shows with w. It is not modal. When w is
// hidden or closed at the time a dialog opens, and after
// SetDialogOwner(nil), the dialog is an ordinary window, as without it.
// Dialogs that are already open stay as they are.
//
// A loop of your own must call Step(nil) of the Root of w before that of
// r, as Run does. Otherwise a dialog that opens together with w can be on
// screen first, and not every desktop then puts it above w.
//
// Closing w closes its dialogs, and then each one's OnCancel is posted,
// so Alert's onOK runs and Confirm's and Prompt's callbacks get false.
// A Root with a window ignores SetDialogOwner: its dialogs are its
// window's already.
//
// Experimental: new in 1.2.
func (r *Root) SetDialogOwner(w *window.Window) {
	if h, ok := r.host.(*noWindowHost); ok {
		h.owner = w
	}
}

// ownerClosed reports whether c, a dialog's Root among those of a Root
// without a window, lost its window because the window that owned it
// closed.
func (c *Root) ownerClosed() bool {
	w, ok := c.host.(*window.Window)
	return ok && w.Owner() != nil && w.Owner().Closed()
}

// cancelUnshown posts d's OnCancel when d's window could not open and
// there is no window to show it in instead. Posted, so that the caller
// of ShowDialog, Confirm or Prompt has returned when the callback runs.
func (r *Root) cancelUnshown(d *Dialog) {
	r.Post(func() {
		if d.Root() == nil { // not shown somewhere else meanwhile
			d.cancel()
		}
	})
}

// NewDialogRoot returns a Root that has no window, for a program that
// has none of its own, such as a tray program, and still needs to show
// a message or ask something. Its Alert, Confirm, Prompt, ShowDialog
// and ShowDialogWindow each open a dialog window of their own: an
// ordinary window with no owner, not modal and never a sheet, placed by
// the window system (centered on the primary monitor on Windows) and
// brought to the front (window.Window.Activate). With no owner, such a
// dialog can come up behind a window of the program's own: name that
// window with SetDialogOwner, or show the dialog from its Root.
// Several may be open at once. A dialog shown from one of these dialogs
// (through its own Root, d.Root()) belongs to its window, as usual.
//
// The Root must be driven like any other: by Run, RunWith or a loop of
// your own with Step and Deadline. A tray program has no window that
// keeps window.App.Running true, so it calls SetKeepRunning:
//
//	app := window.NewApp()
//	defer app.Close()
//	app.SetKeepRunning(true)
//	root := widget.NewDialogRoot(app, theme)
//	go func() { // later, from any goroutine
//		<-backupDone
//		root.Post(func() { root.Alert("Backup", "The backup finished.", nil) })
//	}()
//	return widget.Run(app, root)
//
// In a program run by RunApp, use App.DialogRoot instead.
//
// The desktop's light, dark and accent settings are followed as for
// NewRoot (FollowSystem), and are applied at the latest when the first
// dialog is shown. SetTheme, SetLocale, SetStrings, SetUIScale and
// SetDirection reach the open dialogs.
//
// When a dialog's window cannot open (no display, or NewWindow fails),
// there is no window to show it in: ShowDialog, Alert, Confirm and
// Prompt then post the dialog's OnCancel (Post), so Alert's onOK runs
// and Confirm's and Prompt's callbacks get false. It runs only while
// the loop still runs. ShowDialogWindow returns the error and calls
// nothing.
//
// Window returns nil. What needs a window, such as content set with
// SetContent, menus, toasts and tool windows, is never seen.
//
// app and theme must not be nil. Call it on the goroutine that made app.
func NewDialogRoot(app *window.App, theme *Theme) *Root {
	r := NewRoot(&noWindowHost{app: app}, theme)
	r.DialogWindows = true // also for a dialog shown from one of these
	r.newDialogHost, r.newToolHost = windowDialogs, windowTools
	r.canSheet = runtime.GOOS == "darwin"
	// The desktop's settings are applied by the next Frame or dialog
	// (syncFollow), not here, so that SetFollowSystem(false) right after
	// keeps theme as it is.
	r.following = false
	return r
}
