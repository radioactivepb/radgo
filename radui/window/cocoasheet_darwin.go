//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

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
		cw.w.sheet = cw.win.Send("attachedSheet") != 0
		any = any || cw.w.sheet
	}
	// A sheet can have one of its own (Save as PDF), so ask the key
	// window what it is.
	b.menus.setSheet(any && b.nsapp.Send("keyWindow").Send("sheetParent") != 0)
}

// nativeKeys gives a key event for a window that is not the app's, such
// as a sheet, to AppKit, and reports whether it was one. Its key
// equivalents (Return, Escape) and text fields work as in any Mac app.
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
	b.nsapp.Send("sendEvent:", ev)
	return true
}

// endSheets closes the sheets on the window, the innermost first, as if
// the user had cancelled them, before the window itself closes: AppKit
// would leave them on the screen, and whoever waits for them waiting.
func (cw *cocoaWindow) endSheets() {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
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
