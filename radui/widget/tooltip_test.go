package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// shownTip lets a waiting tooltip's delay pass and returns the text of
// the tooltip that is up, or "".
func shownTip(r *Root) string {
	r.runTimers(time.Now().Add(time.Second))
	if r.tipLayer == nil {
		return ""
	}
	return r.tipLayer.Widget.(*tooltip).text
}

func middle(w Widget) gfx.Point {
	wr := w.WidgetBase().WindowRect()
	return gfx.Point{X: wr.X + wr.W/2, Y: wr.Y + wr.H/2}
}

// A click that opens a popover in a window of its own moves the pointer
// from the window to the popup's surface, where the popup's transparent
// margin lies over the button: the window system reports a leave and an
// enter at the same place. That must not bring the button's tooltip
// back over the popover (#166).
func TestTooltipStaysAwayAfterOpeningPopover(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	inner := NewButton("Dark", nil)
	inner.Tooltip = "dark"
	var b *Button
	var closePop func()
	b = NewButton("Tone", func() { closePop = b.ShowPopover(inner, window.PopupAbove, nil) })
	b.Tooltip = "tone"
	other := NewLabel("other")
	r.SetContent(Column(newHoverBox(10, 100), b, other))
	r.Frame()
	at := middle(b)
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "tone" {
		t.Fatalf("tooltip before the click: %q", got)
	}
	click(r, at.X, at.Y)
	r.Frame()
	if closePop == nil || len(r.layers) != 1 || r.layers[0].win == nil {
		t.Fatal("no popover in a popup")
	}
	r.pointerMoved(at, window.PointerLeave)
	r.pointerMoved(at, window.PointerEnter)
	r.pointerMoved(gfx.Point{X: at.X + 1, Y: at.Y}, window.PointerMove)
	if got := shownTip(r); got != "" {
		t.Errorf("tooltip over the popover: %q", got)
	}
	// Another widget's tooltip still shows, here one in the popover.
	p := middle(inner)
	r.pointerMoved(p, window.PointerMove)
	if got := shownTip(r); got != "dark" {
		t.Errorf("tooltip in the popover: %q", got)
	}
	closePop()
	r.Frame()
	// The pointer has been off the button, so its tooltip is back.
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "tone" {
		t.Errorf("tooltip after leaving the button: %q", got)
	}
}

// A press of any mouse button hides the tooltip until the pointer has
// left the widget, though the hover changes under a still pointer: here
// an overlay, which mutes no tooltip itself, covers the widget and goes.
func TestTooltipStaysAwayAfterPress(t *testing.T) {
	b := NewButton("Go", nil)
	b.Tooltip = "go"
	r, _ := newTestRoot(t, 300, 300, Column(b, newHoverBox(10, 100)))
	at := middle(b)
	for _, btn := range []window.Button{window.ButtonLeft, window.ButtonRight, window.ButtonMiddle} {
		move(r, 250, 250)
		move(r, at.X, at.Y)
		if got := shownTip(r); got != "go" {
			t.Fatalf("button %v: tooltip before the press: %q", btn, got)
		}
		r.Handle(window.ButtonEvent{Button: btn, Pressed: true, X: at.X, Y: at.Y})
		r.Handle(window.ButtonEvent{Button: btn, X: at.X, Y: at.Y})
		cover := &Layer{Widget: newHoverBox(50, 50), Overlay: true,
			Place: func(Size, Size) gfx.Point { return gfx.Point{X: at.X - 5, Y: at.Y - 5} }}
		r.Push(cover)
		r.Frame()
		if len(r.hover) == 0 || r.hover[0] != cover.Widget {
			t.Fatal("the overlay does not cover the button")
		}
		r.Pop(cover)
		r.Frame()
		move(r, at.X+1, at.Y)
		if got := shownTip(r); got != "" {
			t.Errorf("button %v: tooltip after the press: %q", btn, got)
		}
	}
	// The pointer leaves the window from the widget and comes back.
	r.pointerMoved(at, window.PointerLeave)
	r.pointerMoved(at, window.PointerEnter)
	if got := shownTip(r); got != "go" {
		t.Errorf("tooltip after leaving the window: %q", got)
	}
}

// A menu or popover that opens with no press, from the keyboard say,
// hides the tooltip of the widget under the pointer for as long as the
// pointer stays there.
func TestTooltipStaysAwayAfterPopupOpens(t *testing.T) {
	b := NewButton("Go", nil)
	b.Tooltip = "go"
	r, _ := newTestRoot(t, 300, 300, Column(b, newHoverBox(10, 100)))
	at := middle(b)
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "go" {
		t.Fatalf("tooltip before the menu: %q", got)
	}
	closeMenu := r.PopupMenu([]*MenuItem{{Label: "Item"}}, gfx.Point{X: at.X - 5, Y: at.Y - 5}, nil)
	r.Frame()
	if got := shownTip(r); got != "" {
		t.Errorf("tooltip with the menu open: %q", got)
	}
	closeMenu()
	r.Frame()
	move(r, at.X+1, at.Y)
	if got := shownTip(r); got != "" {
		t.Errorf("tooltip after the menu closed: %q", got)
	}
}

// A tooltip stays away while a menu of its widget is open, also after the
// pointer went into the menu and came back (#169).
func TestTooltipStaysAwayOverOwnMenu(t *testing.T) {
	b := NewButton("Go", nil)
	b.Tooltip = "go"
	r, _ := newTestRoot(t, 300, 300, Column(b, newHoverBox(10, 100)))
	at := middle(b)
	move(r, at.X, at.Y)
	closeMenu := b.ShowPopover(NewLabel("Item"), window.PopupBelow, nil)
	r.Frame()
	move(r, at.X+60, at.Y+55) // into the menu
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "" {
		t.Errorf("tooltip with its menu open: %q", got)
	}
	closeMenu()
	r.Frame()
	move(r, 250, 250)
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "go" {
		t.Errorf("tooltip after the menu closed: %q", got)
	}
}

// A CodeEditor's mark tips keep to the rule of the other tooltips (#169).
func TestCodeTipStaysAwayAfterPress(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta gamma\nsecond line\nthird")
	c.SetDecorations("diag", []CodeDecoration{{Start: 0, End: 5, Style: TextStyle{Underline: true}, Tip: "tip"}})
	r.Frame()
	wr := c.WindowRect()
	at := gfx.Point{}
	for y := wr.Y + 2; y < wr.Y+30 && at == (gfx.Point{}); y += 4 {
		for x := wr.X + 2; x < wr.X+200; x += 4 {
			if move(r, x, y); shownTip(r) == "tip" {
				at = gfx.Point{X: x, Y: y}
				break
			}
		}
	}
	if at == (gfx.Point{}) {
		t.Fatal("no tip over the decoration")
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: at.X, Y: at.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, X: at.X, Y: at.Y})
	r.Frame()
	move(r, at.X+1, at.Y)
	if got := shownTip(r); got != "" {
		t.Errorf("tip after a right click: %q", got)
	}
}

// A press mutes only the tip that was under it: other marks of the
// editor, and other children of a row with a tooltip, keep theirs.
func TestTooltipMuteIsNarrow(t *testing.T) {
	b := NewButton("Go", nil)
	b.Tooltip = "go"
	row := Row(newHoverBox(60, 30), b)
	row.Tooltip = "row"
	r, _ := newTestRoot(t, 300, 300, Column(row))
	at := middle(b)
	bg := gfx.Point{X: row.WindowRect().X + 10, Y: at.Y}
	move(r, bg.X, bg.Y)
	click(r, bg.X, bg.Y)
	move(r, at.X, at.Y)
	if got := shownTip(r); got != "go" {
		t.Errorf("child's tooltip after a press on its row: %q", got)
	}

	c, cr, _ := newTestCode(t, "alpha beta gamma\nsecond line\nthird")
	c.SetDecorations("diag", []CodeDecoration{{Start: 0, End: 5, Style: TextStyle{Underline: true}, Tip: "tip"}})
	cr.Frame()
	wr := c.WindowRect()
	empty := gfx.Point{X: wr.X + 100, Y: wr.Y + wr.H - 5}
	move(cr, empty.X, empty.Y)
	click(cr, empty.X, empty.Y)
	for x := wr.X + 2; x < wr.X+200; x += 4 {
		if move(cr, x, wr.Y+10); shownTip(cr) == "tip" {
			return
		}
	}
	t.Error("no mark tip after a click elsewhere in the editor")
}
