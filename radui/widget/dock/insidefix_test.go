package dock

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// overlapping floats b and c inside the window, c over b.
func overlapping(t *testing.T) (*Dock, *widgettest.Harness, *floatWin, *floatWin) {
	t.Helper()
	d, h, _ := insideDock(t, "H([a b c] C [d])", false)
	d.Float("b")
	d.Float("c")
	h.Frame()
	fb, fc := d.m.floatOf(d.m.group("b")), d.m.floatOf(d.m.group("c"))
	d.place(fb, FloatRect{X: 100, Y: 100, Width: 300, Height: 200})
	d.place(fc, FloatRect{X: 200, Y: 150, Width: 300, Height: 200})
	h.Frame()
	return d, h, fb, fc
}

// Tab and Shift+Tab go through every widget of overlapping panels and the
// dock once a round, although the focus raises the panels as it comes.
func TestInsideTabRound(t *testing.T) {
	for _, mods := range []window.Mods{0, window.ModShift} {
		d, h, _, _ := overlapping(t)
		r := h.Root()
		start := widget.Widget(d.groups[d.m.group("a")].tabs)
		r.SetFocus(start)
		h.Frame()
		n := len(r.FocusOrder())
		seen := map[widget.Widget]bool{}
		for range n {
			h.Press(window.KeyTab, mods)
			h.Frame() // raises
			h.Frame()
			if w := r.Focus(); seen[w] {
				t.Fatalf("mods %v: %T again after %d of %d stops", mods, w, len(seen), n)
			} else {
				seen[w] = true
			}
		}
		if r.Focus() != start {
			t.Errorf("mods %v: a round ends on %T", mods, r.Focus())
		}
	}
}

// The focus stays in the dock when the frame that had it goes.
func TestInsideFocusAfterFrame(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	fr := frame(t, d, "b")
	h.Root().SetFocus(fr.bar)
	d.dockAll(fr.fv.f)
	h.Frame()
	if g := d.groups[d.m.group("b")]; h.Root().Focus() != widget.Widget(g.tabs) {
		t.Errorf("docked from the title bar: focus on %T", h.Root().Focus())
	}
	d.Float("b")
	h.Frame()
	fr = frame(t, d, "b")
	h.Root().SetFocus(fr.shut)
	h.Press(window.KeySpace, 0)
	h.Frame()
	if d.Shown("b") {
		t.Fatal("Space on the close button did not close b")
	}
	if g := d.groups[d.m.group("a")]; h.Root().Focus() != widget.Widget(g.tabs) {
		t.Errorf("closed: focus on %T", h.Root().Focus())
	}
}

// A window's size in a layout from another host includes the UI scale.
func TestInsideFromScaledWindow(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	h.Root().SetUIScale(2)
	h.Frame()
	if err := d.SetLayout(Layout{Root: lay(t, "H([a] C [d])"), Floating: []Float{{
		Group: Node{Panels: []string{"b"}}, Window: widget.SavedWindow{Width: 500, Height: 300},
	}}}); err != nil {
		t.Fatal(err)
	}
	h.Frame()
	if r := rectIn(frame(t, d, "b"), d); r.W != 250 || r.H != 150 {
		t.Errorf("a 500 by 300 window at scale 2 is shown at %v", r)
	}
}

// Pressing a covered panel's title bar raises it and still drags it, and
// its group's grip raises it too.
func TestInsideDragCovered(t *testing.T) {
	d, h, fb, fc := overlapping(t)
	dragFrom(h, gfx.Point{X: 120, Y: 110}, gfx.Point{X: 150, Y: 130})
	if d.m.floats[1] != fb || fb.inside.X != 130 || fb.inside.Y != 120 {
		t.Errorf("dragged to %+v, on top %v", fb.inside, d.m.floats[1] == fb)
	}
	d.raise(fc)
	h.Frame()
	p := winCenter(d.groups[d.m.group("b")].grip)
	h.Click(p.X, p.Y)
	if d.m.floats[1] != fb {
		t.Error("a press on the grip did not raise the panel")
	}
}

func TestInsideLimit(t *testing.T) {
	d, _, _ := insideDock(t, "H([a b c] C [d])", false)
	d.lim.floats, d.m.lim.floats = 1, 1
	if !d.Float("a") || d.Float("b") || d.floatItem("b") != nil {
		t.Fatalf("got %s", layStr(d))
	}
	restorable(t, d)
}
