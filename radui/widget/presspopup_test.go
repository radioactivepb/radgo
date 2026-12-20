package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// TestPressClosesItsPopup is issue #88: a press on a menu popup's
// shadow margin (the 20 pixels around the menu, which belong to the
// popup's surface and lie over the menu bar below a menu bar menu)
// dismisses the menu, closing the surface the press went to. Its
// release never comes: KWin keeps the pointer focus on the gone surface
// while the button is held and drops the release, and the backends drop
// events for closed popups. The Root then counted the button as held for
// good, so the next press's capture outlived its release and every
// later click, menu items included, went to that one widget. Here the
// release is left out as on KWin; Tab presses in between are the
// keyboard-only part of the report, where nothing looked wrong.
func TestPressClosesItsPopup(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	var got []string
	act := func(s string) func() { return func() { got = append(got, s) } }
	bar := NewMenuBar().
		AddMenu("File", &MenuItem{Label: "Open", Action: act("open")}).
		AddMenu("Edit", &MenuItem{Label: "Find", Action: act("find")})
	btn := NewButton("Button", act("button"))
	r.SetContent(Column(bar, btn, NewTextField("field")))
	r.Frame()

	title := func(i int) gfx.Point {
		wr := bar.WindowRect()
		return gfx.Point{X: wr.X + (bar.x[i]+bar.x[i+1])/2, Y: wr.Y + wr.H/2}
	}
	click := func(from *Layer, p gfx.Point) {
		r.pointerMoved(p, window.PointerMove)
		r.buttonOn(from, p, window.ButtonLeft, true)
		r.buttonOn(from, p, window.ButtonLeft, false)
		r.Frame()
	}
	menuItem := func() (*Layer, gfx.Point) {
		t.Helper()
		if len(r.layers) != 1 || r.layers[0].win == nil {
			t.Fatalf("%d layers, want one menu in a popup", len(r.layers))
		}
		l := r.layers[0]
		m := l.Widget.(*menu)
		wr := m.WindowRect()
		return l, gfx.Point{X: wr.X + 20, Y: wr.Y + (m.rowY[0]+m.rowY[1])/2}
	}

	click(nil, title(0)) // File opens
	// Over the Edit title, the open menu slides to Edit.
	r.pointerMoved(title(1), window.PointerMove)
	r.Frame()
	l, _ := menuItem()
	if bar.open != 1 {
		t.Fatalf("menu %d open, want Edit", bar.open)
	}
	// The press that closes it again: on the Edit title as the user sees
	// it, but inside the Edit popup's top margin, so it arrives on the
	// popup.
	mr := l.Widget.WidgetBase().WindowRect()
	p := gfx.Point{X: title(1).X, Y: mr.Y - 5}
	pop := l.win.(*popupHost)
	if !contains(gfx.Rect{X: float64(pop.x), Y: float64(pop.y), W: float64(pop.w), H: float64(pop.h)}, p) || contains(mr, p) ||
		!contains(bar.WindowRect(), p) {
		t.Fatalf("press %v is not in the popup's margin (menu %v, popup %d,%d %dx%d) over the bar %v",
			p, mr, pop.x, pop.y, pop.w, pop.h, bar.WindowRect())
	}
	r.pointerMoved(p, window.PointerMove)
	r.buttonOn(l, p, window.ButtonLeft, true)
	r.Frame()
	if len(r.layers) != 0 || !pop.closed {
		t.Fatalf("the press outside the menu left %d layers (popup closed %v)", len(r.layers), pop.closed)
	}
	// No release: it went to the closed popup.

	for range 5 {
		r.Handle(window.KeyEvent{Key: window.KeyTab, Pressed: true})
		r.Handle(window.KeyEvent{Key: window.KeyTab})
		r.Frame()
	}

	click(nil, title(1)) // Edit opens
	l, item := menuItem()
	click(l, item) // Find
	if len(r.layers) != 0 {
		t.Errorf("clicking a menu item left %d layers open", len(r.layers))
	}
	bw := btn.WindowRect()
	click(nil, gfx.Point{X: bw.X + bw.W/2, Y: bw.Y + bw.H/2})
	if want := []string{"find", "button"}; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("actions %q, want %q", got, want)
	}
	if r.capture != nil || r.buttons != 0 {
		t.Errorf("after the clicks: capture %T, %d buttons held", r.capture, r.buttons)
	}
}

// TestPressClosesItsPopupCapture: a press on a submenu's margin over its
// parent menu goes to the parent menu, which captures the pointer; a move
// over another item of the parent closes the submenu, the popup the
// press went to. The capture ends there with a PointerCancel, and the
// next click works.
func TestPressClosesItsPopupCapture(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	var got []string
	act := func(s string) func() { return func() { got = append(got, s) } }
	items := []*MenuItem{
		{Label: "One", Action: act("one")},
		{Label: "More", Submenu: []*MenuItem{{Label: "Deep", Action: act("deep")}}},
		{Label: "Three", Action: act("three")},
	}
	btn := NewButton("Button", act("button"))
	r.SetContent(Column(NewLabel("content"), btn))
	r.Frame()
	r.PopupMenuAt(items, gfx.Rect{X: 100, Y: 20, W: 60, H: 20}, window.PopupBelow, nil)
	r.Frame()
	m := r.layers[0].Widget.(*menu)
	row := func(m *menu, i int) gfx.Point {
		wr := m.WindowRect()
		return gfx.Point{X: wr.X + 20, Y: wr.Y + (m.rowY[i]+m.rowY[i+1])/2}
	}
	r.pointerMoved(row(m, 1), window.PointerMove) // opens the submenu
	r.Frame()
	if len(r.layers) != 2 || r.layers[1].win == nil {
		t.Fatal("no submenu popup")
	}
	sub := r.layers[1]
	sr := sub.Widget.WidgetBase().WindowRect()
	// The submenu's left margin lies over the parent menu's right part.
	p := gfx.Point{X: sr.X - 5, Y: row(m, 1).Y}
	sp := sub.win.(*popupHost)
	if !contains(m.WindowRect(), p) || contains(sr, p) ||
		!contains(gfx.Rect{X: float64(sp.x), Y: float64(sp.y), W: float64(sp.w), H: float64(sp.h)}, p) {
		t.Fatalf("press %v is not in the submenu popup's margin over the parent menu %v", p, m.WindowRect())
	}
	r.pointerMoved(p, window.PointerMove)
	if len(r.layers) != 2 || r.layers[1] != sub {
		t.Fatal("the submenu closed on the move to its margin")
	}
	r.buttonOn(sub, p, window.ButtonLeft, true)
	if r.capture != Widget(m) {
		t.Fatalf("capture %T, want the parent menu", r.capture)
	}
	// Dragging (still on the submenu's surface) to another item of the
	// parent closes the submenu.
	r.pointerMoved(gfx.Point{X: p.X, Y: row(m, 2).Y}, window.PointerMove)
	r.Frame()
	if len(r.layers) != 1 {
		t.Fatalf("%d layers, want the submenu closed", len(r.layers))
	}
	if r.capture != nil || r.buttons != 0 {
		t.Fatalf("submenu closed during the press: capture %T, %d buttons held", r.capture, r.buttons)
	}
	r.pointerMoved(row(m, 0), window.PointerMove)
	r.buttonOn(r.layers[0], row(m, 0), window.ButtonLeft, true)
	r.buttonOn(r.layers[0], row(m, 0), window.ButtonLeft, false)
	r.Frame()
	if len(got) != 1 || got[0] != "one" {
		t.Errorf("actions %q, want [one]", got)
	}
}
