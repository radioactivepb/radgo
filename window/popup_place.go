package window

import (
	"math"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// Placement of popups in device pixels, for backends that place popup
// windows themselves on a screen measured in pixels (Windows). It is
// plain arithmetic, kept free of platform calls so it is tested on every
// platform.

// clipAnchor clips a popup's anchor to its parent's rectangle, both in
// top-level content coordinates, as PopupOptions documents.
func clipAnchor(a, parent gfx.Rect) gfx.Rect {
	clamp := func(v, lo, hi float64) float64 { return max(lo, min(v, hi)) }
	x0 := clamp(a.X, parent.X, parent.X+parent.W)
	y0 := clamp(a.Y, parent.Y, parent.Y+parent.H)
	x1 := clamp(a.X+a.W, x0, parent.X+parent.W)
	y1 := clamp(a.Y+a.H, y0, parent.Y+parent.H)
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// devicePopup is where a popup window goes on the screen.
type devicePopup struct {
	// X, Y, W, H are the window's rectangle, margin included, in screen
	// pixels.
	X, Y, W, H int
	// LX, LY are its top left, margin included, in logical units of the
	// top-level window's content (Window.Position). They use the
	// top-level's scale even when the popup sits on a monitor of another
	// scale, on purpose: Position is in the top-level's units for widget
	// and for anchorThroughPopup, which undo it with that same scale.
	LX, LY int
}

// placeDevice places a popup of o's size at scale (the scale of the
// monitor it goes on) next to anchor, given in screen pixels, keeping
// the inner rectangle (without the margin) inside work, the monitor's
// work area in screen pixels. origin is the top-level window's content
// origin on the screen and topScale its scale, to report the logical
// position.
func placeDevice(anchor gfx.Rect, o PopupOptions, scale float64, work gfx.Rect, origin gfx.Point, topScale float64) devicePopup {
	fw, fh := scaled(o.Width+2*o.Margin, scale), scaled(o.Height+2*o.Margin, scale)
	m := scaled(o.Margin, scale)
	iw, ih := max(fw-2*m, 1), max(fh-2*m, 1)
	x, y := PlacePopup(anchor, o.Side, float64(iw), float64(ih), work)
	ix, iy := int(math.Round(x)), int(math.Round(y))
	return devicePopup{
		X: ix - m, Y: iy - m, W: fw, H: fh,
		LX: int(math.Round((float64(ix)-origin.X)/topScale)) - o.Margin,
		LY: int(math.Round((float64(iy)-origin.Y)/topScale)) - o.Margin,
	}
}

// anchorToDevice converts an anchor in top-level content coordinates to
// screen pixels.
func anchorToDevice(a gfx.Rect, origin gfx.Point, topScale float64) gfx.Rect {
	return gfx.Rect{X: origin.X + a.X*topScale, Y: origin.Y + a.Y*topScale, W: a.W * topScale, H: a.H * topScale}
}

// anchorThroughPopup converts a submenu's anchor, in top-level content
// coordinates, to screen pixels through its parent popup's own frame.
// widget gives the anchor as the parent's Position plus an offset in the
// parent's logical units, and the parent draws those at its own scale,
// which differs from the top-level's when the two are on monitors with
// different scales. parentPos is the parent's Position, parentDev the
// screen pixel of its top left (both margin included) and parentScale
// its scale.
func anchorThroughPopup(a gfx.Rect, parentPos, parentDev gfx.Point, parentScale float64) gfx.Rect {
	return anchorToDevice(gfx.Rect{X: a.X - parentPos.X, Y: a.Y - parentPos.Y, W: a.W, H: a.H}, parentDev, parentScale)
}

// Win32 messages that a top-level window's popups follow (WinUser.h).
// They are numbers here, not radlib win32 names, so popupDismissal is
// tested on every platform.
const (
	msgActivate      = 0x0006 // WM_ACTIVATE
	msgMove          = 0x0003 // WM_MOVE
	msgSize          = 0x0005 // WM_SIZE
	msgEnterSizeMove = 0x0231 // WM_ENTERSIZEMOVE
	msgNCLButtonDown = 0x00A1 // WM_NCLBUTTONDOWN
	msgNCRButtonDown = 0x00A4 // WM_NCRBUTTONDOWN
	msgNCMButtonDown = 0x00A7 // WM_NCMBUTTONDOWN
	waInactive       = 0      // WM_ACTIVATE's low word: deactivated
)

// popupDismissal says which popups of a top-level window a message to
// that window dismisses: every one (all) when the window moves, resizes
// or is clicked outside its content, since a popup would no longer sit
// at its anchor; the grabbing ones (grab) when the window loses
// activation, to another app or to another window of this app, as a
// menu closes when its window loses the focus.
func popupDismissal(msg uint32, wp uintptr) (all, grab bool) {
	switch msg {
	case msgMove, msgSize, msgEnterSizeMove, msgNCLButtonDown, msgNCRButtonDown, msgNCMButtonDown:
		return true, true
	case msgActivate:
		return false, wp&0xFFFF == waInactive
	}
	return false, false
}
