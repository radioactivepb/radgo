//go:build darwin

package window

import (
	"git.radon.win/radon/radgo/internal/nsevent"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Native sheets: panels of AppKit's own that hang on a window's title
// bar, such as the print panel widget/print opens. The loop goes on
// while one is open, so unlike a file dialog (runModal) the app keeps
// painting, and the backend has to keep the window behind it quiet and
// pass the panel its keys. It finds sheets by asking AppKit, whoever
// opened them. A dialog that radui itself shows as a sheet
// (Options.Sheet, cocoaownedsheet_darwin.go) is not one of these: it is
// a window of the app, modal as a dialog window is.

// pollSheets puts up the dialog sheets whose turn has come, notes which
// windows have a panel's sheet, for App.admitted, and whether one has
// the keyboard, for the menus. It is part of pollState.
func (b *cocoaBackend) pollSheets() {
	b.presentSheets()
	any := false
	top := darwin.ID(0) // a window with a sheet
	for _, cw := range b.windows {
		attached := cw.win.Send("attachedSheet")
		if cw.endingSheet != 0 && attached != cw.endingSheet {
			cw.setEndingSheet(0)
			b.keyBack(cw.win) // a dialog sheet has gone from it
		}
		native := attached != 0 && !ownDialogSheet(attached)
		if cw.w.sheet && !native {
			b.keyBack(cw.win) // the sheet had the keyboard
		}
		cw.w.sheet = native
		if native && cw.inContent && len(cw.held) == 0 {
			cw.leave() // the pointer is the sheet's now, its shape too
		}
		if attached != 0 && attached != cw.endingSheet {
			any = true
			top = cw.win
		}
	}
	// A sheet can have one of its own (Save as PDF), so ask the key
	// window what it is.
	key := b.nsapp.Send("keyWindow")
	if any && b.nsapp.SendBool("isActive") {
		key = keyToSheet(key, top)
	}
	b.menus.setSheet(any && key.Send("sheetParent") != 0 && !ownDialogSheet(key))
	b.menus.setNative(key != 0 && b.windowFor(key) == nil)
}

// keyToSheet gives the keyboard to the innermost sheet on key, the key
// window, or on top if there is none, and returns the key window. AppKit
// leaves the app with no key window when a sheet of a sheet closes (Save
// as PDF on the print panel), as it does after a dialog (keyToOwner), and
// then neither Escape nor Return reach the one that is left.
func keyToSheet(key, top darwin.ID) darwin.ID {
	from := key
	if from == 0 {
		from = top
	}
	s := from
	for range 8 { // more than AppKit ever nests
		next := s.Send("attachedSheet")
		if next == 0 {
			break
		}
		s = next
	}
	if s == key || !s.SendBool("isVisible") || !s.SendBool("canBecomeKeyWindow") {
		return key
	}
	if cocoaDebug {
		println("radui sheet: the keyboard goes to", s.Send("className").GoString(), "from", key.Send("className").GoString())
	}
	s.Send("makeKeyWindow")
	return s
}

// nativeKeys gives a key event for a window that is not the app's, such
// as a sheet, to AppKit, and reports whether it was one. Its key
// equivalents (Return, Escape) work as in any Mac app, and so do Command-Q
// and, in its text fields, the editing shortcuts (menuState.setEditKeys).
func (b *cocoaBackend) nativeKeys(ev darwin.ID, typ uint64) bool {
	switch typ {
	case evKeyDown, evKeyUp, evFlagsChanged:
	default:
		return false
	}
	// As -sendEvent: does, go by the key window, not by the event's: they
	// can differ around a panel that another process runs (Save as PDF).
	win := b.nsapp.Send("keyWindow")
	if win == 0 {
		win = ev.Send("window")
	}
	if win == 0 || b.windowFor(win) != nil {
		return false
	}
	if typ == evKeyUp {
		b.sheetKey = 0
	}
	if typ == evKeyDown {
		b.sheetKey = uint16(ev.SendUint("keyCode")) + 1
		flags := ev.SendUint("modifierFlags")
		chars, plain := ev.Send("characters").GoString(), ev.Send("charactersIgnoringModifiers").GoString()
		if win.Send("sheetParent") != 0 && quitChord(chars, plain, flags) {
			// The app may have its own item for it, whose key goes to
			// the window behind the sheet (#111). One it disabled does
			// nothing, as in a modal window.
			if modalQuit(b.menus.plan) != quitNothing && !ev.SendBool("isARepeat") {
				b.menus.quit()
			}
			return true
		}
	}
	b.nsapp.Send("sendEvent:", ev)
	return true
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
	if b.loop.Held(uintptr(cw.win)) {
		// The loop below takes the key-ups the other windows wait for.
		defer b.modalEnded()
	}
	for b.loop.Held(uintptr(cw.win)) {
		pool := darwin.PoolPush()
		date := darwin.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 0.05)
		ev := b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:", ^uint64(0), date, b.mode, true)
		if ev != 0 && ev.SendUint("type") == evSystemDefined {
			nsevent.Pass(uintptr(ev)) // as handle does
		}
		// The app is not reading any input: only the sheet gets some.
		if ev != 0 && (b.windowFor(ev.Send("window")) == nil || !isInput(ev.SendUint("type"))) {
			b.nsapp.Send("sendEvent:", ev)
		}
		b.drainStub() // tells the sheet's owner when it is over
		darwin.PoolPop(pool)
	}
	endSheetsOf(cw.win, 0)
	cw.w.sheet = false
}

// isInput reports whether events of type typ come from the keyboard or
// the pointer.
func isInput(typ uint64) bool {
	const kitDefined, periodic = 13, 16 // and between them system and app events
	return typ < kitDefined || typ > periodic
}

func endSheetsOf(win darwin.ID, depth int) {
	s := win.Send("attachedSheet")
	// A dialog sheet still on its way out is closed already.
	if s == 0 || depth > 8 || ownDialogSheet(s) { // more than AppKit ever nests
		return
	}
	endSheetsOf(s, depth+1)
	const cancel = 0 // NSModalResponseCancel
	win.Send("endSheet:returnCode:", s, cancel)
}
