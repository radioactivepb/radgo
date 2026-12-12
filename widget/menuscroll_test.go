package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
)

// Issue #56: a menu taller than the room it has scrolls, so its last
// items can be reached by keyboard, wheel and the scroll arrows.

func tallMenu(n int, picked *string) []*MenuItem {
	items := make([]*MenuItem, n)
	for i := range items {
		label := fmt.Sprintf("Item %d", i+1)
		items[i] = &MenuItem{Label: label, Action: func() { *picked = label }}
	}
	return items
}

// menuRowVisible reports whether row i lies wholly inside the menu's
// view band, and so is drawn and can be clicked.
func menuRowVisible(m *menu, i int) bool {
	top, vh := m.view()
	return m.rowY[i] >= top-1e-9 && m.rowY[i+1] <= top+vh+1e-9
}

// openTallMenu opens a 30-item menu near the bottom right of a short
// root at scale 1.5, drawn inside the window.
func openTallMenu(t *testing.T) (*Root, *menu, *string) {
	t.Helper()
	host := newTestHost(400, 220)
	host.scale = 1.5
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(NewLabel("content"))
	r.Frame()
	picked := new(string)
	r.PopupMenu(tallMenu(30, picked), gfx.Point{X: 300, Y: 200}, nil)
	r.Frame()
	m, ok := r.Focus().(*menu)
	if !ok {
		t.Fatal("menu has no focus")
	}
	return r, m, picked
}

func TestMenuScrollsInWindow(t *testing.T) {
	r, m, picked := openTallMenu(t)
	wr := m.WindowRect()
	if wr.Y < 0 || wr.Y+wr.H > 220 {
		t.Fatalf("menu at %v is not inside the 220-high window", wr)
	}
	if !m.scrolling {
		t.Fatal("30-item menu in a 220-high window does not scroll")
	}
	if menuRowVisible(m, 29) {
		t.Fatal("last row visible before scrolling")
	}
	snapshot(t, r, "menu-scroll-top")

	// End reaches the last item and shows it.
	press(r, window.KeyEnd, 0)
	if m.hover != 29 || !menuRowVisible(m, 29) {
		t.Fatalf("after End: hover %d, last row visible %v", m.hover, menuRowVisible(m, 29))
	}
	if m.scroll != m.maxScroll() {
		t.Errorf("after End: scroll %v, want the end %v", m.scroll, m.maxScroll())
	}
	r.Frame()
	snapshot(t, r, "menu-scroll-end")
	press(r, window.KeyHome, 0)
	if m.hover != 0 || m.scroll != 0 {
		t.Fatalf("after Home: hover %d scroll %v", m.hover, m.scroll)
	}
	// Down keeps every highlighted item in view, to the last.
	for i := 1; i < 30; i++ {
		press(r, window.KeyDown, 0)
		if m.hover != i || !menuRowVisible(m, i) {
			t.Fatalf("Down %d: hover %d, row visible %v", i, m.hover, menuRowVisible(m, i))
		}
	}
	// Down from the last wraps to the first, scrolled back to the top.
	press(r, window.KeyDown, 0)
	if m.hover != 0 || !menuRowVisible(m, 0) {
		t.Fatalf("Down past the end: hover %d, visible %v", m.hover, menuRowVisible(m, 0))
	}
	// Page Down walks the list in view-sized steps and stops at the end.
	last := 0
	for k := 0; k < 30 && m.hover != 29; k++ {
		press(r, window.KeyPageDown, 0)
		if m.hover <= last || !menuRowVisible(m, m.hover) {
			t.Fatalf("Page Down: hover %d after %d, visible %v", m.hover, last, menuRowVisible(m, m.hover))
		}
		last = m.hover
	}
	if m.hover != 29 {
		t.Fatalf("Page Down never reached the last item (hover %d)", m.hover)
	}
	press(r, window.KeyPageUp, 0)
	if m.hover >= 29 || !menuRowVisible(m, m.hover) {
		t.Fatalf("Page Up: hover %d visible %v", m.hover, menuRowVisible(m, m.hover))
	}
	// Enter on the last item chooses it.
	press(r, window.KeyEnd, 0)
	press(r, window.KeyEnter, 0)
	if *picked != "Item 30" {
		t.Fatalf("picked %q, want Item 30", *picked)
	}
}

func TestMenuWheelScroll(t *testing.T) {
	r, m, picked := openTallMenu(t)
	wr := m.WindowRect()
	cx := wr.X + wr.W/2
	cy := wr.Y + wr.H/2
	move(r, cx, cy)
	for k := 0; k < 60 && m.scroll < m.maxScroll(); k++ {
		r.Handle(window.ScrollEvent{X: cx, Y: cy, DY: 1})
	}
	r.Frame()
	if m.scroll != m.maxScroll() || !menuRowVisible(m, 29) {
		t.Fatalf("wheel: scroll %v of %v, last row visible %v", m.scroll, m.maxScroll(), menuRowVisible(m, 29))
	}
	// The hover follows the row now under the still pointer.
	if i := m.itemAt(gfx.Point{X: cx - wr.X, Y: cy - wr.Y}); i < 0 || m.hover != i {
		t.Errorf("after wheel: hover %d, row under pointer %d", m.hover, i)
	}
	// Click the last row.
	wr = m.WindowRect()
	click(r, cx, wr.Y+(m.rowY[29]+m.rowY[30])/2)
	if *picked != "Item 30" {
		t.Fatalf("clicked %q, want Item 30", *picked)
	}
}

func TestMenuScrollArrows(t *testing.T) {
	r, m, _ := openTallMenu(t)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	wr := m.WindowRect()
	// The arrows are not items: a click there chooses nothing.
	down := gfx.Point{X: wr.X + wr.W/2, Y: wr.Y + wr.H - menuPad - menuArrowH/2}
	if i := m.itemAt(gfx.Point{X: down.X - wr.X, Y: down.Y - wr.Y}); i != -1 {
		t.Fatalf("item %d under the down arrow", i)
	}
	// Resting on the down arrow scrolls to the end.
	move(r, down.X, down.Y)
	for k := 0; k < 500 && m.scroll < m.maxScroll(); k++ {
		now = now.Add(50 * time.Millisecond)
		r.Frame()
	}
	if m.scroll != m.maxScroll() {
		t.Fatalf("down arrow scrolled to %v of %v", m.scroll, m.maxScroll())
	}
	// Moving off it stops; the up arrow scrolls back.
	up := gfx.Point{X: down.X, Y: wr.Y + menuPad + menuArrowH/2}
	move(r, up.X, up.Y)
	for k := 0; k < 500 && m.scroll > 0; k++ {
		now = now.Add(50 * time.Millisecond)
		r.Frame()
	}
	if m.scroll != 0 {
		t.Fatalf("up arrow scrolled to %v", m.scroll)
	}
	move(r, wr.X+wr.W/2, wr.Y+wr.H/2)
	if m.autoDir != 0 || m.autoCancel != nil {
		t.Error("arrow scrolling did not stop when the pointer left it")
	}
}

// A menu that fits does not scroll and shows no arrows.
func TestMenuShortNoScroll(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("x"))
	var picked string
	r.PopupMenu(tallMenu(3, &picked), gfx.Point{X: 10, Y: 10}, nil)
	r.Frame()
	m := r.Focus().(*menu)
	if m.scrolling || m.rowY[0] != menuPad {
		t.Fatalf("short menu scrolling %v, first row at %v", m.scrolling, m.rowY[0])
	}
	press(r, window.KeyEnd, 0)
	press(r, window.KeyPageUp, 0)
	if m.hover != 0 || m.scroll != 0 {
		t.Fatalf("hover %d scroll %v", m.hover, m.scroll)
	}
}

// A native popup that the desktop makes shorter than asked (Wayland's
// resize adjustment, the screen cap on macOS) lays the menu out at the
// popup's size, and the menu scrolls.
func TestMenuNativePopupShrunk(t *testing.T) {
	log := &[]string{}
	host := &popupHost{testHost: newTestHost(300, 200), log: log, name: "main"}
	host.scale = 1.5
	r := NewRoot(host, testTheme(t, Light))
	r.newPopup = func(parent popupWindow, o window.PopupOptions) (popupWindow, error) {
		p := &popupHost{testHost: newTestHost(1, 1), margin: o.Margin, parent: parent.(*popupHost), log: log, name: "menu"}
		p.scale = 1.5
		// A 400-high screen; the popup is cut to it as a compositor
		// with AdjustResizeY does.
		h := min(o.Height, 400)
		x, y := window.PlacePopup(o.Anchor, o.Side, float64(o.Width), float64(h), gfx.Rect{W: 1000, H: 400})
		p.x, p.y = int(x)-p.margin, int(y)-p.margin
		p.w, p.h = o.Width+2*p.margin, h+2*p.margin
		return p, nil
	}
	r.SetContent(NewLabel("content"))
	r.Frame()
	var picked string
	r.PopupMenuAt(tallMenu(30, &picked), gfx.Rect{X: 40, Y: 180, W: 60, H: 20}, window.PopupBelow, nil)
	r.Frame()
	l := r.layers[0]
	if l.win == nil {
		t.Fatal("menu has no popup")
	}
	m := l.Widget.(*menu)
	if h := m.WindowRect().H; h != 400 {
		t.Fatalf("menu %v high in a 400-high popup", h)
	}
	if !m.scrolling {
		t.Fatal("shrunk popup menu does not scroll")
	}
	press(r, window.KeyEnd, 0)
	if m.hover != 29 || !menuRowVisible(m, 29) {
		t.Fatalf("after End: hover %d visible %v", m.hover, menuRowVisible(m, 29))
	}
	r.Frame()
	if !l.pdirty && l.win.(*popupHost).presents < 2 {
		t.Error("popup not repainted after scrolling")
	}
	press(r, window.KeyEnter, 0)
	if picked != "Item 30" {
		t.Fatalf("picked %q", picked)
	}
}

// A dropdown with many options opens a scrolling menu.
func TestDropdownTallScrolls(t *testing.T) {
	opts := make([]string, 25)
	for i := range opts {
		opts[i] = fmt.Sprintf("Option %d", i+1)
	}
	got := -1
	d := NewDropdown(opts, 0, func(i int) { got = i })
	r, host := newTestRoot(t, 300, 200, Column(d))
	host.scale = 1.5
	r.Frame()
	d.Focus()
	press(r, window.KeySpace, 0)
	r.Frame()
	m, ok := r.Focus().(*menu)
	if !ok {
		t.Fatal("dropdown menu did not open")
	}
	if wr := m.WindowRect(); wr.Y < 0 || wr.Y+wr.H > 200 || !m.scrolling {
		t.Fatalf("dropdown menu at %v, scrolling %v", wr, m.scrolling)
	}
	press(r, window.KeyEnd, 0)
	if !menuRowVisible(m, 24) {
		t.Fatal("last option not scrolled into view")
	}
	press(r, window.KeyEnter, 0)
	if got != 24 {
		t.Fatalf("picked %d, want 24", got)
	}
}
