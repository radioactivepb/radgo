package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Clicking a submenu's own item ("Encoding ›") must open the submenu,
// not crash or close; clicking an entry in it then runs the action.
func TestSubmenuClick(t *testing.T) {
	for _, popups := range []bool{true, false} {
		r, host, _ := newPopupRoot(t)
		host.fail = !popups
		var picked string
		bar := NewMenuBar().AddMenu("File",
			&MenuItem{Label: "One", Action: func() { picked = "one" }},
			&MenuItem{Label: "Encoding", Submenu: []*MenuItem{
				{Label: "UTF-8", Action: func() { picked = "utf8" }},
				{Label: "UTF-16", Action: func() { picked = "utf16" }},
			}},
		)
		r.SetContent(Column(bar, Grow(NewLabel("content"), 1)))
		r.Frame()
		click := func(p gfx.Point) {
			r.pointerMoved(p, window.PointerMove)
			r.button(p, window.ButtonLeft, true)
			r.button(p, window.ButtonLeft, false)
			r.Frame()
		}
		item := func(m *menu, i int) gfx.Point {
			wr := m.WindowRect()
			return gfx.Point{X: wr.X + 20, Y: wr.Y + (m.rowY[i]+m.rowY[i+1])/2}
		}
		click(gfx.Point{X: bar.x[0] + 5, Y: 5})
		if len(r.layers) != 1 {
			t.Fatalf("popups %v: File menu not open (%d layers)", popups, len(r.layers))
		}
		m := r.layers[0].Widget.(*menu)
		click(item(m, 1)) // hover opens it, the click must keep it
		if len(r.layers) != 2 {
			t.Fatalf("popups %v: after clicking Encoding, %d layers", popups, len(r.layers))
		}
		sub := r.layers[1].Widget.(*menu)
		click(item(sub, 1))
		if picked != "utf16" || len(r.layers) != 0 {
			t.Errorf("popups %v: picked %q, %d layers", popups, picked, len(r.layers))
		}
	}
}

// A menu added while another is open has no place in the bar until the
// next Measure; Left/Right in the open menu must not step onto it
// (bughunt W4: index out of range).
func TestMenuBarAddWhileOpen(t *testing.T) {
	b := NewMenuBar()
	b.InWindow = true
	b.AddMenu("File", &MenuItem{Label: "Open"})
	b.AddMenu("Edit", &MenuItem{Label: "Copy"})
	r, _ := newTestRoot(t, 600, 400, Column(b, NewLabel("x")))
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	b.openMenu(0)
	b.AddMenu("Help", &MenuItem{Label: "About"})
	press(r, window.KeyLeft, 0)
	if b.open != 1 {
		t.Errorf("Left from File opened %d, want 1 (Edit)", b.open)
	}
	b.openMenu(2) // not laid out yet: ignored
	if b.open != 1 {
		t.Errorf("openMenu on an unmeasured title: open %d", b.open)
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	press(r, window.KeyRight, 0)
	if b.open != 2 {
		t.Errorf("after a frame, Right from Edit opened %d, want 2 (Help)", b.open)
	}
}
