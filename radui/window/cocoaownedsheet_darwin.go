//go:build darwin

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Dialogs as sheets (Options.Sheet).
//
// Such a window is an owned modal window like any other, but in place
// of addChildWindow:ordered: it is put on its owner with
// beginSheet:completionHandler: and taken off with endSheet:. The
// completion handler is nil: AppKit does not call back into Go, and
// nothing needs telling, as radui ends every one of these itself.
// Modality stays the shared input filter (owned.go).
//
// The owner keeps a queue (sheetQueue): one sheet is up at a time, and
// the next goes up when that one is closed or hidden. None is put up by
// newWindow or Show themselves: pollSheets does it, at the next Poll,
// when the app has drawn the dialog's first frame. It also waits while
// the owner is not on the screen (minimized, the app hidden) or has a
// panel of macOS's own.
//
// The other sheets in the program are macOS's panels
// (cocoasheet_darwin.go), which the backend has to treat quite
// differently: they are not the app's windows. sheetIdentifier tells
// them apart.

// sheetIdentifier is the NSUserInterfaceItemIdentifier of a dialog
// shown as a sheet.
const sheetIdentifier = "radui.dialog-sheet"

// Waits for what AppKit does without an event to wake the loop.
const (
	sheetEndPoll  = 50 * time.Millisecond  // a sheet on its way out
	sheetWaitPoll = 200 * time.Millisecond // an owner that cannot take one yet
)

// sheetWanted reports whether o asks for a window that shows as a sheet.
func sheetWanted(o Options) bool {
	return o.Sheet && o.Modal && o.Owner != nil && !o.ToolWindow
}

// sheetSetup makes a new owned window one that shows as a sheet.
func (cw *cocoaWindow) sheetSetup() {
	cw.asSheet = true
	cw.win.Send("setIdentifier:", darwin.String(sheetIdentifier))
	// Else AppKit refuses terminate: while the sheet shows, which it does
	// not for a dialog window. The Dock's Quit and a log out come as
	// events (cocoaquit_darwin.go), but an app may call terminate: itself.
	cw.win.Send("setPreventsApplicationTerminationWhenModal:", false)
}

// ownDialogSheet reports whether the NSWindow win is one of these.
func ownDialogSheet(win darwin.ID) bool {
	return win != 0 && win.Send("identifier").GoString() == sheetIdentifier
}

// sheetReady reports whether a sheet can be put on cw now.
func (cw *cocoaWindow) sheetReady() bool {
	if cw.w.closed || !cw.win.SendBool("isVisible") || cw.win.SendBool("isMiniaturized") {
		return false
	}
	// Not while one of ours that radui has ended is on its way out: it may
	// be the very one to put up again, and a window must not begin as a
	// sheet twice.
	return cw.win.Send("attachedSheet") == 0
}

// presentSheets puts up the sheets whose turn has come.
func (b *cocoaBackend) presentSheets() {
	for _, cw := range b.windows {
		if !cw.sheets.waits() || !cw.sheetReady() {
			continue
		}
		s, ok := cw.sheets.next()
		if !ok {
			continue
		}
		cw.setEndingSheet(0) // it has gone, and s may be the same window
		cw.win.Send("beginSheet:completionHandler:", s.win, darwin.ID(0))
		// AppKit gives a sheet the keyboard when its window has it. It
		// may have none, as after the sheet before this one.
		if key := b.nsapp.Send("keyWindow"); (key == 0 || key == cw.win) &&
			b.nsapp.SendBool("isActive") && s.win.SendBool("isVisible") {
			s.win.Send("makeKeyWindow")
		}
	}
}

// sheetWait returns how long the loop may wait before the sheets need a
// look, or -1 for as long as it likes.
func (b *cocoaBackend) sheetWait() time.Duration {
	d := time.Duration(-1)
	for _, cw := range b.windows {
		if cw.endingSheet != 0 {
			d = sheetEndPoll
		}
		if cw.sheets.waits() {
			if cw.sheetReady() {
				return 0
			}
			if d < 0 {
				d = sheetWaitPoll
			}
		}
	}
	return d
}

// endDialogSheet takes cw off its owner, or out of the owner's queue.
// AppKit may run the sheet's closing animation inside endSheet:, or go on
// with it afterwards; radui counts on neither.
func (cw *cocoaWindow) endDialogSheet() {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	ow := cw.owner
	if ow.sheets.remove(cw) {
		ow.setEndingSheet(cw.win) // pollSheets gives the keyboard back
		ow.win.Send("endSheet:", cw.win)
	}
}

// setEndingSheet notes that the sheet win of cw is on its way out, or
// with 0 that none is. It keeps the window alive until then: radui
// releases one that closes at once, and its address could be that of
// the next dialog.
func (cw *cocoaWindow) setEndingSheet(win darwin.ID) {
	win.Retain()
	cw.endingSheet.Release()
	cw.endingSheet = win
}

// activateSheet is activate for a sheet, which must not be ordered to
// the front by itself: one that waits its turn would show as a window
// of its own. The window it all hangs on comes to the front, and the
// innermost sheet on that gets the keyboard.
func (cw *cocoaWindow) activateSheet() bool {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	top := cw
	for top.asSheet && top.owner != nil {
		top = top.owner
	}
	if top.win.SendBool("isMiniaturized") {
		top.win.Send("deminiaturize:", darwin.ID(0))
	}
	cw.b.nsapp.Send("activateIgnoringOtherApps:", true)
	top.win.Send("makeKeyAndOrderFront:", darwin.ID(0))
	front := top
	for front.sheets.up != nil {
		front = front.sheets.up
	}
	if front != top && front.win.SendBool("isVisible") {
		front.win.Send("makeKeyWindow")
	}
	cw.sync()
	return true
}

// resizeSheet sets a sheet's content size and keeps its top edge and
// its middle where AppKit hung it.
func (cw *cocoaWindow) resizeSheet(width, height int) {
	old := cw.win.SendRect("frame")
	cw.win.Send("setContentSize:", darwin.Size{W: float64(width), H: float64(height)})
	if cw.win.SendBool("isVisible") {
		fr := cw.win.SendRect("frame")
		cw.win.Send("setFrameTopLeftPoint:", darwin.Point{
			X: old.Origin.X + (old.Size.W-fr.Size.W)/2,
			Y: old.Origin.Y + old.Size.H,
		})
	}
	cw.sync()
}
