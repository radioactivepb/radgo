//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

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
// and AppKit cannot call back into Go. A sheet (beginSheet:) is not
// used: it is fixed to the owner's title bar.
//
// A tool window (Options.ToolWindow) is not a child window, so it does
// not move with its owner. It sits at NSFloatingWindowLevel instead,
// with hidesOnDeactivate (it does not float over other apps), out of
// the Window menu, and with FullScreenAuxiliary collection behaviour so
// it shows in the owner's full-screen Space. It opens at
// Options.Positioned's point, else centered over its owner.

// ownedCocoa returns the cocoaWindow behind w, or nil.
func ownedCocoa(w *Window) *cocoaWindow {
	if w == nil {
		return nil
	}
	cw, _ := w.be.(*cocoaWindow)
	return cw
}

// ownedStyleMask drops the miniaturize button from an owned window's
// style mask.
func ownedStyleMask(o Options, mask uint64) uint64 {
	const styleMiniaturizable = 4
	if o.Owner != nil {
		mask &^= styleMiniaturizable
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
	if o.ToolWindow {
		cw.toolSetup(o)
		return true
	}
	cw.attachToOwner()
	return true
}

// toolSetup makes an owned window a tool window, placed at the start
// position when o has one.
func (cw *cocoaWindow) toolSetup(o Options) {
	const (
		floatingLevel       = 3      // NSFloatingWindowLevel
		fullScreenAuxiliary = 1 << 8 // NSWindowCollectionBehaviorFullScreenAuxiliary
	)
	cw.win.Send("setLevel:", int64(floatingLevel))
	cw.win.Send("setHidesOnDeactivate:", true)
	cw.win.Send("setExcludedFromWindowsMenu:", true)
	cw.win.Send("setCollectionBehavior:", uint64(fullScreenAuxiliary))
	cw.placeStart(o)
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
	ow.win.Send("addChildWindow:ordered:", cw.win, int64(1)) // NSWindowAbove
	cw.attached = true
	if cw.w.modal {
		if ow.modals++; ow.modals == 1 {
			ow.setZoomEnabled(false)
		}
	}
}

// detachFromOwner takes the window off its owner, before it is hidden
// or closed.
func (cw *cocoaWindow) detachFromOwner() {
	ow := cw.owner
	if ow == nil || !cw.attached {
		return
	}
	ow.win.Send("removeChildWindow:", cw.win)
	cw.attached = false
	if cw.w.modal {
		if ow.modals--; ow.modals == 0 && !ow.w.closed {
			ow.setZoomEnabled(true)
		}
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
