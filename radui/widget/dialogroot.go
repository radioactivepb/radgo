package widget

import (
	"math"
	"runtime"

	"git.radon.win/radon/radgo/radui/window"
)

// Dialogs of a program with no window of its own (NewDialogRoot,
// App.DialogRoot), such as a tray program.
//
// Their Root has a host that draws nothing and only knows the
// window.App. Each of its dialogs opens a dialog window (dialogwindow.go)
// with no owner. Such a window is in no Owner chain that leads to a
// Root, so a loop asks its Roots without a window whose it is
// (rootSet.rootOf), and Step ignores the events of every other window.

// noWindowHost is the host of a Root that has no window.
type noWindowHost struct {
	sizingHost // draws nothing, 1 by 1
	app        *window.App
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

// openDialog opens a dialog's window with no owner: an ordinary window
// that the window system places, in the middle of the screen in most
// cases. Windows would put it where the next document window goes, near
// the top left corner, so there it is centered as message boxes are.
func (h *noWindowHost) openDialog(title string, width, height int) (dialogWinHost, error) {
	o := window.Options{Title: title, Width: width, Height: height}
	if m, ok := h.Monitor(); ok && runtime.GOOS == "windows" {
		o = centered(o, m)
	}
	w, err := h.app.NewWindow(o)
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
// brought to the front (window.Window.Activate).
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
//
// Experimental: new in 0.6.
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
