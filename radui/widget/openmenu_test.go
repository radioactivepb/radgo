package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func labels(names ...string) (items []*MenuItem) {
	for _, n := range names {
		items = append(items, &MenuItem{Label: n})
	}
	return items
}

// The highlight and an open submenu stay with their items when a menu's items
// change while it is open (#690).
func TestMenuSetItems(t *testing.T) {
	for _, popups := range []bool{true, false} {
		r, host, _ := newPopupRoot(t)
		host.fail = !popups
		r.SetContent(NewLabel("content"))
		r.Frame()
		picked, closed := "", 0
		list := func(sub []*MenuItem, names ...string) []*MenuItem {
			items := labels(names...)
			for _, it := range items {
				it.Action = func() { picked = it.Label }
				if it.Label == "Models" {
					it.Submenu = sub
				}
			}
			return items
		}
		mu := r.ShowMenu(list(labels("loading"), "New", "Models", "Quit"), gfx.Rect{X: 20, Y: 20, W: 60, H: 20}, window.PopupBelow, func() { closed++ })
		r.Frame()
		m := mu.m
		press(r, window.KeyDown, 0)
		press(r, window.KeyDown, 0)
		press(r, window.KeyRight, 0) // opens the submenu, on "loading"
		r.Frame()
		if m.child == nil || m.child.hover != 0 {
			t.Fatalf("popups %v: no submenu", popups)
		}
		sub, subH, menuH := m.child, m.child.rect.H, m.rect.H

		mu.SetItems(list(labels("a", "b", "loading", "c"), "New", "Open", "Open recent", "Models", "Quit"))
		if m.child != sub || m.childAt != 3 || m.hover != 3 {
			t.Fatalf("popups %v: submenu kept %v at %d, highlight %d, want 3", popups, m.child == sub, m.childAt, m.hover)
		}
		if len(sub.items) != 4 || sub.hover != 2 || r.Focus() != Widget(sub) {
			t.Errorf("popups %v: submenu has %d items, highlight %d, focus %v", popups, len(sub.items), sub.hover, r.Focus() == Widget(sub))
		}
		r.Frame()
		r.Frame()
		if !(sub.rect.H > subH) || !(m.rect.H > menuH) {
			t.Errorf("popups %v: heights %v and %v, were %v and %v", popups, m.rect.H, sub.rect.H, menuH, subH)
		}
		if a, row := sub.layer.Anchor, m.WindowRect().Y+m.rowY[3]-menuPad; a.Y != row {
			t.Errorf("popups %v: the submenu hangs from y %v, its row is at %v", popups, a.Y, row)
		}

		// Its item goes: so does the submenu, and the keyboard comes back.
		mu.SetItems(list(nil, "New", "Quit"))
		r.Frame()
		if m.child != nil || len(r.layers) != 1 || m.hover != -1 || r.Focus() != Widget(m) {
			t.Errorf("popups %v: submenu %v, %d layers, highlight %d, focus %v", popups, m.child != nil, len(r.layers), m.hover, r.Focus() == Widget(m))
		}
		press(r, window.KeyUp, 0)
		mu.SetItems(list(nil, "New", "Help", "Quit"))
		press(r, window.KeyEnter, 0) // before the next frame
		if picked != "Quit" || closed != 1 || mu.Open() {
			t.Errorf("popups %v: picked %q, closed %d times, open %v", popups, picked, closed, mu.Open())
		}
		mu.SetItems(labels("x"))
		mu.Close()
		if closed != 1 || len(r.layers) != 0 {
			t.Errorf("popups %v: a closed menu: closed %d times, %d layers", popups, closed, len(r.layers))
		}
	}
}

// What can't be chosen any more isn't highlighted, a changed slice counts as
// new items, and a menu may become empty.
func TestMenuSetItemsLosesHighlight(t *testing.T) {
	r, _, _ := newPopupRoot(t)
	r.SetContent(NewLabel("content"))
	r.Frame()
	items := labels("a", "b", "c")
	mu := r.ShowMenu(items, gfx.Rect{X: 20, Y: 20}, window.PopupBelow, nil)
	r.Frame()
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	items[0], items[1] = items[1], items[0]
	mu.SetItems(items)
	if mu.m.hover != 0 {
		t.Errorf("highlight %d after b moved to the top, want 0", mu.m.hover)
	}
	items[0].Disabled = true
	mu.SetItems(append([]*MenuItem{nil}, items...))
	if mu.m.hover != -1 || len(mu.m.items) != 3 {
		t.Errorf("highlight %d of %d items, want none of 3", mu.m.hover, len(mu.m.items))
	}
	mu.SetItems(nil)
	r.Frame()
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if !mu.Open() {
		t.Error("the empty menu closed")
	}
}

func TestFindItem(t *testing.T) {
	items := labels("x", "same", "y", "z", "same")
	for _, tc := range []struct {
		old      *MenuItem
		at, want int
	}{{nil, 0, -1}, {items[3], 0, 3}, {&MenuItem{Label: "same"}, 0, 1}, {&MenuItem{Label: "same"}, 3, 4}, {&MenuItem{Label: "no"}, 1, -1}} {
		if got := findItem(items, tc.old, tc.at); got != tc.want {
			t.Errorf("findItem(%v, %d) = %d, want %d", tc.old, tc.at, got, tc.want)
		}
	}
}
