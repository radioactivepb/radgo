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
// when shown. It never joins the owner's tab group. Modality is the
// shared input filter only: runModalForWindow: would block the loop,
// and AppKit cannot call back into Go. A sheet (beginSheet:) is not
// used: it is fixed to the owner's title bar.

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
	of, df := ow.win.SendRect("frame"), cw.win.SendRect("frame")
	cw.win.Send("setFrameOrigin:", darwin.Point{
		X: of.Origin.X + (of.Size.W-df.Size.W)/2,
		Y: of.Origin.Y + (of.Size.H-df.Size.H)/2,
	})
	cw.attachToOwner()
	return true
}

// attachToOwner makes the window its owner's child window again.
func (cw *cocoaWindow) attachToOwner() {
	if ow := cw.owner; ow != nil && !ow.w.closed {
		ow.win.Send("addChildWindow:ordered:", cw.win, int64(1)) // NSWindowAbove
	}
}

// detachFromOwner takes the window off its owner, before it is hidden
// or closed.
func (cw *cocoaWindow) detachFromOwner() {
	if ow := cw.owner; ow != nil {
		ow.win.Send("removeChildWindow:", cw.win)
	}
}
