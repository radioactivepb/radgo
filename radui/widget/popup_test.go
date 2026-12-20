package widget

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// popupHost is an offscreen host whose popups are offscreen too, placed
// on a 1000×800 screen with the window at its top left.
type popupHost struct {
	*testHost
	x, y   int
	margin int
	parent *popupHost
	closed bool
	log    *[]string
	name   string
	fail   bool
}

func (h *popupHost) Position() (int, int) { return h.x, h.y }
func (h *popupHost) Margin() int          { return h.margin }
func (h *popupHost) Closed() bool         { return h.closed }
func (h *popupHost) Close() {
	if !h.closed {
		h.closed = true
		*h.log = append(*h.log, "close "+h.name)
	}
}
func (h *popupHost) Reposition(a gfx.Rect, side window.PopupSide, w, hh int) bool {
	h.place(a, side, w, hh)
	return true
}
func (h *popupHost) place(a gfx.Rect, side window.PopupSide, w, hh int) {
	x, y := window.PlacePopup(a, side, float64(w), float64(hh), gfx.Rect{W: 1000, H: 800})
	h.x, h.y = int(x)-h.margin, int(y)-h.margin
	h.w, h.h = w+2*h.margin, hh+2*h.margin
}

func newPopupRoot(t *testing.T) (*Root, *popupHost, *[]string) {
	log := &[]string{}
	host := &popupHost{testHost: newTestHost(300, 200), log: log, name: "main"}
	r := NewRoot(host, testTheme(t, Light))
	n := 0
	r.newPopup = func(parent popupWindow, o window.PopupOptions) (popupWindow, error) {
		if host.fail {
			return nil, errors.New("no popups")
		}
		n++
		p := &popupHost{testHost: newTestHost(1, 1), margin: o.Margin, parent: parent.(*popupHost), log: log,
			name: []string{"", "menu", "sub", "third"}[min(n, 3)]}
		p.place(o.Anchor, o.Side, o.Width, o.Height)
		*log = append(*log, "open "+p.name+" on "+p.parent.name)
		return p, nil
	}
	return r, host, log
}

func TestPopupLayers(t *testing.T) {
	r, host, log := newPopupRoot(t)
	r.SetContent(NewLabel("content"))
	r.Frame()
	var picked string
	items := []*MenuItem{
		{Label: "One", Action: func() { picked = "one" }},
		{Label: "More", Submenu: []*MenuItem{{Label: "Deep", Action: func() { picked = "deep" }}}},
	}
	// Anchored at the window's bottom edge: the popup goes below it,
	// outside the window, where a menu drawn inside would have to move.
	closeMenu := r.PopupMenuAt(items, gfx.Rect{X: 40, Y: 180, W: 60, H: 20}, window.PopupBelow, nil)
	r.Frame()
	if len(r.layers) != 1 || r.layers[0].win == nil {
		t.Fatal("menu has no popup")
	}
	l := r.layers[0]
	pop := l.win.(*popupHost)
	m := l.Widget.(*menu)
	mr := m.WindowRect()
	if mr.X != 40 || mr.Y != 200 {
		t.Errorf("menu at %v, want its top left at 40,200 under the anchor", mr)
	}
	if !l.grab {
		t.Error("menu popup does not grab")
	}
	if pop.presents != 1 {
		t.Errorf("popup presented %d times, want 1", pop.presents)
	}
	// Its pixels are in the popup, not the window.
	bg := r.theme.Window
	if c := pop.fb.At(popupMargin+10, popupMargin+10); c == (gfx.Color{}) || c == bg {
		t.Errorf("popup pixel %v: menu not painted", c)
	}

	// Hovering the menu repaints the popup only.
	mainPresents := host.presents
	item := func(m *menu, i int) gfx.Point {
		wr := m.WindowRect()
		return gfx.Point{X: wr.X + 20, Y: wr.Y + (m.rowY[i]+m.rowY[i+1])/2}
	}
	r.pointerMoved(item(m, 0), window.PointerMove)
	r.Frame()
	if host.presents != mainPresents {
		t.Error("hovering a popup menu repainted the window")
	}
	if pop.presents != 2 {
		t.Errorf("popup presents %d after hover, want 2", pop.presents)
	}

	// The submenu's popup belongs to the menu's.
	r.pointerMoved(item(m, 1), window.PointerMove)
	r.Frame()
	if len(r.layers) != 2 || r.layers[1].win == nil {
		t.Fatal("no submenu popup")
	}
	sub := r.layers[1].win.(*popupHost)
	if sub.parent != pop {
		t.Errorf("submenu popup belongs to %s", sub.parent.name)
	}
	if sr := r.layers[1].Widget.WidgetBase().WindowRect(); sr.X < mr.X+mr.W-8 {
		t.Errorf("submenu at %v, not right of the menu %v", sr, mr)
	}
	// Closing the menu closes the submenu's popup first.
	closeMenu()
	want := []string{"open menu on main", "open sub on menu", "close sub", "close menu"}
	if len(*log) != len(want) {
		t.Fatalf("log %q, want %q", *log, want)
	}
	for i := range want {
		if (*log)[i] != want[i] {
			t.Fatalf("log %q, want %q", *log, want)
		}
	}
	if picked != "" {
		t.Errorf("picked %q", picked)
	}

	// Without popups the menu is drawn inside the window, flipped
	// above the anchor.
	host.fail = true
	r.PopupMenuAt(items, gfx.Rect{X: 40, Y: 150, W: 60, H: 20}, window.PopupBelow, nil)
	r.Frame()
	l = r.layers[0]
	if l.win != nil || l.native {
		t.Fatal("popup despite the factory failing")
	}
	if mr := l.Widget.WidgetBase().WindowRect(); mr.Y+mr.H > 150 {
		t.Errorf("in-window menu at %v, want it above the anchor", mr)
	}
}
