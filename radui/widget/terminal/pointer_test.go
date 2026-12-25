package terminal

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// osc22 is the sequence by which a program asks for a pointer shape.
func osc22(name string) string { return "\x1b]22;" + name + "\x07" }

// TestPointerShape: the pointer takes the shape of OSC 22 at once while
// it rests over the terminal, and unknown names leave the View's own
// (#393).
func TestPointerShape(t *testing.T) {
	v, h, p := newViewH(t)
	h.Move(100, 100)
	check := func(out string, want window.Cursor) {
		t.Helper()
		feed(t, h, p, v, out)
		if got := h.Cursor(); got != want {
			t.Errorf("after %q: cursor %v, want %v", out, got, want)
		}
	}
	check("x", window.CursorText)
	check(osc22("pointer"), window.CursorPointer)
	check(osc22("left_ptr"), window.CursorText)
	check(osc22("wait"), window.CursorWait)
	check(osc22(""), window.CursorText)
	check(osc22("default"), window.CursorDefault)
	check(osc22(strings.Repeat("a", 60)), window.CursorText)
	check(osc22("none"), window.CursorHidden)
	// The stack, and a reset.
	check(osc22("=help"), window.CursorHelp)
	check(osc22(">wait"), window.CursorWait)
	check(osc22("<"), window.CursorHelp)
	check("\x1bc", window.CursorText)
	// The alternate screen has a shape of its own: what a full-screen
	// program leaves behind does not stay over the shell.
	check(osc22("wait")+"\x1b[?1049h", window.CursorText)
	check(osc22("none"), window.CursorHidden)
	check("\x1b[?1049l", window.CursorWait)

	// The program's shape is also shown while it takes the mouse,
	// where the View's own is the arrow.
	check("\x1b[?1000h\x1b[?1006h", window.CursorWait)
	check(osc22(""), window.CursorDefault)
	check(osc22("pointer"), window.CursorPointer)
	h.Move(120, 100)
	if got := h.Cursor(); got != window.CursorPointer {
		t.Errorf("after a move: cursor %v", got)
	}

	// Queries say which names the View can show.
	p.take(t, 0)
	want := "\x1b]22;1,0,1,pointer\x07"
	feed(t, h, p, v, osc22("?help,left_ptr,none,__current__"))
	if got := p.take(t, len(want)); got != want {
		t.Errorf("query answered %q, want %q", got, want)
	}

	// The program's shape and mouse end with it.
	p.w.Close()
	for i := 0; i < 2000 && !v.exitd; i++ {
		time.Sleep(time.Millisecond)
		h.Frame()
	}
	if got := h.Cursor(); !v.exitd || got != window.CursorText {
		t.Errorf("after the end (%v): cursor %v", v.exitd, got)
	}
}

// TestPointerShapeOwn: links, selecting and the scroll bar keep their
// shapes (#393).
func TestPointerShapeOwn(t *testing.T) {
	v, h, p := newViewH(t)
	is := func(what string, want window.Cursor) {
		t.Helper()
		if got := h.Cursor(); got != want {
			t.Errorf("%s: cursor %v, want %v", what, got, want)
		}
	}
	feed(t, h, p, v, strings.Repeat("line\r\n", 100)+"\x1b]8;;http://example.com/\x07link\x1b]8;;\x07"+osc22("wait"))
	cx, cy := v.Screen().Cursor()
	r := v.c.cellRect(v.Screen().LastLine()-int64(v.c.rows)+1+int64(cy), cx-3)
	lx, ly := r.X+r.W/2, r.Y+r.H/2

	h.Move(lx, ly)
	is("over a link", window.CursorWait)
	h.KeyDown(window.KeyLeftCtrl, window.ModPrimary)
	is("over a link with Primary", window.CursorPointer)
	feed(t, h, p, v, osc22("help"))
	is("a new shape, over a link with Primary", window.CursorPointer)
	h.KeyUp(window.KeyLeftCtrl, 0)
	is("Primary let go", window.CursorHelp)

	// Selecting.
	h.MouseDown(window.ButtonLeft, 100, 100)
	is("pressed to select", window.CursorText)
	h.Move(200, 120)
	is("selecting", window.CursorText)
	feed(t, h, p, v, osc22("wait"))
	is("a new shape while selecting", window.CursorText)
	h.MouseUp(window.ButtonLeft, 200, 120)
	is("selected", window.CursorWait)

	// The scroll bar, hovered and dragged.
	barX := 500.0 - 3
	h.Move(barX, 250)
	is("over the bar", window.CursorDefault)
	feed(t, h, p, v, osc22("help"))
	is("a new shape over the bar", window.CursorDefault)
	h.MouseDown(window.ButtonLeft, barX, 250)
	h.Move(100, 100)
	feed(t, h, p, v, osc22("wait"))
	is("dragging the bar over the grid", window.CursorDefault)
	h.MouseUp(window.ButtonLeft, 100, 100)
	is("the bar let go over the grid", window.CursorWait)
	v.c.setFollow(true)
	h.Frame()

	// With the program taking the mouse, Shift still selects, and a
	// link with Primary keeps the arrow it has then, only on the link.
	feed(t, h, p, v, "\x1b[?1000h\x1b[?1006h")
	h.Move(lx, ly)
	h.KeyDown(window.KeyLeftCtrl, window.ModPrimary)
	is("a link while the program takes the mouse", window.CursorDefault)
	h.Move(lx+200, ly-50)
	is("off the link with Primary still held", window.CursorWait)
	h.KeyUp(window.KeyLeftCtrl, 0)
	h.KeyDown(window.KeyLeftShift, window.ModShift)
	h.MouseDown(window.ButtonLeft, 100, 100)
	is("Shift selecting", window.CursorDefault)
	h.MouseUp(window.ButtonLeft, 200, 100)
	h.KeyUp(window.KeyLeftShift, 0)
	is("after Shift selecting", window.CursorWait)
	// A press the program takes leaves its shape.
	h.MouseDown(window.ButtonLeft, 100, 100)
	is("a press for the program", window.CursorWait)
	feed(t, h, p, v, osc22("help"))
	is("a new shape during that press", window.CursorHelp)
	h.MouseUp(window.ButtonLeft, 100, 100)
}

// TestPointerShapeTwoViews: each View has its own shape (#393).
func TestPointerShapeTwoViews(t *testing.T) {
	a, b := NewView(nil), NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, widget.Row(a, b), &widgettest.Options{Width: 600, Height: 300, Theme: th})
	pa, pb := newPipeRW(), newPipeRW()
	a.Attach(pa)
	b.Attach(pb)
	t.Cleanup(func() { a.Close(); b.Close() })
	h.Frame()
	mid := func(v *View) (float64, float64) {
		r := v.WindowRect()
		return r.X + r.W/2, r.Y + r.H/2
	}
	is := func(what string, want window.Cursor) {
		t.Helper()
		if got := h.Cursor(); got != want {
			t.Errorf("%s: cursor %v, want %v", what, got, want)
		}
	}
	h.Move(mid(a))
	feed(t, h, pb, b, osc22("wait"))
	is("the other asked", window.CursorText)
	feed(t, h, pa, a, osc22("help"))
	is("this one asked", window.CursorHelp)
	h.Move(mid(b))
	is("moved to the other", window.CursorWait)
	feed(t, h, pa, a, osc22("pointer"))
	is("the one left asked", window.CursorWait)
	h.Move(mid(a))
	is("moved back", window.CursorPointer)
}
