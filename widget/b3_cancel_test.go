package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/window"
)

// A cancelled press ends a divider drag: later hover moves do not move it.
func TestSplitDividerPointerCancel(t *testing.T) {
	sv := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
	r, _ := newTestRoot(t, 400, 200, sv)
	x := sv.barRect().X + 3
	move(r, x, 50)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 50})
	sv.handle.Event(&PointerEvent{Kind: PointerCancel})
	r.capture = nil // as Root.StartDrag/popupClosed/SetHidden leave it
	r.buttons = 0
	before := sv.Ratio
	move(r, x+2, 50)
	if sv.Ratio != before {
		t.Fatalf("divider moved from %v to %v with no button held", before, sv.Ratio)
	}
}

// A cancelled press ends a column resize.
func TestTableResizePointerCancel(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "a", Width: 100}, {Title: "b", Width: 100}}, 3, func(r, c int) string { return "x" })
	r, _ := newTestRoot(t, 400, 200, tb)
	x := tb.endX(0)
	move(r, x, 10)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 10})
	if tb.drag != 0 {
		t.Fatalf("drag not started: %d", tb.drag)
	}
	tb.SetDisabled(true) // cancels the press
	tb.SetDisabled(false)
	w := tb.Columns[0].Width
	move(r, x+30, 10) // no button held
	if tb.drag != -1 || tb.Columns[0].Width != w {
		t.Fatalf("drag=%d, width %v -> %v: column resized with no button held", tb.drag, w, tb.Columns[0].Width)
	}
}
