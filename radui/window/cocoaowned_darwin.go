//go:build darwin

package window

import (
	"slices"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Owned and modal windows on macOS (owned.go has the shared part).
//
// An owned window is a titled, closable, resizable NSWindow without a
// miniaturize button, framed centered over its owner and attached to
// it with addChildWindow:ordered: (NSWindowAbove), as popups are, so it
// stays above the owner and moves with it. It is taken off the owner
// (removeChildWindow:) before it is hidden or closed and attached again
// when shown. It never joins the owner's tab group, and has no zoom or
// full-screen button. While a modal window is attached, its owner's
// zoom button is disabled too (a child window does not follow its
// owner into a full-screen Space reliably); the View menu's full-screen
// command still works, a known gap. Modality is the
// shared input filter only: runModalForWindow: would block the loop,
// and AppKit does not call back into Go. A modal window opened with
// Options.Sheet is a sheet on its owner instead of a child window
// (cocoaownedsheet_darwin.go).
//
// A tool window (Options.ToolWindow) is not a child window, so it does
// not move with its owner. It sits at NSFloatingWindowLevel instead,
// with hidesOnDeactivate (it does not float over other apps), out of
// the Window menu, and with FullScreenAuxiliary collection behaviour so
// it shows in the owner's full-screen Space. While its owner has a
// modal window it drops to the normal level, so it does not cover that
// window. It is hidden while its owner is minimized. Like every owned
// window it opens at Options.Positioned's point, else centered over its
// owner.

// ownedCocoa returns the cocoaWindow behind w, or nil.
func ownedCocoa(w *Window) *cocoaWindow {
	if w == nil {
		return nil
	}
	cw, _ := w.be.(*cocoaWindow)
	return cw
}

// ownedStyleMask drops the miniaturize button from an owned window's
// style mask, and a sheet's resize border.
func ownedStyleMask(o Options, mask uint64) uint64 {
	const styleMiniaturizable, styleResizable = 4, 8
	if o.Owner != nil {
		mask &^= styleMiniaturizable
	}
	if sheetWanted(o) {
		mask &^= styleResizable
	}
	return mask
}

// attachOwned places a new owned window centered over its owner and
// makes it the owner's child window. It reports false for a window
// without an owner, which the caller centers on the screen.
func (cw *cocoaWindow) attachOwned(o Options) bool {
	ow := ownedCocoa(o.Owner)
	if ow == nil {
		return false
	}
	cw.owner = ow
	const tabbingDisallowed = 2 // NSWindowTabbingModeDisallowed
	cw.win.Send("setTabbingMode:", int64(tabbingDisallowed))
	if sheetWanted(o) { // AppKit places it, at the next Poll
		cw.sheetSetup()
		cw.attachToOwner()
		return true
	}
	const fullScreenNone = 1 << 9 // NSWindowCollectionBehaviorFullScreenNone
	cw.win.Send("setCollectionBehavior:", uint64(fullScreenNone))
	if zoom := cw.win.Send("standardWindowButton:", int64(2)); zoom != 0 { // NSWindowZoomButton
		zoom.Send("setEnabled:", false)
	}
	of, df := ow.win.SendRect("frame"), cw.win.SendRect("frame")
	x := of.Origin.X + (of.Size.W-df.Size.W)/2
	y := of.Origin.Y + (of.Size.H-df.Size.H)/2
	if scr := ow.win.Send("screen"); scr != 0 { // keep it on the owner's screen
		vf := scr.SendRect("visibleFrame")
		x = max(min(x, vf.Origin.X+vf.Size.W-df.Size.W), vf.Origin.X)
		y = max(min(y, vf.Origin.Y+vf.Size.H-df.Size.H), vf.Origin.Y)
	}
	cw.win.Send("setFrameOrigin:", darwin.Point{X: x, Y: y})
	cw.placeStart(o)
	if o.ToolWindow {
		cw.toolSetup()
		return true
	}
	cw.attachToOwner()
	return true
}

// passKey gives the keyboard on once cw, which had it, has been hidden or
// closed: to the owner or its dialog (keyToOwner), else to the frontmost
// window of the app that is in view. AppKit can leave the app with no key
// window, and then typing goes nowhere until a window is clicked (#377).
func (cw *cocoaWindow) passKey() {
	cw.keyToOwner()
	b := cw.b
	if b.nsapp.Send("keyWindow") != 0 {
		return
	}
	var next, tool *cocoaWindow
	front := b.nsapp.Send("orderedWindows") // the frontmost first
	for i := range int(front.SendUint("count")) {
		n := b.windowFor(front.Send("objectAtIndex:", i))
		if n == nil || n == cw || n.parent != nil || n.w.closed || n.w.hidden || !n.win.SendBool("isVisible") {
			continue // a popup or a native window, or one on its way out
		}
		if !n.w.tool {
			next = n
			break
		}
		if tool == nil {
			tool = n
		}
	}
	if next == nil {
		next = tool
	}
	if next == nil {
		return
	}
	if m := next.w.modalBlocker(); m != nil {
		next = ownedCocoa(m)
	}
	if next != nil {
		next.win.Send("makeKeyWindow")
	}
}

// keyToOwner makes the owner the key window once cw, which was, has gone,
// or the dialog that still holds the owner's input back. AppKit leaves
// the app with no key window when a child window closes, and then the
// keyboard does nothing until the user clicks (#111). After a tool
// window, whose owner may be behind others, AppKit's own choice stays
// if it made one.
func (cw *cocoaWindow) keyToOwner() {
	o := cw.w.owner
	if o == nil || o.closed || o.hidden || cw.w.tool && cw.b.nsapp.Send("keyWindow") != 0 {
		return
	}
	if m := o.modalBlocker(); m != nil && m != cw.w {
		o = m
	}
	if oc := ownedCocoa(o); oc != nil && oc.win.SendBool("isVisible") {
		oc.win.Send("makeKeyWindow")
	}
}

// keyBack makes win, the key window before a native panel opened, the key
// window again after it, or the dialog that holds its input back. AppKit
// leaves the app with no key window then too, and the keyboard would do
// nothing until the user clicks (#225). It takes the keyboard from no one:
// neither from another app nor from another window of this one.
func (b *cocoaBackend) keyBack(win darwin.ID) {
	cw := b.windowFor(win)
	if cw == nil || !b.nsapp.SendBool("isActive") || b.nsapp.Send("keyWindow") != 0 {
		return
	}
	if m := cw.w.modalBlocker(); m != nil {
		cw = ownedCocoa(m)
	}
	if cw != nil && cw.win.SendBool("isVisible") {
		cw.win.Send("makeKeyWindow")
	}
}

// Window levels of tool windows.
const (
	normalLevel   = 0 // NSNormalWindowLevel
	floatingLevel = 3 // NSFloatingWindowLevel
)

// toolSetup makes an owned window a tool window.
func (cw *cocoaWindow) toolSetup() {
	const fullScreenAuxiliary = 1 << 8 // NSWindowCollectionBehaviorFullScreenAuxiliary
	cw.win.Send("setLevel:", int64(cw.toolLevel()))
	cw.win.Send("setHidesOnDeactivate:", true)
	cw.win.Send("setExcludedFromWindowsMenu:", true)
	cw.win.Send("setCollectionBehavior:", uint64(fullScreenAuxiliary))
}

// toolLevel is a tool window's level: floating, except while a window
// it belongs to (its owner, or that one's owner, and so on) has another
// modal window open, which is a child window at its owner's level and
// must not be covered: then it takes its owner's level. A modal dialog
// that the tool window itself belongs to does not count.
func (cw *cocoaWindow) toolLevel() int {
	prev := cw
	for o := cw.owner; o != nil; prev, o = o, o.owner {
		for _, w := range o.w.owned {
			// A modal window on the tool's own chain (the tool belongs
			// to that dialog) does not count.
			if mc := ownedCocoa(w); w.modal && mc != nil && mc.attached && w != prev.w {
				return cw.owner.level()
			}
		}
	}
	return floatingLevel
}

// level is the level the window should have: a tool window's, or
// floating with SetKeepAbove, else normal.
func (cw *cocoaWindow) level() int {
	switch {
	case cw.w.tool:
		return cw.toolLevel()
	case cw.keepAbove:
		return floatingLevel
	}
	return normalLevel
}

// relevelTools sets the level of every tool window of the app, after a
// count of modal windows or a SetKeepAbove changed.
func (cw *cocoaWindow) relevelTools() {
	for _, tc := range cw.b.windows {
		if tc.w.tool && !tc.w.closed {
			tc.win.Send("setLevel:", int64(tc.toolLevel()))
		}
	}
}

// followMinimize hides the shown tool windows cw owns while cw is
// minimized, as they are not child windows that AppKit takes along,
// and shows them again when it is restored. It runs on every sync, so
// a tool window that Show or showOwned brought back while cw is still
// minimized goes again.
func (cw *cocoaWindow) followMinimize(minimized bool) {
	if !minimized && !cw.toolsDown {
		return
	}
	wasDown := cw.toolsDown
	cw.toolsDown = minimized
	for _, w := range slices.Clone(cw.w.owned) {
		switch {
		case !w.tool || w.closed:
		case minimized && !w.hidden:
			w.Hide()
			w.hiddenByOwner = true
		case !minimized && wasDown && w.hiddenByOwner:
			w.hiddenByOwner = false
			w.Show()
		}
	}
}

// startsDown reports whether a new tool window is to start hidden,
// because its owner is minimized; followMinimize shows it with the
// owner.
func startsDown(o Options) bool {
	ow := ownedCocoa(o.Owner)
	return o.ToolWindow && ow != nil && ow.toolsDown
}

// placeStart puts the window's frame at the start position of
// Options.Positioned and reports whether o has one.
func (cw *cocoaWindow) placeStart(o Options) bool {
	if !o.Positioned {
		return false
	}
	ph, ok := primaryScreenHeight()
	if ok {
		cw.win.Send("setFrameTopLeftPoint:", darwin.Point{X: float64(o.ScreenX), Y: ph - float64(o.ScreenY)})
	}
	return ok
}

// attachToOwner makes the window its owner's child window again.
func (cw *cocoaWindow) attachToOwner() {
	ow := cw.owner
	if ow == nil || ow.w.closed || cw.attached || cw.w.tool {
		return
	}
	if cw.asSheet { // the owner's zoom button stays: a sheet follows into full screen
		ow.sheets.add(cw)
		cw.attached = true
		ow.relevelTools()
		return
	}
	ow.win.Send("addChildWindow:ordered:", cw.win, int64(1)) // NSWindowAbove
	cw.attached = true
	if cw.w.modal {
		if ow.modals++; ow.modals == 1 {
			ow.setZoomEnabled(false)
		}
		ow.relevelTools()
	}
}

// detachFromOwner takes the window off its owner, before it is hidden
// or closed.
func (cw *cocoaWindow) detachFromOwner() {
	ow := cw.owner
	if ow == nil || !cw.attached {
		return
	}
	if cw.asSheet {
		cw.endDialogSheet()
		cw.attached = false
		if !ow.w.closed {
			ow.relevelTools()
		}
		return
	}
	ow.win.Send("removeChildWindow:", cw.win)
	cw.attached = false
	if cw.w.modal {
		if ow.modals--; ow.w.closed {
			return
		}
		if ow.modals == 0 {
			ow.setZoomEnabled(true)
		}
		ow.relevelTools()
	}
}

// setZoomEnabled turns the window's zoom (full-screen) button on or
// off; an owned window's stays off.
func (cw *cocoaWindow) setZoomEnabled(on bool) {
	if cw.owner != nil {
		on = false
	}
	if zoom := cw.win.Send("standardWindowButton:", int64(2)); zoom != 0 {
		zoom.Send("setEnabled:", on)
	}
}
