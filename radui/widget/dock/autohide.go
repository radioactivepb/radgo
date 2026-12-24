package dock

import (
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radui/widget"
)

// Auto-hide (Options.AutoHide). Only panels docked outside the center
// hide, and no documents: those are what the user works on, and Escape or
// a click elsewhere would put them away (canHide). An unpinned panel stays in its group in
// the model, listed in node.unpinned, so that pinning puts it back
// exactly and a Layout keeps the place with no further records. The
// group shows its pinned panels only (none: the group takes no room).
// The unpinned ones are tabs on a strip (strip.go) along the node's edge,
// and one at a time slides out in a flyout (flyout.go).

// The sides a strip can be on, in the order F6 and the Dock's children
// take them (the start before the groups, the others after).
var stripSides = [3]Side{Start, End, Bottom}

// hid reports whether panel id of group n is unpinned.
func (n *node) hid(id string) bool { return slices.Contains(n.unpinned, id) }

// pinned returns the panels of group n that it shows, in tab order. The
// result may alias n.panels.
func (n *node) pinned() []string {
	if len(n.unpinned) == 0 {
		return n.panels
	}
	var out []string
	for _, id := range n.panels {
		if !n.hid(id) {
			out = append(out, id)
		}
	}
	return out
}

// hidden reports whether panel id is unpinned.
func (m *model) hidden(id string) bool {
	g := m.group(id)
	return g != nil && g.hid(id)
}

// canHide reports whether panel id may be on a strip while it is in group
// g: not in a floating window, not in the center area, and no document.
func (m *model) canHide(id string, g *node) bool {
	return m.autoHide && g != nil && !m.docs[id] && !m.inCenter(g) && m.floatOf(g) == nil
}

// tidyUnpinned keeps docked group n's unpinned list to its own panels
// that may be there, in tab order.
func (m *model) tidyUnpinned(n *node) {
	var out []string
	if m.autoHide && !m.inCenter(n) {
		for _, id := range n.panels {
			if n.hid(id) && !m.docs[id] {
				out = append(out, id)
			}
		}
	}
	n.unpinned = out
	if len(out) == 0 {
		n.edge = 0
	}
}

// fixEdges gives a strip to every group with unpinned panels and none
// set.
func (m *model) fixEdges() {
	walk(m.root, func(n *node) bool {
		if len(n.unpinned) > 0 && n.edge == 0 {
			n.edge = m.sideOf(n)
		}
		return true
	})
}

// sideOf returns the strip nearest docked group n: the side of the
// center it is on, else the side of the dock its splits put it at.
func (m *model) sideOf(n *node) Side {
	if c := m.centerNode(); c != nil {
		up := map[*node]*node{} // ancestor of the center -> its kid on the way there
		for x := c; x.parent != nil; x = x.parent {
			up[x.parent] = x
		}
		for x := n; x.parent != nil; x = x.parent {
			kid, ok := up[x.parent]
			if !ok {
				continue
			}
			i, j := x.index(), kid.index()
			switch {
			case x.parent.axis == widget.Horizontal && i < j:
				return Start
			case x.parent.axis == widget.Horizontal:
				return End
			case i > j:
				return Bottom
			}
			break // above the center: no strip there
		}
	}
	for x := n; x.parent != nil; x = x.parent {
		i, last := x.index(), len(x.parent.kids)-1
		if x.parent.axis == widget.Horizontal {
			if i == 0 {
				return Start
			}
			if i == last {
				return End
			}
		} else if i == last {
			return Bottom
		}
	}
	return Start
}

// extent returns how far group n's flyout comes out from a strip on
// side: the width (or for Bottom the height) the group, or the nearest
// split around it that has one, was given.
func extent(n *node, side Side) float64 {
	ax := side.axis()
	for ; n.parent != nil; n = n.parent {
		if n.parent.axis == ax && !n.fill && n.size > 0 {
			return n.size
		}
	}
	return DefaultSize
}

// hide unpins those of panels ids that are in the same docked group as
// the first and may hide, and reports whether any was pinned before; none
// when the first may not.
func (m *model) hide(ids []string) bool {
	if len(ids) == 0 {
		return false
	}
	g := m.group(ids[0])
	if !m.canHide(ids[0], g) {
		return false
	}
	at := slices.Index(g.panels, g.sel)
	changed := false
	for _, id := range ids {
		if slices.Contains(g.panels, id) && !g.hid(id) && !m.docs[id] {
			g.unpinned = append(g.unpinned, id)
			changed = true
		}
	}
	if !changed {
		return false
	}
	if g.hid(g.sel) {
		// The next tab is shown, else the one before.
		for k := 1; k < len(g.panels); k++ {
			i := at + k
			if i >= len(g.panels) {
				i = len(g.panels) - 1 - k
			}
			if i >= 0 && !g.hid(g.panels[i]) {
				g.sel = g.panels[i]
				break
			}
		}
	}
	m.normalize()
	return true
}

// unpin puts panel id, in a docked group, on the strip on side edge; a
// group that is on a strip already keeps its side. It reports false for a
// panel that is there or may not be. The caller normalizes.
func (m *model) unpin(id string, edge Side) bool {
	g := m.group(id)
	if !m.canHide(id, g) || g.hid(id) {
		return false
	}
	g.unpinned = append(g.unpinned, id)
	if g.edge == 0 {
		g.edge = edge
	}
	return true
}

// pin puts those of panels ids that are unpinned back in their groups,
// selecting the first of them, and reports whether any was unpinned.
func (m *model) pin(ids []string) bool {
	changed := false
	for _, id := range ids {
		g := m.group(id)
		if g == nil || !g.hid(id) {
			continue
		}
		g.unpinned = slices.DeleteFunc(g.unpinned, func(q string) bool { return q == id })
		if !changed {
			g.sel = id
		}
		changed = true
	}
	if changed {
		m.normalize()
	}
	return changed
}

// onStrip returns the unpinned panels on side's strip, one slice per
// group, in the order of the tree.
func (m *model) onStrip(side Side) [][]string {
	var out [][]string
	walk(m.root, func(n *node) bool {
		if len(n.unpinned) > 0 && n.edge == side {
			out = append(out, n.unpinned)
		}
		return true
	})
	return out
}

// groupIDs returns the pinned panels of panel id's group, or nil.
func (m *model) groupIDs(id string) []string {
	g := m.group(id)
	if g == nil {
		return nil
	}
	return slices.Clone(g.pinned())
}

// stripIDs returns the unpinned panels of panel id's group, id first, or
// nil when id is not unpinned.
func (m *model) stripIDs(id string) []string {
	g := m.group(id)
	if g == nil || !g.hid(id) {
		return nil
	}
	out := []string{id}
	for _, q := range g.unpinned {
		if q != id {
			out = append(out, q)
		}
	}
	return out
}

// AutoHide unpins docked panel id: it leaves its group for a tab on the
// strip along the nearest side of the dock, and slides out from there
// when the user picks it. It reports false for an unknown, closed,
// floating or already auto-hidden panel, for a document and a panel in
// the center (Options.Documents), and without Options.AutoHide.
func (d *Dock) AutoHide(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.AutoHide(id) }); ok {
		return done
	}
	return d.autoHide([]string{id})
}

// AutoHideGroup is AutoHide for panel id and every other panel of its
// group but the documents; on the strip they stay together. It reports
// whether any panel was unpinned.
func (d *Dock) AutoHideGroup(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.AutoHideGroup(id) }); ok {
		return done
	}
	if d.m.group(id) == nil {
		return false
	}
	return d.autoHide(append([]string{id}, d.m.groupIDs(id)...))
}

// autoHide unpins panels ids. Focus that was in one of them goes to its
// strip tab (rebuild).
func (d *Dock) autoHide(ids []string) bool {
	d.touched()
	d.syncSizes()
	if !d.m.hide(ids) {
		return false
	}
	d.rebuild()
	return true
}

// Pin puts auto-hidden panel id back in its group, where it was, as the
// shown tab, and reports whether it was auto-hidden.
func (d *Dock) Pin(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Pin(id) }); ok {
		return done
	}
	d.touched()
	d.syncSizes()
	if !d.m.pin([]string{id}) {
		return false
	}
	d.rebuild()
	return true
}

// PinGroup is Pin for panel id and every other auto-hidden panel of its
// group; id is the shown tab. It reports false when id is not
// auto-hidden.
func (d *Dock) PinGroup(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.PinGroup(id) }); ok {
		return done
	}
	d.touched()
	d.syncSizes()
	if !d.m.pin(d.m.stripIDs(id)) {
		return false
	}
	d.rebuild()
	return true
}

// AutoHidden reports whether panel id is auto-hidden: open, on a strip.
func (d *Dock) AutoHidden(id string) bool {
	if o := d.lentTo(id); o != nil {
		return o.AutoHidden(id)
	}
	return d.m.hidden(id)
}

// autoHideByUser unpins panels ids from a menu, tells the app and leaves
// the focus on the strip tab of the first.
func (d *Dock) autoHideByUser(ids []string) {
	if len(ids) == 0 {
		return
	}
	p := d.panels[ids[0]]
	if p == nil {
		return
	}
	if d.userMove(func() bool { return d.m.hide(ids) }, fmt.Sprintf(d.str("%s auto-hidden"), p.Title)) {
		d.focusStripTab(d.Root(), ids[0])
	}
}

// pinByUser pins panels ids from a menu or the flyout's button, tells
// the app and leaves the focus on the group they are back in, unless it
// stays in the panel's content.
func (d *Dock) pinByUser(ids []string) {
	if len(ids) == 0 {
		return
	}
	p := d.panels[ids[0]]
	if p == nil {
		return
	}
	r := d.Root()
	inContent := r != nil && p.Content != nil && r.Focus() != nil && isIn(r.Focus(), p.Content)
	var was widget.Widget
	if inContent {
		was = r.Focus()
	}
	if !d.userMove(func() bool { return d.m.pin(ids) }, fmt.Sprintf(d.str("%s pinned"), p.Title)) || r == nil {
		return
	}
	switch g := d.groups[d.m.group(ids[0])]; {
	case was != nil && was.WidgetBase().Root() == r:
		r.SetFocus(was)
	case g != nil:
		r.SetFocus(g.tabs)
	}
}

// hideItems returns the group menu's auto-hide items for the group
// shown by g.
func (d *Dock) hideItems(g *groupView) []*widget.MenuItem {
	id := g.n.sel
	if !d.m.canHide(id, g.n) {
		return nil
	}
	items := []*widget.MenuItem{{Label: d.str("Auto-hide"), Action: func() { d.autoHideByUser([]string{id}) }}}
	if slices.ContainsFunc(g.ids, func(q string) bool { return q != id && d.m.canHide(q, g.n) }) {
		items = append(items, &widget.MenuItem{Label: d.str("Auto-hide group"), Action: func() {
			d.autoHideByUser(append([]string{id}, d.m.groupIDs(id)...))
		}})
	}
	return items
}

// stripItems returns the menu of auto-hidden panel id, on its strip tab
// and its flyout.
func (d *Dock) stripItems(id string) []*widget.MenuItem {
	p := d.panels[id]
	if p == nil || !d.m.hidden(id) {
		return nil
	}
	items := d.floatItem(id)
	items = append(items, d.centerItems(id)...)
	items = append(items, d.windowItem(id)...)
	items = append(items, &widget.MenuItem{Label: d.str("Pin"), Action: func() { d.pinByUser([]string{id}) }})
	if len(d.m.stripIDs(id)) > 1 {
		items = append(items, &widget.MenuItem{Label: d.str("Pin group"), Action: func() { d.pinByUser(d.m.stripIDs(id)) }})
	}
	items = append(items, d.linkItems(id)...)
	if !p.NoClose {
		items = append(items, &widget.MenuItem{Separator: true},
			&widget.MenuItem{Label: d.str("Close"), Action: func() { d.closeByUser(id) }})
	}
	return items
}
