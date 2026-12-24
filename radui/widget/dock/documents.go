package dock

import (
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
)

// Documents (Options.Documents) and panels added while the Dock runs.
//
// In the model the center area is the node marked center: an empty one
// shows the placeholder, and with Documents it may hold panels, or be
// split into groups. A split inside it shares the room between its
// areas, and the node stays in the tree as a split of its own, even
// inside a split of the same axis, so the area keeps its bounds.

// ErrBadPanel: AddPanel refuses the panel: it is nil, its ID is empty or
// over MaxIDLen bytes, or the Dock already has a panel with that ID.
var ErrBadPanel = errors.New("dock: bad panel")

// inCenter reports whether docked node n is the center area or in it.
func (m *model) inCenter(n *node) bool {
	for ; n != nil; n = n.parent {
		if n.center {
			return true
		}
	}
	return false
}

// centerLeaf returns the group of the center area used last, else its
// first; the area of an empty center. The model has a center.
func (m *model) centerLeaf() *node {
	if g := m.group(m.recent); g != nil && g.float == nil && m.inCenter(g) {
		return g
	}
	n := m.centerNode()
	for !n.leaf() {
		n = n.kids[0]
	}
	return n
}

// appendCenter puts panel id, which is in no group, last in the center
// group used last, leaving that group's selection.
func (m *model) appendCenter(id string) {
	g := m.centerLeaf()
	g.panels = append(g.panels, id)
	fixSel(g)
}

// centerLeaves returns the center area's groups that hold panels, in
// tree order.
func (m *model) centerLeaves() []*node {
	var out []*node
	if c := m.centerNode(); c != nil {
		walk(c, func(n *node) bool {
			if n.leaf() && len(n.panels) > 0 {
				out = append(out, n)
			}
			return true
		})
	}
	return out
}

// anchorNode returns the docked area a place next to panel id (or
// centerID) is beside: for a place in the center area (inside) only a
// group of the area, else the area as a whole for a panel that is in it
// by now. It returns nil when the panel is not docked.
func (m *model) anchorNode(id string, inside bool) *node {
	g := m.dockedLeaf(id)
	switch {
	case g == nil:
		return nil
	case inside:
		if id == centerID || !m.inCenter(g) {
			return nil
		}
		return g
	case m.inCenter(g):
		return m.centerNode()
	}
	return g
}

// splitAt puts panel id in a new group on side of docked area t: within
// the center area when t is in it (beside the whole area when t is the
// area's own node and inside is false).
func (m *model) splitAt(id string, t *node, side Side, size float64, inside bool) *node {
	if m.inCenter(t) && (inside || !t.center) {
		return m.splitInside(id, t, side)
	}
	return m.splitBeside(id, t, side, size)
}

// splitInside puts panel id in a new group on side of t, a node of the
// center area, sharing t's room with it.
func (m *model) splitInside(id string, t *node, side Side) *node {
	n := &node{panels: []string{id}, sel: id, fill: true}
	ax := side.axis()
	switch {
	case t.center && !t.leaf() && t.axis == ax: // a new first or last area
		n.size = meanShare(t)
		if side.before() {
			t.kids = slices.Insert(t.kids, 0, n)
		} else {
			t.kids = append(t.kids, n)
		}
		n.parent = t
		return n
	case !t.center && t.parent.axis == ax:
		if t.fill { // half of t's share each
			t.size = t.share() / 2
			n.size = t.size
		} else {
			n.size = meanShare(t.parent)
		}
		k := t.index()
		if !side.before() {
			k++
		}
		t.parent.kids = slices.Insert(t.parent.kids, k, n)
		n.parent = t.parent
		return n
	}
	// A new split takes t's place, and its role as the center area.
	s := &node{axis: ax, size: t.size, fill: t.fill, parent: t.parent, center: t.center}
	if t.parent != nil {
		t.parent.kids[t.index()] = s
	} else {
		m.root = s
	}
	t.size, t.fill, t.center = 0, true, false
	if side.before() {
		s.kids = []*node{n, t}
	} else {
		s.kids = []*node{t, n}
	}
	n.parent, t.parent = s, s
	return n
}

// meanShare returns the mean share of split n's Fill areas, which a new
// one gets to be as large as they are.
func meanShare(n *node) float64 {
	sum, k := 0.0, 0
	for _, kk := range n.kids {
		if kk.fill {
			sum += kk.share()
			k++
		}
	}
	if k == 0 {
		return 0
	}
	return sum / float64(k)
}

// canFloat reports whether the tree may get another floating window.
func (m *model) canFloat() bool {
	return m.lim.floats == 0 || len(m.floats) < m.lim.floats && m.count() < m.lim.nodes
}

// count returns how many nodes the tree and the floats hold.
func (m *model) count() int {
	n := len(m.floats)
	walk(m.root, func(*node) bool { n++; return true })
	return n
}

// allows reports whether a move to t keeps the tree within the limits,
// so that the layout it makes can be restored. It errs on the safe side:
// it does not count what leaves the tree.
func (m *model) allows(t target) bool {
	if m.lim.depth == 0 || t.side == Tab {
		return true
	}
	if m.count()+2 > m.lim.nodes {
		return false
	}
	ax := t.side.axis()
	n := t.group
	switch {
	case n == nil: // along the dock's edge
		n = m.root
		if !n.leaf() && n.axis == ax && !n.center {
			return true
		}
	case m.inCenter(n) && (t.inside || !n.center):
		if n.center && !n.leaf() && n.axis == ax || !n.center && n.parent.axis == ax {
			return true
		}
	case n.parent != nil && n.parent.axis == ax:
		return true
	}
	depth := 0
	for p := n; p != nil; p = p.parent {
		depth++
	}
	return depth+height(n) <= m.lim.depth
}

// height returns how many nodes deep n's subtree is.
func height(n *node) int {
	h := 0
	for _, k := range n.kids {
		h = max(h, height(k))
	}
	return h + 1
}

// moveToCenter moves panel id into the center group used last and
// reports whether it did: false for a panel already docked in the area.
func (m *model) moveToCenter(id string) bool {
	if !m.tabbed || !m.known[id] {
		return false
	}
	if g := m.group(id); g != nil && g.float == nil && m.inCenter(g) {
		return false
	}
	g := m.centerLeaf()
	return m.drop([]string{id}, id, target{group: g, side: Tab, index: slices.Index(g.panels, g.sel) + 1, inside: true})
}

// add takes a new panel, closed until open.
func (m *model) add(id string, doc bool) {
	m.ids = append(m.ids, id)
	m.known[id] = true
	m.closed[id] = true
	if doc {
		m.docs[id] = true
	}
}

// open puts the added panel id in the dock: a document in the center,
// another panel where the default layout puts it, else at the dock's
// End.
func (m *model) open(id string) {
	delete(m.closed, id)
	m.restore(id, place{})
}

// forget removes panel id and everything kept about it.
func (m *model) forget(id string) {
	m.remove(id)
	m.ids = slices.DeleteFunc(m.ids, func(s string) bool { return s == id })
	delete(m.known, id)
	delete(m.docs, id)
	delete(m.closed, id)
	delete(m.last, id)
	delete(m.home, id)
}

// inLayoutCenter reports whether the center area of the Layout tree n
// holds panel id.
func inLayoutCenter(n *Node, id string) bool {
	has := func(n *Node) bool {
		return !walkLayout(n, func(n *Node) bool { return len(n.Children) > 0 || !slices.Contains(n.Panels, id) })
	}
	return !walkLayout(n, func(n *Node) bool { return !n.Center || !has(n) })
}

// isDoc reports whether p is a document of this Dock.
func (d *Dock) isDoc(p *Panel) bool { return p != nil && d.m.docs[p.ID] }

// register adds p, closed, to the Dock's panels. With panels that come
// while the Dock runs their number has no bound, so from then on (and
// with Documents from New) the user's moves stay within the layout
// limits.
func (d *Dock) register(p *Panel) {
	d.m.lim = d.lim
	d.panels[p.ID] = p
	d.order = append(d.order, p)
	d.m.add(p.ID, p.Document && d.opt.Documents)
}

// AddPanel adds p to the Dock while it runs and opens it, selected: a
// Document as a tab after the shown one in the center group used last,
// another panel where the default layout puts its ID, else at the dock's
// End. It returns an error wrapping ErrBadPanel for a nil panel, an
// empty or too long ID, or one the Dock has already (look with Panel,
// and Show it). The Dock keeps p. It does not call OnChange.
//
// Experimental: new in 0.6.
func (d *Dock) AddPanel(p *Panel) error {
	switch {
	case p == nil:
		return fmt.Errorf("%w: nil", ErrBadPanel)
	case p.ID == "" || len(p.ID) > MaxIDLen:
		return fmt.Errorf("%w: ID %q is empty or too long", ErrBadPanel, p.ID)
	case d.panels[p.ID] != nil:
		return fmt.Errorf("%w: ID %q repeated", ErrBadPanel, p.ID)
	}
	d.syncSizes()
	d.register(p)
	d.m.open(p.ID)
	d.activate(p.ID)
	d.rebuild()
	return nil
}

// RemovePanel closes panel id and takes it out of the Dock, without
// asking its OnClose, and reports whether the Dock had it. A panel
// given to New can be removed too. It does not call OnChange.
//
// To ask before closing a document with unsaved changes, have its
// OnClose show the question and return false, and call RemovePanel when
// the user says to close.
//
// Experimental: new in 0.6.
func (d *Dock) RemovePanel(id string) bool {
	p := d.panels[id]
	if p == nil {
		return false
	}
	g := d.m.group(id)
	refocus := d.keepFocus(id)
	d.syncSizes()
	d.m.forget(id)
	delete(d.panels, id)
	d.order = slices.DeleteFunc(d.order, func(q *Panel) bool { return q == p })
	delete(d.lastWin, id)
	// The next one in its group is the one used now.
	if g != nil && len(g.panels) > 0 {
		if d.active == id {
			d.active = g.sel
		}
		if d.m.recent == id {
			d.m.recent = g.sel
		}
	}
	d.rebuild()
	refocus()
	return true
}

// keepFocus returns a function that, after panel id has left the Dock,
// puts the focus the shown panel's group had on what is there instead:
// the group's tabs, else another center group or the placeholder, else
// the first area that can take it (F6 works only from inside the Dock).
func (d *Dock) keepFocus(id string) func() {
	g := d.m.group(id)
	gv := d.groups[g]
	if !d.opt.Documents || gv == nil || g.sel != id {
		return func() {}
	}
	r := gv.Root()
	if r == nil || r.Focus() == nil || !isIn(r.Focus(), gv) {
		return func() {}
	}
	return func() {
		if nv := d.groups[g]; nv != nil && nv.Root() == r {
			r.SetFocus(nv.tabs)
			return
		}
		if d.Root() != r {
			return // its floating window is gone
		}
		if nv := d.groups[d.m.centerLeaf()]; nv != nil {
			r.SetFocus(nv.tabs)
			return
		}
		if c := d.opt.Center; c != nil && c.WidgetBase().Root() == r {
			if f := firstFocusable(c); f != nil {
				r.SetFocus(f)
				return
			}
		}
		if as := d.areas(); len(as) > 0 {
			r.SetFocus(as[0].to)
		}
	}
}

// coveredFocus returns a function that, after a rebuild took focused
// widget f out of the Dock's Root r, focuses the tabs of the group that
// covers it: the one of the panel f is in, whose tab is no longer the
// shown one, or the center group that replaced the placeholder. The
// focus would be lost else, and F6 with it.
func (d *Dock) coveredFocus(r *widget.Root, f widget.Widget) func() {
	if !d.opt.Documents || r == nil || f == nil {
		return func() {}
	}
	id, center := "", d.opt.Center != nil && isIn(f, d.opt.Center)
	for _, p := range d.order {
		if p.Content != nil && isIn(f, p.Content) {
			id = p.ID
		}
	}
	return func() {
		n := d.m.group(id)
		if center {
			n = d.m.centerLeaf()
		}
		if g := d.groups[n]; g != nil && g.Root() == r {
			r.SetFocus(g.tabs)
		}
	}
}

// MoveToCenter puts panel id, shown or closed, in the center group used
// last, and reports whether it moved: false without Options.Documents,
// for an unknown panel and for one already docked in the center. Move
// with a side beside a panel in the center splits the center area.
//
// Experimental: new in 0.6.
func (d *Dock) MoveToCenter(id string) bool {
	d.syncSizes()
	if !d.m.moveToCenter(id) {
		return false
	}
	d.activate(id)
	d.rebuild()
	return true
}

// SetModified shows or hides the unsaved-changes dot on panel id's tab.
//
// Experimental: new in 0.6.
func (d *Dock) SetModified(id string, on bool) {
	p := d.panels[id]
	if p == nil || p.Modified == on {
		return
	}
	p.Modified = on
	for _, g := range d.groups {
		if i := slices.Index(g.n.panels, id); i >= 0 {
			g.tabs.SetModified(i, on)
		}
	}
}

// ActiveDocument returns the ID of the document the user works in, for
// commands such as Save: the one with the focus, else the one focused,
// selected, opened or moved last, else the first shown; "" when no
// document is open or without Options.Documents.
//
// Experimental: new in 0.6.
func (d *Dock) ActiveDocument() string {
	if !d.opt.Documents {
		return ""
	}
	if r := d.Root(); r != nil {
		for _, g := range d.groups {
			if g.Root() == r {
				d.noteFocus(g)
			}
		}
	}
	if g := d.m.group(d.active); g != nil && d.isDoc(d.panels[d.active]) {
		if d.isDoc(d.panels[g.sel]) {
			return g.sel
		}
		return d.active
	}
	groups := d.m.centerLeaves()
	walk(d.m.root, func(n *node) bool {
		if n.leaf() {
			groups = append(groups, n)
		}
		return true
	})
	for _, f := range d.m.floats {
		groups = append(groups, f.group)
	}
	for _, g := range groups {
		if d.isDoc(d.panels[g.sel]) {
			return g.sel
		}
	}
	return ""
}

// activate notes panel id, which is shown, as the one used last.
func (d *Dock) activate(id string) {
	g := d.m.group(id)
	if g == nil || !d.opt.Documents {
		return
	}
	if g.float == nil && d.m.inCenter(g) {
		d.m.recent = id
	}
	if d.isDoc(d.panels[id]) {
		d.active = id
	}
}

// noteFocus notes g's shown panel as the one used last while the focus
// is in g in the active window. Groups call it as they are painted: a
// widget is painted again when it gains the focus, and its ancestors
// with it.
func (d *Dock) noteFocus(g *groupView) {
	r := g.Root()
	if r == nil || r.Focus() == nil || !isIn(r.Focus(), g) {
		return
	}
	if w := r.Window(); w == nil || w.Focused() {
		d.activate(g.n.sel)
	}
}

// placeholder returns the widget of an empty center area:
// Options.Center, else with Documents an empty one.
func (d *Dock) placeholder() widget.Widget {
	if d.opt.Center != nil || !d.opt.Documents {
		return d.opt.Center
	}
	if d.blank == nil {
		d.blank = widget.NewSpacer()
	}
	return d.blank
}

// create adds the panels l's groups name that the Dock does not have, as
// Options.NewPanel makes them. l passed check.
func (d *Dock) create(l *Layout) error {
	var ids []string
	seen := map[string]bool{}
	find := func(n *Node) bool {
		for _, id := range n.Panels {
			if d.panels[id] == nil && !seen[id] && id != "" && len(id) <= MaxIDLen {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		return len(ids) <= d.lim.panels
	}
	walkLayout(&l.Root, find)
	for i := range l.Floating {
		walkLayout(&l.Floating[i].Group, find)
	}
	if len(ids) > d.lim.panels {
		return fmt.Errorf("%w: more than %d new panels", ErrTooLarge, d.lim.panels)
	}
	for _, id := range ids {
		p := d.opt.NewPanel(id)
		if p == nil {
			continue
		}
		if p.ID != id {
			panic(fmt.Sprintf("dock: NewPanel(%q) returned a Panel with ID %q", id, p.ID))
		}
		d.register(p)
	}
	return nil
}

// removeByUser removes document p, whose OnClose let it close.
func (d *Dock) removeByUser(p *Panel) {
	d.RemovePanel(p.ID)
	d.changed()
	if r := d.Root(); r != nil {
		r.Announce(fmt.Sprintf(d.str("%s closed"), p.Title), a11y.Polite)
	}
}

// centerItems returns the group menu's commands for the center area, for
// panel id.
func (d *Dock) centerItems(id string) []*widget.MenuItem {
	g := d.m.group(id)
	p := d.panels[id]
	if !d.opt.Documents || g == nil || p == nil {
		return nil
	}
	item := func(label, moved string, fn func() bool) *widget.MenuItem {
		return &widget.MenuItem{Label: d.str(label), Action: func() {
			d.userMove(func() bool {
				if !fn() {
					return false
				}
				d.activate(id)
				return true
			}, fmt.Sprintf(d.str(moved), p.Title))
		}}
	}
	if g.float != nil || !d.m.inCenter(g) {
		return []*widget.MenuItem{item("Move to Center", "%s moved to the center", func() bool { return d.m.moveToCenter(id) })}
	}
	var items []*widget.MenuItem
	if len(g.panels) > 1 {
		for _, s := range []struct {
			side  Side
			label string
		}{{End, "Split to End"}, {Bottom, "Split to Bottom"}} {
			if d.m.allows(target{group: g, side: s.side, inside: true}) {
				items = append(items, item(s.label, "%s moved to a new group", func() bool { return d.m.move(id, id, s.side) }))
			}
		}
	}
	if gs := d.m.centerLeaves(); len(gs) > 1 {
		next := gs[(slices.Index(gs, g)+1)%len(gs)].sel
		items = append(items, item("Move to Next Group", "%s moved to the next group", func() bool { return d.m.move(id, next, Tab) }))
	}
	return items
}
