package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The cursor keywords of CSS Basic User Interface 4, "auto" aside.
var cssCursors = map[string]Cursor{
	"default": CursorDefault, "none": CursorHidden, "context-menu": CursorContextMenu,
	"help": CursorHelp, "pointer": CursorPointer, "progress": CursorProgress,
	"wait": CursorWait, "cell": CursorCell, "crosshair": CursorCrosshair,
	"text": CursorText, "vertical-text": CursorVerticalText, "alias": CursorAlias,
	"copy": CursorCopy, "move": CursorMove, "no-drop": CursorNoDrop,
	"not-allowed": CursorNotAllowed, "grab": CursorGrab, "grabbing": CursorGrabbing,
	"e-resize": CursorResizeE, "n-resize": CursorResizeN, "ne-resize": CursorResizeNE,
	"nw-resize": CursorResizeNW, "s-resize": CursorResizeS, "se-resize": CursorResizeSE,
	"sw-resize": CursorResizeSW, "w-resize": CursorResizeW, "ew-resize": CursorResizeEW,
	"ns-resize": CursorResizeNS, "nesw-resize": CursorResizeNESW,
	"nwse-resize": CursorResizeNWSE, "col-resize": CursorResizeCol,
	"row-resize": CursorResizeRow, "all-scroll": CursorAllScroll,
	"zoom-in": CursorZoomIn, "zoom-out": CursorZoomOut,
}

func TestCursorByName(t *testing.T) {
	for css, want := range cssCursors {
		if c, ok := CursorByName(css); !ok || c != want {
			t.Errorf("CursorByName(%q) = %d, %v; want %d", css, c, ok, want)
		}
	}
	if c, ok := CursorByName("auto"); !ok || c != CursorDefault {
		t.Errorf(`CursorByName("auto") = %d, %v`, c, ok)
	}
	for _, s := range []string{"", "Pointer", "TEXT", "left_ptr", "xterm", "pointer ", "url(a.png)"} {
		if c, ok := CursorByName(s); ok || c != CursorDefault {
			t.Errorf("CursorByName(%q) = %d, %v; want unknown", s, c, ok)
		}
	}
}

func TestCursorTable(t *testing.T) {
	// The values from before stay, and custom cursors stay clear.
	if CursorDefault != 0 || CursorHidden != 11 || CursorHelp != 12 || CursorZoomOut >= cursorCustomFirst {
		t.Errorf("Cursor values moved: hidden %d, help %d, last %d", CursorHidden, CursorHelp, CursorZoomOut)
	}
	if len(cursorTable) != int(CursorZoomOut)+1 || len(cssCursors) != len(cursorTable) {
		t.Fatalf("%d table entries and %d CSS names for %d shapes", len(cursorTable), len(cssCursors), CursorZoomOut+1)
	}
	for i, e := range cursorTable {
		c := Cursor(i)
		if e.css == "" || cssCursors[e.css] != c {
			t.Errorf("cursor %d: CSS name %q", c, e.css)
		}
		if c == CursorHidden {
			continue
		}
		// The shapes from before CursorHidden are on every platform
		// (Wait is the arrow on macOS): a chain ends there.
		x := c
		for n := 0; x > CursorHidden && n < len(cursorTable); n++ {
			x = cursorTable[x].fallback
		}
		if x >= CursorHidden {
			t.Errorf("cursor %q: fallbacks end at %d", e.css, x)
		}
		for n := 0; x != CursorDefault && n < len(cursorTable); n++ {
			x = cursorTable[x].fallback
		}
		if x != CursorDefault {
			t.Errorf("cursor %q: fallbacks do not end at the arrow", e.css)
		}
	}
}

func TestResolveCursor(t *testing.T) {
	old := func(c Cursor) bool { return c < CursorHidden }
	for c, want := range map[Cursor]Cursor{
		CursorText: CursorText, CursorProgress: CursorWait, CursorGrab: CursorPointer,
		CursorGrabbing: CursorMove, CursorNoDrop: CursorNotAllowed, CursorResizeN: CursorResizeNS,
		CursorResizeW: CursorResizeEW, CursorResizeNE: CursorResizeNESW, CursorResizeSE: CursorResizeNWSE,
		CursorResizeCol: CursorResizeEW, CursorZoomIn: CursorDefault,
		200: CursorDefault, // released, or no such shape
	} {
		if got := resolveCursor(c, old); got != want {
			t.Errorf("resolveCursor(%d) = %d, want %d", c, got, want)
		}
	}
	// Two steps, and nothing at all.
	if got := resolveCursor(CursorProgress, func(Cursor) bool { return false }); got != CursorDefault {
		t.Errorf("with no shape: %d", got)
	}
}

func TestCursorWindowsIDs(t *testing.T) {
	want := map[Cursor]uint16{
		CursorDefault: win32.IDC_ARROW, CursorText: win32.IDC_IBEAM, CursorPointer: win32.IDC_HAND,
		CursorCrosshair: win32.IDC_CROSS, CursorMove: win32.IDC_SIZEALL, CursorWait: win32.IDC_WAIT,
		CursorNotAllowed: win32.IDC_NO, CursorResizeEW: win32.IDC_SIZEWE, CursorResizeNS: win32.IDC_SIZENS,
		CursorResizeNESW: win32.IDC_SIZENESW, CursorResizeNWSE: win32.IDC_SIZENWSE,
		CursorHelp: win32.IDC_HELP, CursorProgress: win32.IDC_APPSTARTING, CursorAllScroll: win32.IDC_SIZEALL,
	}
	for i, e := range cursorTable {
		if e.idc != want[Cursor(i)] {
			t.Errorf("cursor %q: IDC %d, want %d", e.css, e.idc, want[Cursor(i)])
		}
	}
}
