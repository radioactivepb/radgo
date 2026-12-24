//go:build linux

package window

import "testing"

// The glyphs of X11/cursorfont.h that x11CursorGlyphs uses.
const (
	xcBottomLeftCorner  = 12
	xcBottomRightCorner = 14
	xcBottomSide        = 16
	xcCircle            = 24
	xcCrosshair         = 34
	xcFleur             = 52
	xcHand1             = 58
	xcHand2             = 60
	xcLeftPtr           = 68
	xcLeftSide          = 70
	xcPlus              = 90
	xcQuestionArrow     = 92
	xcRightSide         = 96
	xcSbHDoubleArrow    = 108
	xcSbVDoubleArrow    = 116
	xcTopLeftCorner     = 134
	xcTopRightCorner    = 136
	xcTopSide           = 138
	xcWatch             = 150
	xcXterm             = 152
)

func TestX11CursorGlyphs(t *testing.T) {
	want := map[Cursor]uint16{
		CursorDefault:    xcLeftPtr,
		CursorText:       xcXterm,
		CursorPointer:    xcHand2,
		CursorCrosshair:  xcCrosshair,
		CursorMove:       xcFleur,
		CursorWait:       xcWatch,
		CursorNotAllowed: xcCircle,
		CursorResizeEW:   xcSbHDoubleArrow,
		CursorResizeNS:   xcSbVDoubleArrow,
		CursorResizeNESW: xcBottomLeftCorner,
		CursorResizeNWSE: xcBottomRightCorner,

		CursorHelp:     xcQuestionArrow,
		CursorCell:     xcPlus,
		CursorGrab:     xcHand1,
		CursorResizeN:  xcTopSide,
		CursorResizeE:  xcRightSide,
		CursorResizeS:  xcBottomSide,
		CursorResizeW:  xcLeftSide,
		CursorResizeNE: xcTopRightCorner,
		CursorResizeNW: xcTopLeftCorner,
		CursorResizeSE: xcBottomRightCorner,
		CursorResizeSW: xcBottomLeftCorner,

		// Shapes the font has not show their fallback's glyph.
		CursorContextMenu:  xcLeftPtr,
		CursorProgress:     xcWatch,
		CursorVerticalText: xcXterm,
		CursorAlias:        xcLeftPtr,
		CursorCopy:         xcLeftPtr,
		CursorNoDrop:       xcCircle,
		CursorGrabbing:     xcFleur,
		CursorAllScroll:    xcFleur,
		CursorResizeCol:    xcSbHDoubleArrow,
		CursorResizeRow:    xcSbVDoubleArrow,
		CursorZoomIn:       xcLeftPtr,
		CursorZoomOut:      xcLeftPtr,
	}
	// Every shape but CursorHidden (an empty bitmap) gets a glyph.
	for c := CursorDefault; int(c) < len(cursorTable); c++ {
		if c == CursorHidden {
			continue
		}
		g := x11Glyph(c)
		if g != want[c] {
			t.Errorf("cursor %d: glyph %d, want %d", c, g, want[c])
		}
		// The font pairs each shape (even) with its mask (odd).
		if g%2 != 0 || g > 152 {
			t.Errorf("cursor %d: glyph %d is not a shape of the cursor font", c, g)
		}
	}
}
