package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// Windows of a Desk are moved by the title and resized by the edges,
// come to the front when used, maximize, close, and do all that from
// the keyboard too.
func TestDesk(t *testing.T) {
	desk := widget.NewDesk()
	h := widgettest.New(t, desk, &widgettest.Options{Width: 800, Height: 600})
	nameA := widget.NewTextField("name")
	a := desk.Open("Alpha", widget.Column(nameA))
	h.Frame()
	pressed := 0
	b := desk.Open("Beta", widget.Column(widget.NewButton("Go", func() { pressed++ }), widget.NewLabel("text")))
	h.Frame()
	top := func() string {
		ws := desk.Windows()
		return ws[len(ws)-1].Title()
	}
	ra, rb := a.Rect(), b.Rect()
	if ra.X != 16 || ra.Y != 16 || rb.X != 40 || rb.Y != 40 || ra.W != 240 || ra.H != 160 || top() != "Beta" {
		t.Fatalf("placed %v and %v, top %s", ra, rb, top())
	}
	if nameA.Focused() {
		t.Error("the back window has the focus")
	}

	// A press on what shows of Alpha raises it.
	h.Click(ra.X+10, ra.Y+ra.H/2)
	h.Frame()
	if top() != "Alpha" {
		t.Fatalf("click on Alpha: top %s", top())
	}
	// Its title bar moves it, and the other stays.
	h.Drag(ra.X+60, ra.Y+16, ra.X+360, ra.Y+216, 6)
	h.Frame()
	if got := a.Rect(); got.X != ra.X+300 || got.Y != ra.Y+200 || got.W != ra.W || b.Rect() != rb {
		t.Fatalf("moved to %v (b %v)", got, b.Rect())
	}
	// Not out of reach.
	h.Drag(a.Rect().X+60, a.Rect().Y+16, -500, -500, 4)
	h.Frame()
	if got := a.Rect(); got.Y != 0 || got.X != 48-got.W {
		t.Errorf("dragged away: %v", got)
	}
	a.SetPlace(gfx.Rect{X: 300, Y: 200, W: 240, H: 160})
	h.Frame()
	// The right bottom corner resizes both ways, the left edge keeps
	// the right one, and there is a smallest size.
	h.Drag(539, 359, 599, 399, 4)
	h.Frame()
	if got := a.Rect(); got != (gfx.Rect{X: 300, Y: 200, W: 300, H: 200}) {
		t.Fatalf("corner: %v", got)
	}
	h.Drag(301, 300, 251, 300, 4)
	h.Frame()
	if got := a.Rect(); got != (gfx.Rect{X: 250, Y: 200, W: 350, H: 200}) {
		t.Fatalf("left edge: %v", got)
	}
	h.Drag(599, 399, 0, 0, 4)
	h.Frame()
	if got := a.Rect(); got.W != 160 || got.H != 80 {
		t.Errorf("smallest: %v", got)
	}
	a.SetPlace(gfx.Rect{X: 300, Y: 200, W: 240, H: 160})
	h.Frame()

	// Maximize by the button and back by a double click on the title.
	// button is the title button named name of the window at r.
	button := func(name string, w *widget.InnerWindow) *widgettest.Element {
		t.Helper()
		r := w.Rect()
		for _, e := range h.FindAll(a11y.RoleButton, name) {
			if c := e.Bounds(); c.X >= r.X && c.X < r.X+r.W && c.Y >= r.Y && c.Y < r.Y+32 {
				return e
			}
		}
		t.Fatalf("no button %s on %s", name, w.Title())
		return nil
	}
	button("Maximize", a).Do(a11y.Click)
	h.Frame()
	if !a.Maximized() || a.Rect() != (gfx.Rect{W: 800, H: 600}) {
		t.Fatalf("maximized: %v %v", a.Maximized(), a.Rect())
	}
	button("Restore", a)
	h.DoubleClick(100, 16)
	h.Frame()
	if a.Maximized() || a.Rect() != (gfx.Rect{X: 300, Y: 200, W: 240, H: 160}) {
		t.Fatalf("restored: %v %v", a.Maximized(), a.Rect())
	}

	// A widget inside works, and using it raises its window.
	h.Find(a11y.RoleButton, "Go").Do(a11y.Click)
	h.Find(a11y.RoleButton, "Go").Focus()
	h.Frame()
	if pressed != 1 || top() != "Beta" {
		t.Fatalf("button: pressed %d, top %s", pressed, top())
	}
	// Ctrl+F6 goes round, the focus with it.
	h.Press(window.KeyF6, window.ModCtrl)
	h.Frame()
	if top() != "Alpha" || !nameA.Focused() {
		t.Fatalf("Ctrl+F6: top %s, focus in Alpha %v", top(), nameA.Focused())
	}
	// Raise takes the focus along.
	b.Raise()
	h.Frame()
	if top() != "Beta" || nameA.Focused() {
		t.Errorf("Raise: top %s, focus still in Alpha %v", top(), nameA.Focused())
	}

	// The frame's keys. Shift+Tab goes from the first widget to it.
	h.Press(window.KeyTab, window.ModShift)
	h.Frame()
	if !b.Focused() {
		t.Fatal("Shift+Tab did not focus the window")
	}
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyDown, window.ModShift)
	h.Frame()
	if got := b.Rect(); got != (gfx.Rect{X: rb.X + 8, Y: rb.Y, W: rb.W, H: rb.H + 8}) {
		t.Errorf("keys: %v from %v", got, rb)
	}
	h.Press(window.KeyEnter, 0)
	h.Frame()
	if !b.Maximized() {
		t.Error("Enter did not maximize")
	}

	// Closing: refused, then done; the focus goes to the next window.
	keep, closed := true, 0
	b.OnClose = func() bool { return !keep }
	b.OnClosed = func() { closed++ }
	h.Press(window.KeyW, window.ModCtrl)
	if len(desk.Windows()) != 2 {
		t.Fatal("closed against OnClose")
	}
	keep = false
	b.SetMaximized(false)
	h.Frame()
	button("Close", b).Do(a11y.Click)
	h.Frame()
	if len(desk.Windows()) != 1 || closed != 1 || !nameA.Focused() {
		t.Errorf("closed: %d left, told %d, focus %v", len(desk.Windows()), closed, nameA.Focused())
	}
	b.Close() // again: nothing
	if a.NoClose() {
		t.Error("NoClose before SetNoClose")
	}
	a.SetNoClose(true)
	h.Frame()
	if !a.NoClose() {
		t.Error("NoClose after SetNoClose(true)")
	}
	for _, n := range h.Tree().Nodes {
		if n.Role == a11y.RoleButton && n.Name == "Close" {
			t.Error("a close button on a window that stays")
		}
	}
}

// Shift+Tab goes through every window of a desk and out of it again,
// though each one comes to the front as the focus enters it.
func TestDeskTabOrder(t *testing.T) {
	desk := widget.NewDesk()
	h := widgettest.New(t, widget.Column(widget.NewButton("outside", nil), desk), &widgettest.Options{Width: 800, Height: 600})
	for _, n := range []string{"A", "B", "C"} {
		desk.Open(n, widget.Column(widget.NewButton("in"+n, nil)))
		h.Frame()
	}
	for _, mods := range []window.Mods{0, window.ModShift} {
		stops := len(h.Root().FocusOrder())
		seen := map[string]bool{}
		for range stops {
			h.Press(window.KeyTab, mods)
			h.Frame()
			seen[h.Focused().Name()] = true
		}
		for _, n := range []string{"outside", "A", "inA", "B", "inB", "C", "inC"} {
			if !seen[n] {
				t.Errorf("Tab with modifiers %v does not reach %s in %d steps", mods, n, stops)
			}
		}
	}
}

// A window of a desk keeps which field had the focus: neither a press on
// its title or its buttons nor the way to another window and back loses
// it.
func TestDeskKeepsField(t *testing.T) {
	desk := widget.NewDesk()
	h := widgettest.New(t, desk, &widgettest.Options{Width: 800, Height: 600})
	a1, a2 := widget.NewTextField("a1"), widget.NewTextField("a2")
	text := widget.NewLabel("text")
	a := desk.Open("A", widget.Column(a1, a2, text))
	h.Frame()
	b1 := widget.NewTextField("b1")
	b := desk.Open("B", b1)
	a.SetPlace(gfx.Rect{X: 10, Y: 10, W: 300, H: 200})
	b.SetPlace(gfx.Rect{X: 400, Y: 10, W: 300, H: 200})
	empty := desk.Open("C", widget.NewLabel("nothing to type"))
	empty.SetPlace(gfx.Rect{X: 10, Y: 300, W: 300, H: 200})
	h.Frame()
	want := func(w widget.Widget, after string) {
		t.Helper()
		h.Frame()
		if !w.WidgetBase().Focused() {
			t.Errorf("after %s the focus is on %v", after, h.Focused())
		}
	}
	want(empty, "opening a window without fields")
	a2.Focus()
	want(a2, "Focus")
	h.Drag(60, 26, 70, 36, 3)
	want(a2, "moving the window by its title")
	a.SetPlace(gfx.Rect{X: 10, Y: 10, W: 300, H: 200})
	h.Frame()
	h.Click(20, 200)
	want(a2, "a press on nothing in the window")
	h.DoubleClick(60, 26)
	want(a2, "maximizing by the title")
	h.DoubleClick(60, 26)
	h.Frame()
	r := a.Rect()
	h.Click(r.X+r.W-2*26, r.Y+16)
	want(a2, "maximizing by the button")
	if !a.Maximized() {
		t.Error("the button did nothing")
	}
	a.SetMaximized(false)
	h.Frame()
	h.Press(window.KeyF6, window.ModCtrl)
	want(b1, "Ctrl+F6")
	h.Press(window.KeyF6, window.ModCtrl|window.ModShift)
	want(a2, "Ctrl+Shift+F6 back")
	h.Click(460, 26)
	want(b1, "a press on the other title")
	h.Click(60, 26)
	want(a2, "a press on the first title")
	h.Click(60, 316)
	want(empty, "a press on the title of a window without fields")
	a2.SetDisabled(true)
	h.Click(60, 26)
	want(a1, "the field was disabled")
}
