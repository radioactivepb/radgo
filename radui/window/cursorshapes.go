package window

// cursorShape says what a standard Cursor is called, what stands in for
// it where a platform has no such shape, and what macOS and Windows call
// it.
type cursorShape struct {
	css string
	// fallback ends, through other fallbacks, at CursorDefault, which is
	// its own.
	fallback Cursor
	ns       string // NSCursor class method; "" when AppKit has none
	idc      uint16 // the IDC_ system cursor of Windows; 0 when it has none
}

var cursorTable = [...]cursorShape{
	CursorDefault:    {"default", CursorDefault, "arrowCursor", 32512},
	CursorText:       {"text", CursorDefault, "IBeamCursor", 32513},
	CursorPointer:    {"pointer", CursorDefault, "pointingHandCursor", 32649},
	CursorCrosshair:  {"crosshair", CursorDefault, "crosshairCursor", 32515},
	CursorMove:       {"move", CursorDefault, "openHandCursor", 32646},
	CursorWait:       {"wait", CursorDefault, "busyButClickableCursor", 32514},
	CursorNotAllowed: {"not-allowed", CursorDefault, "operationNotAllowedCursor", 32648},
	CursorResizeEW:   {"ew-resize", CursorDefault, "resizeLeftRightCursor", 32644},
	CursorResizeNS:   {"ns-resize", CursorDefault, "resizeUpDownCursor", 32645},
	CursorResizeNESW: {"nesw-resize", CursorDefault, "_windowResizeNorthEastSouthWestCursor", 32643},
	CursorResizeNWSE: {"nwse-resize", CursorDefault, "_windowResizeNorthWestSouthEastCursor", 32642},
	// Every backend handles CursorHidden before it looks for a shape.
	CursorHidden: {"none", CursorHidden, "", 0},

	CursorHelp:         {"help", CursorDefault, "_helpCursor", 32651},
	CursorContextMenu:  {"context-menu", CursorDefault, "contextualMenuCursor", 0},
	CursorProgress:     {"progress", CursorWait, "busyButClickableCursor", 32650},
	CursorCell:         {"cell", CursorCrosshair, "", 0},
	CursorVerticalText: {"vertical-text", CursorText, "IBeamCursorForVerticalLayout", 0},
	CursorAlias:        {"alias", CursorDefault, "dragLinkCursor", 0},
	CursorCopy:         {"copy", CursorDefault, "dragCopyCursor", 0},
	CursorNoDrop:       {"no-drop", CursorNotAllowed, "", 0},
	CursorGrab:         {"grab", CursorPointer, "openHandCursor", 0},
	CursorGrabbing:     {"grabbing", CursorMove, "closedHandCursor", 0},
	CursorAllScroll:    {"all-scroll", CursorMove, "", 32646},
	CursorResizeCol:    {"col-resize", CursorResizeEW, "columnResizeCursor", 0}, // macOS 15
	CursorResizeRow:    {"row-resize", CursorResizeNS, "rowResizeCursor", 0},    // macOS 15
	CursorResizeN:      {"n-resize", CursorResizeNS, "resizeUpCursor", 0},
	CursorResizeE:      {"e-resize", CursorResizeEW, "resizeRightCursor", 0},
	CursorResizeS:      {"s-resize", CursorResizeNS, "resizeDownCursor", 0},
	CursorResizeW:      {"w-resize", CursorResizeEW, "resizeLeftCursor", 0},
	CursorResizeNE:     {"ne-resize", CursorResizeNESW, "", 0},
	CursorResizeNW:     {"nw-resize", CursorResizeNWSE, "", 0},
	CursorResizeSE:     {"se-resize", CursorResizeNWSE, "", 0},
	CursorResizeSW:     {"sw-resize", CursorResizeNESW, "", 0},
	CursorZoomIn:       {"zoom-in", CursorDefault, "zoomInCursor", 0},   // macOS 15
	CursorZoomOut:      {"zoom-out", CursorDefault, "zoomOutCursor", 0}, // macOS 15
}

// resolveCursor returns the first of c and its fallbacks that has
// accepts, and CursorDefault when none is or c is no standard shape.
func resolveCursor(c Cursor, has func(Cursor) bool) Cursor {
	if int(c) >= len(cursorTable) {
		return CursorDefault
	}
	for c != CursorDefault && !has(c) {
		next := cursorTable[c].fallback
		if next == c {
			return CursorDefault
		}
		c = next
	}
	return c
}

// CursorByName returns the standard Cursor with the CSS cursor name css,
// as programs in a terminal give it with OSC 22: every keyword of CSS
// Basic User Interface 4, in lower case. "auto" is CursorDefault and
// "none" CursorHidden. For any other string, the X11 names such as
// "left_ptr" included, ok is false and c is CursorDefault.
//
// Experimental: new in 0.6.
func CursorByName(css string) (c Cursor, ok bool) {
	if css == "auto" {
		return CursorDefault, true
	}
	for i := range cursorTable {
		if cursorTable[i].css == css {
			return Cursor(i), true
		}
	}
	return CursorDefault, false
}
