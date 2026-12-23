//go:build darwin

package window

import (
	"strings"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Native sheets: panels of AppKit's own that hang on a window's title
// bar, such as the print panel widget/print opens. The loop goes on
// while one is open, so unlike a file dialog (runModal) the app keeps
// painting, and the backend has to keep the window behind it quiet and
// pass the panel its keys. It finds sheets by asking AppKit, whoever
// opened them.

// pollSheets notes which windows have a sheet, for App.admitted, and
// whether one has the keyboard, for the menus. It is part of pollState.
func (b *cocoaBackend) pollSheets() {
	any := false
	for _, cw := range b.windows {
		sheet := cw.win.Send("attachedSheet") != 0
		cw.w.sheet = sheet
		if sheet && cw.inContent && len(cw.held) == 0 {
			cw.leave() // the pointer is the sheet's now, its shape too
		}
		any = any || cw.w.sheet
	}
	// A sheet can have one of its own (Save as PDF), so ask the key
	// window what it is.
	b.menus.setSheet(any && b.nsapp.Send("keyWindow").Send("sheetParent") != 0)
}

// nativeKeys gives a key event for a window that is not the app's, such
// as a sheet, to AppKit, and reports whether it was one. Its key
// equivalents (Return, Escape) work as in any Mac app, and so do Command-Q
// and, in its text fields, the editing shortcuts.
func (b *cocoaBackend) nativeKeys(ev darwin.ID, typ uint64) bool {
	switch typ {
	case evKeyDown, evKeyUp, evFlagsChanged:
	default:
		return false
	}
	win := ev.Send("window")
	if win == 0 || b.windowFor(win) != nil || win != b.nsapp.Send("keyWindow") {
		return false
	}
	if typ == evKeyUp {
		b.sheetKey = 0
	}
	if typ == evKeyDown {
		b.sheetKey = uint16(ev.SendUint("keyCode")) + 1
		flags := ev.SendUint("modifierFlags")
		plain := ev.Send("charactersIgnoringModifiers").GoString()
		if quitChord(ev.Send("characters").GoString(), plain, flags) {
			// The app may have its own item for it, whose key goes to
			// the window behind the sheet (#111).
			if !ev.SendBool("isARepeat") {
				b.menus.quit()
			}
			return true
		}
		if sel := editAction(plain, flags); sel != "" &&
			b.nsapp.SendBool("sendAction:to:from:", darwin.Sel(sel), darwin.ID(0), darwin.ID(0)) {
			return true
		}
	}
	b.nsapp.Send("sendEvent:", ev)
	return true
}

// editAction is the text editing action of a Command key. Cocoa's text
// fields leave these keys to an Edit menu with such items, which the
// app's own menus do not have.
func editAction(plain string, flags uint64) string {
	switch flags & (nsShift | nsControl | nsOption | nsCommand) {
	case nsCommand:
		switch strings.ToLower(plain) {
		case "x":
			return "cut:"
		case "c":
			return "copy:"
		case "v":
			return "paste:"
		case "a":
			return "selectAll:"
		case "z":
			return "undo:"
		}
	case nsCommand | nsShift:
		if strings.ToLower(plain) == "z" {
			return "redo:"
		}
	}
	return ""
}

// endSheets closes the sheets on the window, the innermost first, as if
// the user had cancelled them, before the window itself closes: AppKit
// would leave them on the screen, and whoever waits for them waiting.
//
// A sheet of work that goes on, a document on its way to the printer,
// is left alone: the window closes once that is done, or the user has
// cancelled it there.
func (cw *cocoaWindow) endSheets() {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	b := cw.b
	for b.loop.Held(uintptr(cw.win)) {
		pool := darwin.PoolPush()
		date := darwin.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 0.05)
		ev := b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:", ^uint64(0), date, b.mode, true)
		// Only the sheet gets its events: the app is not reading any.
		if ev != 0 && b.windowFor(ev.Send("window")) == nil {
			b.nsapp.Send("sendEvent:", ev)
		}
		b.drainStub() // tells the sheet's owner when it is over
		darwin.PoolPop(pool)
	}
	endSheetsOf(cw.win, 0)
	cw.w.sheet = false
}

func endSheetsOf(win darwin.ID, depth int) {
	s := win.Send("attachedSheet")
	if s == 0 || depth > 8 { // more than AppKit ever nests
		return
	}
	endSheetsOf(s, depth+1)
	const cancel = 0 // NSModalResponseCancel
	win.Send("endSheet:returnCode:", s, cancel)
}
