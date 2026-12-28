package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Menu is a popup menu that Root.ShowMenu opened. Its items can change while
// it is open. Use it on the UI goroutine.
//
// Experimental: new in 1.2.
type Menu struct {
	m    *menu
	root *Root
}

// ShowMenu is PopupMenuAt for a menu whose items may change while it is open,
// such as a list that is still being fetched.
//
// Experimental: new in 1.2.
func (r *Root) ShowMenu(items []*MenuItem, anchor gfx.Rect, side window.PopupSide, onClose func()) *Menu {
	return &Menu{m: r.pushMenu(nil, items, anchor, side, onClose), root: r}
}

// Close closes the menu and its submenus. On a closed menu it does nothing.
func (m *Menu) Close() { m.m.onDone() }

// Open reports whether the menu is still open.
func (m *Menu) Open() bool { return m.root.hasLayer(m.m.layer) }

// SetItems replaces the menu's items; on a closed menu it does nothing.
//
// The highlight and an open submenu stay with their item: the same *MenuItem,
// or else the item with the same Label, the nearest to the old place if there
// are several. Where that is gone, can't be chosen any more or has no Submenu,
// the highlight goes and the submenu closes. The items of open submenus change
// the same way. The menu takes the size of the new items and stays beside
// what it was opened from.
func (m *Menu) SetItems(items []*MenuItem) {
	if !m.Open() {
		return
	}
	m.m.setItems(menuItems(items))
	m.root.Layout()
}

// setItems shows other items in an open menu. The caller lays it out.
func (m *menu) setItems(items []*MenuItem) {
	hover := findItem(items, m.hoverItem, m.hover)
	if hover >= 0 && (items[hover].Disabled || items[hover].Separator) {
		hover = -1
	}
	if c := m.child; c != nil {
		i := findItem(items, m.childItem, m.childAt)
		var sub []*MenuItem
		if i >= 0 && !items[i].Disabled {
			sub = menuItems(items[i].Submenu)
		}
		if len(sub) == 0 {
			m.closeChild()
		} else {
			m.childAt, m.childItem = i, items[i]
			c.layer.moved = true // its row may be elsewhere from now on
			c.setItems(sub)
		}
	}
	m.items = items
	m.hover, m.hoverItem = hover, nil
	if hover >= 0 {
		m.hoverItem = items[hover]
		m.reveal = true
	}
	// These are of the old items until the menu is laid out.
	m.rowY, m.lays, m.keys = m.rowY[:0], m.lays[:0], m.keys[:0]
	m.Relayout()
	m.Invalidate()
	m.accessChanged()
}

// findItem returns where old, which was at index at, is in items: the item
// itself or the nearest one with its label. It returns -1 if there is none.
func findItem(items []*MenuItem, old *MenuItem, at int) int {
	if old == nil {
		return -1
	}
	if i := slices.Index(items, old); i >= 0 {
		return i
	}
	best := -1
	for i, it := range items {
		if it.Label == old.Label && it.Separator == old.Separator && (best < 0 || abs(i-at) < abs(best-at)) {
			best = i
		}
	}
	return best
}
