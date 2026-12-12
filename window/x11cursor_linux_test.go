//go:build linux

package window

import "testing"

// The glyphs of X11/cursorfont.h that x11CursorGlyphs uses.
const (
	xcBottomLeftCorner  = 12
	xcBottomRightCorner = 14
	xcCircle            = 24
	xcCrosshair         = 34
	xcFleur             = 52
	xcHand2             = 60
	xcLeftPtr           = 68
	xcSbHDoubleArrow    = 108
	xcSbVDoubleArrow    = 116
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
	}
	// Every shape but CursorHidden (an empty bitmap) has a glyph.
	if len(x11CursorGlyphs) != int(CursorHidden) {
		t.Fatalf("%d glyphs for %d shapes", len(x11CursorGlyphs), CursorHidden)
	}
	for c := CursorDefault; c < CursorHidden; c++ {
		g := x11CursorGlyphs[c]
		if g != want[c] {
			t.Errorf("cursor %d: glyph %d, want %d", c, g, want[c])
		}
		// The font pairs each shape (even) with its mask (odd).
		if g%2 != 0 || g > 152 {
			t.Errorf("cursor %d: glyph %d is not a shape of the cursor font", c, g)
		}
	}
}
