package dock

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/widget"
)

// The model is the Dock's layout as a tree of nodes, without widgets:
// the moves, the clean-up after each, and the conversion from and to a
// Layout. The Dock builds its widgets from it (dock.go).

// node is an area: a tab group (no kids) or a split (kids).
type node struct {
	parent *node
	axis   widget.Axis
	kids   []*node
	panels []string // panel IDs in tab order
	sel    string   // the shown panel; always one of panels when there are any
	center bool
	size   float64 // along parent.axis: logical pixels, or a weight for fill
	fill   bool
	// unpinned are the panels of a docked group that are on an
	// auto-hide strip, in tab order, and edge the strip's side; edge is
	// zero when there are none (autohide.go).
	unpinned []string
	edge     Side
}

func (n *node) leaf() bool { return len(n.kids) == 0 }

// share returns a Fill area's share of its split's free room: 1 when it
// has no size, as widget.Pane counts it.
func (n *node) share() float64 {
	if n.size <= 0 {
		return 1
	}
	return n.size
}

// index returns n's place among its parent's kids.
func (n *node) index() int { return slices.Index(n.parent.kids, n) }

// top returns the root of n's tree.
func (n *node) top() *node {
	for n.parent != nil {
		n = n.parent
	}
	return n
}

// floatWin is a floating window: its tree of areas and its placement.
type floatWin struct {
	root   *node
	win    widget.SavedWindow
	inside FloatRect // its place when drawn inside the window
	seq    int       // the order the windows were made in
	// active is the panel last put in the window or selected there,
	// which names the window; "" or a panel that left means the first
	// group's.
	active string
}

// title returns the ID of the panel that names the window.
func (f *floatWin) title() string {
	if slices.Contains(panelsIn(f.root), f.active) {
		return f.active
	}
	id := ""
	walk(f.root, func(n *node) bool {
		if n.leaf() {
			id = n.sel
		}
		return id == ""
	})
	return id
}

// panelsIn returns the panel IDs in n's tree, in tree order.
func panelsIn(n *node) []string {
	var ids []string
	walk(n, func(n *node) bool {
		ids = append(ids, n.panels...)
		return true
	})
	return ids
}

// floatOf returns the floating window that n is in, or nil for a docked
// area (and for a nil n).
func (m *model) floatOf(n *node) *floatWin {
	if n == nil {
		return nil
	}
	t := n.top()
	if t == m.root {
		return nil
	}
	for _, f := range m.floats {
		if f.root == t {
			return f
		}
	}
	return nil
}

// centerID names the center in a place.
const centerID = "\x00center"

// place is where a panel was before it was closed or floated, to put it
// back there.
type place struct {
	with       string // a panel it shared a group with
	index      int    // its tab index there
	beside     string // else the first panel (or centerID) of the area next to it
	besideLast string // and the area's last
	side       Side   // where it was relative to that area
	size       float64
	float      bool               // it was floating
	center     bool               // it was docked in the center area (Options.Documents)
	win        widget.SavedWindow // the floating window, when float and alone
	inside     FloatRect          // and its place inside the window
	edge       Side               // the strip it was on; zero when it was pinned
}

// maxSize caps a node's size, so a damaged layout cannot ask for an
// absurd number of pixels.
const maxSize = 1 << 20

type model struct {
	ids      []string // every panel, in the order New got them
	known    map[string]bool
	center   bool // the dock has a center area
	noFloat  bool // floating groups are docked instead
	autoHide bool // panels may be unpinned; else they are pinned
	// keepSel: a panel a layout leaves out does not take its group's
	// selection (a linked Dock: the panel may leave again).
	keepSel bool
	// The center area takes panels (Options.Documents): its node may
	// hold them, or be split, and docs are the panels that live there.
	tabbed bool
	docs   map[string]bool
	recent string // a panel of the center group used last

	root   *node
	floats []*floatWin
	closed map[string]bool
	last   map[string]place // where a closed panel was
	home   map[string]place // where a floating panel was docked
	def    *Layout          // where panels go that a layout leaves out
	seq    int              // the last floating window's
	lim    limits           // what a move may not go over
}

// addFloat adds floating window f on top of the others.
func (m *model) addFloat(f *floatWin) {
	m.seq++
	f.seq = m.seq
	m.floats = append(m.floats, f)
}

func newModel(ids []string, center bool) *model {
	m := &model{
		ids:    ids,
		known:  make(map[string]bool, len(ids)),
		center: center,
		docs:   map[string]bool{},
		closed: map[string]bool{},
		last:   map[string]place{},
		home:   map[string]place{},
		lim:    (*Options)(nil).limits(),
	}
	for _, id := range ids {
		m.known[id] = true
	}
	m.root = &node{}
	m.normalize()
	return m
}

// walk calls fn for n and every node under it, parents first, until fn
// returns false.
func walk(n *node, fn func(*node) bool) bool {
	if !fn(n) {
		return false
	}
	for _, k := range n.kids {
		if !walk(k, fn) {
			return false
		}
	}
	return true
}

// group returns the group that holds panel id, docked or floating, or
// nil when it is closed or unknown.
func (m *model) group(id string) *node {
	var g *node
	find := func(n *node) bool {
		if n.leaf() && slices.Contains(n.panels, id) {
			g = n
			return false
		}
		return true
	}
	if walk(m.root, find) {
		for _, f := range m.floats {
			if !walk(f.root, find) {
				break
			}
		}
	}
	return g
}

// centerNode returns the center's node, or nil.
func (m *model) centerNode() *node {
	var c *node
	walk(m.root, func(n *node) bool {
		if n.center {
			c = n
			return false
		}
		return true
	})
	return c
}

// shown reports whether panel id is docked or floating.
func (m *model) shown(id string) bool { return m.group(id) != nil }

// groups returns every docked group, in tree order.
func (m *model) groups() []*node {
	var gs []*node
	walk(m.root, func(n *node) bool {
		if n.leaf() && (len(n.panels) > 0 || n.center) {
			gs = append(gs, n)
		}
		return true
	})
	return gs
}

// placeOf returns where panel id is, for putting it back there after
// it and the panels of batch leave: a panel of its group that stays, or
// else one that leaves with it, and the area next to its group, for
// when that panel is gone.
func (m *model) placeOf(id string, batch []string) place {
	g := m.group(id)
	if g == nil {
		return place{}
	}
	p := place{center: m.inCenter(g)}
	if g.hid(id) {
		p.edge = g.edge
	}
	if f := m.floatOf(g); f != nil {
		p.float, p.win, p.inside = true, f.win, f.inside
	}
	var rest, with []string
	idx, widx := 0, 0
	for _, q := range g.panels {
		switch {
		case q == id:
			idx, widx = len(rest), len(with)
		case !slices.Contains(batch, q):
			rest = append(rest, q)
		default:
			with = append(with, q)
		}
	}
	switch {
	case len(rest) > 0:
		p.with, p.index = g.sel, idx
		if !slices.Contains(rest, p.with) {
			p.with = rest[min(idx, len(rest)-1)]
		}
	case len(with) > 0:
		// The whole group leaves: id goes back beside the first of
		// them to come back.
		p.with, p.index = with[min(widx, len(with)-1)], widx
	}
	if g.center || g.parent == nil {
		return p
	}
	pa := g.parent
	k := g.index()
	if !g.fill {
		p.size = g.size
	}
	sib := k + 1
	p.side = Start
	if sib == len(pa.kids) {
		sib, p.side = k-1, End
	}
	if pa.axis == widget.Vertical {
		p.side += Top - Start
	}
	p.beside, p.besideLast = edgeLeaf(pa.kids[sib], false), edgeLeaf(pa.kids[sib], true)
	return p
}

// edgeLeaf returns the first (or last) panel, or centerID, in n's
// subtree, or "".
func edgeLeaf(n *node, last bool) string {
	for {
		switch {
		case n.center: // the center area as a whole, whatever it holds
			return centerID
		case len(n.panels) > 0 && last:
			return n.panels[len(n.panels)-1]
		case len(n.panels) > 0:
			return n.panels[0]
		case n.leaf():
			return ""
		case last:
			n = n.kids[len(n.kids)-1]
		default:
			n = n.kids[0]
		}
	}
}

// remove takes panel id out of its group, deleting the group when it
// empties, and returns where it was. It does nothing for a closed
// panel.
func (m *model) remove(id string) place {
	g := m.group(id)
	if g == nil {
		return place{}
	}
	p := m.placeOf(id, nil)
	i := slices.Index(g.panels, id)
	g.panels = slices.Delete(g.panels, i, i+1)
	g.unpinned = slices.DeleteFunc(g.unpinned, func(q string) bool { return q == id })
	if g.sel == id && len(g.panels) > 0 {
		g.sel = g.panels[min(i, len(g.panels)-1)]
	}
	switch f := m.floatOf(g); {
	case len(g.panels) > 0, g.center:
	case g.parent == nil && f != nil: // the window's only group
		m.floats = slices.DeleteFunc(m.floats, func(x *floatWin) bool { return x == f })
	default:
		m.cut(g)
	}
	m.normalize()
	return p
}

// removeAll takes panels ids out, as remove does, and returns where
// each was as placeOf sees it with the others gone too.
func (m *model) removeAll(ids []string) []place {
	ps := make([]place, len(ids))
	for i, id := range ids {
		ps[i] = m.placeOf(id, ids)
	}
	for _, id := range ids {
		m.remove(id)
	}
	return ps
}

// cut takes node n out of the tree; normalize tidies up after.
func (m *model) cut(n *node) {
	if n.parent == nil {
		if m.root == n {
			m.root = &node{}
		}
		return
	}
	pa := n.parent
	pa.kids = slices.Delete(pa.kids, n.index(), n.index()+1)
	n.parent = nil
}

// insertTab puts panel id into group g at tab index i and selects it.
func (m *model) insertTab(id string, g *node, i int) {
	i = max(0, min(i, len(g.panels)))
	g.panels = slices.Insert(g.panels, i, id)
	g.sel = id
}

// newGroup returns a docked group of panel id, size across its split.
func newGroup(id string, size float64) *node {
	if size <= 0 {
		size = DefaultSize
	}
	return &node{panels: []string{id}, sel: id, size: size}
}

// splitBeside puts panel id in a new group on side of node t, docked
// or in a floating window, and returns the group. In a floating window
// the new group and t share t's room in halves.
func (m *model) splitBeside(id string, t *node, side Side, size float64) *node {
	n := newGroup(id, size)
	f := m.floatOf(t)
	ax := side.axis()
	if pa := t.parent; pa != nil && pa.axis == ax {
		k := t.index()
		if !side.before() {
			k++
		}
		pa.kids = slices.Insert(pa.kids, k, n)
		n.parent = pa
		if f != nil {
			halve(t, n)
		}
		return n
	}
	s := &node{axis: ax, size: t.size, fill: t.fill, parent: t.parent}
	switch {
	case t.parent != nil:
		t.parent.kids[t.index()] = s
	case f != nil:
		f.root = s
	default:
		m.root = s
	}
	t.size, t.fill = 0, true
	if f != nil {
		n.size, n.fill = 0, true
	}
	if side.before() {
		s.kids = []*node{n, t}
	} else {
		s.kids = []*node{t, n}
	}
	n.parent, t.parent = s, s
	return n
}

// halve gives n, just put beside t in a split, half of t's room.
func halve(t, n *node) {
	if t.fill {
		if t.size <= 0 {
			t.size = 1 // a Fill area's zero share counts as 1
		}
		n.fill = true
	}
	t.size /= 2
	n.size = t.size
}

// edge puts panel id in a new group along the whole side of the dock
// and returns the group.
func (m *model) edge(id string, side Side, size float64) *node {
	r := m.root
	switch {
	case r.leaf() && len(r.panels) == 0 && !r.center:
		m.root = &node{panels: []string{id}, sel: id}
		return m.root
	case !r.leaf() && r.axis == side.axis() && !r.center:
		n := newGroup(id, size)
		n.parent = r
		if side.before() {
			r.kids = slices.Insert(r.kids, 0, n)
		} else {
			r.kids = append(r.kids, n)
		}
		return n
	}
	return m.splitBeside(id, r, side, size)
}

// floatEdge puts panel id in a new group along the whole side of
// floating window f and returns the group.
func (m *model) floatEdge(f *floatWin, id string, side Side) *node {
	r := f.root
	if r.leaf() || r.axis != side.axis() {
		return m.splitBeside(id, r, side, 0)
	}
	// One more area in the window's split, with the average share of
	// the Fill areas.
	sum, fills := 0.0, 0
	for _, k := range r.kids {
		if k.fill {
			sum, fills = sum+max(k.size, 0), fills+1
			if k.size <= 0 {
				sum++
			}
		}
	}
	n := newGroup(id, 0)
	if fills > 0 {
		n.fill, n.size = true, sum/float64(fills)
	}
	n.parent = r
	if side.before() {
		r.kids = slices.Insert(r.kids, 0, n)
	} else {
		r.kids = append(r.kids, n)
	}
	return n
}

// graft docks tree n, a floating window's, along the dock's End.
func (m *model) graft(n *node) {
	if n = m.norm(n); n == nil {
		return
	}
	n.parent, n.size, n.fill = nil, 0, false
	r := m.root
	if r.leaf() && len(r.panels) == 0 && !r.center {
		m.root = n
		return
	}
	areas := []*node{n}
	if !n.leaf() && n.axis == widget.Horizontal {
		// Its areas join the dock's row, beside the area that fills.
		areas = n.kids
	}
	for _, k := range areas {
		k.size, k.fill = DefaultSize, false
	}
	if r.leaf() || r.axis != widget.Horizontal || r.center { // the center area stays a split of its own
		r.size, r.fill = 0, true
		s := &node{axis: widget.Horizontal, kids: []*node{r}}
		r.parent = s
		r, m.root = s, s
	}
	for _, k := range areas {
		k.parent = r
		r.kids = append(r.kids, k)
	}
	m.normalize()
}

// park docks tree n, that of a floating window which may not float, with
// its panels in no group of the model: documents in the center, the rest
// at the dock's End, as tabs where that would go over lim.
func (m *model) park(n *node, lim limits) {
	walk(n, func(n *node) bool {
		n.panels = slices.DeleteFunc(n.panels, func(id string) bool {
			if m.docs[id] {
				m.appendCenter(id)
			}
			return m.docs[id]
		})
		return true
	})
	ids, was, old := panelsIn(n), m.measure(), m.save()
	m.graft(n)
	if !m.measure().outgrown(lim, was) {
		return
	}
	m.load(old)
	for _, id := range ids {
		if !m.asTab(id, nil) {
			m.closed[id] = true
		}
	}
}

// target is where a drop or a move puts panels: into or beside group,
// or, with group nil, along the edge of the floating window float, or
// of the dock when that is nil too.
type target struct {
	group *node
	float *floatWin
	side  Side
	index int // the tab index, for Tab
	// inside splits a group of the center area within the area; else a
	// split of the area's own node goes beside the whole area.
	inside bool
	// strip, for Tab, puts the panels on that side's strip with those of
	// group that are auto-hidden there, leaving the shown tab alone.
	strip Side
}

// drop moves panels ids (shown or closed; in tab order) to t, selecting
// sel (or the first) in their new group, and reports whether anything
// changed. Moving a group into or beside itself does nothing; dropping
// tabs into their own group reorders them.
//
// A move that would make the layout larger than SetLayout takes (m.lim)
// does nothing.
func (m *model) drop(ids []string, sel string, t target) bool {
	was, old := m.measure(), m.save()
	if !m.place(ids, sel, t) {
		return false
	}
	if m.outgrown(was) {
		m.load(old)
		return false
	}
	return true
}

// fits reports whether drop would keep the layout within m.lim: false
// for a move that it refuses for that. It changes nothing.
func (m *model) fits(ids []string, sel string, t target) bool {
	was := m.measure()
	return m.try(nil, func() bool {
		m.place(ids, sel, t)
		return !m.outgrown(was)
	})
}

// takes reports whether drop would put panels ids, which the model does
// not have yet, at t. It changes nothing.
func (m *model) takes(ids []string, sel string, t target) bool {
	return m.try(ids, func() bool { return m.drop(ids, sel, t) })
}

// try returns what fn, which changes the model, returns with panels ids
// added to it, and puts everything back.
func (m *model) try(ids []string, fn func() bool) bool {
	old, was := m.save(), m.ids
	m.ids = append(slices.Clone(was), ids...)
	for _, id := range ids {
		m.known[id] = true
	}
	defer func() {
		for _, id := range ids {
			delete(m.known, id)
		}
		m.ids = was
		m.load(old)
	}()
	return fn()
}

// place is drop without the limits.
func (m *model) place(ids []string, sel string, t target) bool {
	if t.strip == Tab || t.group == nil {
		return m.placePinned(ids, sel, t)
	}
	shown := t.group.sel
	moved := m.placePinned(ids, sel, t)
	for _, id := range ids {
		if m.unpin(id, t.strip) {
			m.group(id).sel, moved = shown, true
		}
	}
	m.normalize()
	return moved
}

func (m *model) placePinned(ids []string, sel string, t target) bool {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !m.known[id] })
	if len(ids) == 0 {
		return false
	}
	g := t.group
	switch {
	case g == nil && t.side == Tab:
		return false
	case g != nil && g.center && t.side == Tab && (!m.tabbed || !g.leaf()):
		return false
	}
	if g == nil && t.float != nil {
		if !slices.Contains(m.floats, t.float) || !slices.ContainsFunc(panelsIn(t.float.root), func(p string) bool { return !slices.Contains(ids, p) }) {
			return false // the window is gone, or beside itself
		}
	}
	// An anchor finds the target group again after the panels leave it:
	// a panel staying in it, or the center.
	anchor := ""
	if g != nil {
		for _, p := range g.panels {
			if !slices.Contains(ids, p) {
				anchor = p
				break
			}
		}
		// The empty center, or a place beside the whole center area.
		if g.center && (len(g.panels) == 0 || t.side != Tab && !t.inside) {
			anchor = centerID
		}
		if anchor == "" {
			if t.side != Tab {
				return false // beside itself
			}
			// Panels from elsewhere leave their places first.
			var out []string
			for _, id := range ids {
				if !slices.Contains(g.panels, id) {
					out = append(out, id)
				}
			}
			docked := make([]bool, len(out))
			for i, id := range out {
				was := m.group(id)
				docked[i] = was != nil && m.floatOf(was) == nil
			}
			inFloat := m.floatOf(g)
			for i, p := range m.removeAll(out) {
				id := out[i]
				switch {
				case inFloat == nil:
					delete(m.home, id)
				case docked[i]:
					m.home[id] = p
				}
				delete(m.closed, id)
				delete(m.last, id)
			}
			// Reorder within the group.
			idx := t.index
			for _, id := range ids {
				if k := slices.Index(g.panels, id); k >= 0 && k < t.index {
					idx--
				}
			}
			old, shown := slices.Clone(g.panels), g.sel
			g.panels = slices.DeleteFunc(g.panels, func(p string) bool { return slices.Contains(ids, p) })
			idx = max(0, min(idx, len(g.panels)))
			g.panels = slices.Insert(g.panels, idx, ids...)
			if slices.Contains(ids, sel) {
				g.sel = sel
			}
			fixSel(g)
			if inFloat != nil {
				inFloat.active = g.sel
			}
			m.normalize()
			return len(out) > 0 || !slices.Equal(old, g.panels) || g.sel != shown
		}
		if t.side == Tab {
			// The tab index counts the panels that leave.
			for _, id := range ids {
				if k := slices.Index(g.panels, id); k >= 0 && k < t.index {
					t.index--
				}
			}
		}
	}
	toFloat := t.float != nil && g == nil || m.floatOf(g) != nil
	docked := make([]bool, len(ids))
	for i, id := range ids {
		was := m.group(id)
		docked[i] = was != nil && m.floatOf(was) == nil
	}
	size := 0.0
	for i, p := range m.removeAll(ids) {
		id := ids[i]
		size = max(size, p.size)
		switch {
		case !toFloat:
			delete(m.home, id)
		case docked[i]:
			m.home[id] = p
		}
		delete(m.closed, id)
		delete(m.last, id)
	}
	if anchor == centerID {
		g = m.centerNode()
	} else if anchor != "" {
		g = m.group(anchor)
	}
	var ng *node
	i, start := 1, 1
	switch {
	case g == nil && t.float != nil:
		ng = m.floatEdge(t.float, ids[0], t.side)
	case g == nil:
		ng = m.edge(ids[0], t.side, size)
	case t.side == Tab:
		ng, i, start = g, t.index, 0
	default:
		ng = m.splitAt(ids[0], g, t.side, size, t.inside)
	}
	for k, id := range ids[start:] {
		m.insertTab(id, ng, i+k)
	}
	switch {
	case slices.Contains(ids, sel):
		ng.sel = sel
	default:
		ng.sel = ids[0]
	}
	if f := m.floatOf(ng); f != nil {
		f.active = ng.sel
	}
	m.normalize()
	return true
}

// move moves panel id into next's group as the tab after next (Tab),
// or beside next's group, or along the dock's edge when next is "", and
// reports whether it did.
func (m *model) move(id, next string, side Side) bool {
	t, ok := m.beside(next, side)
	if !m.known[id] || !ok || next == id && side == Tab {
		return false
	}
	return m.drop([]string{id}, id, t)
}

// beside returns the place that move puts a panel at.
func (m *model) beside(next string, side Side) (t target, ok bool) {
	if side > Bottom {
		return target{}, false
	}
	if next == "" {
		return target{side: side}, true
	}
	g := m.group(next)
	if g == nil {
		return target{}, false
	}
	t = target{group: g, side: side, index: slices.Index(g.panels, next) + 1, inside: m.inCenter(g)}
	if side == Tab && g.hid(next) {
		t.strip = g.edge // it joins next there
	}
	return t, true
}

// close closes panel id, keeping where it was for show.
func (m *model) close(id string) bool {
	if !m.known[id] || m.closed[id] {
		return false
	}
	m.last[id] = m.remove(id)
	m.closed[id] = true
	return true
}

// float moves panels ids into a new floating window with placement
// win, selecting sel, and returns it, or nil, doing nothing, when the
// layout would go over m.lim. Each docked panel remembers where it was,
// for redock.
func (m *model) float(ids []string, sel string, win widget.SavedWindow) *floatWin {
	g := &node{}
	f := &floatWin{root: g, win: win}
	was, old := m.measure(), m.save()
	docked := make([]bool, len(ids))
	for i, id := range ids {
		was := m.group(id)
		docked[i] = was != nil && m.floatOf(was) == nil
	}
	for i, p := range m.removeAll(ids) {
		if docked[i] {
			m.home[ids[i]] = p
		}
		delete(m.closed, ids[i])
		delete(m.last, ids[i])
	}
	g.panels = slices.Clone(ids)
	g.sel = ids[0]
	if slices.Contains(ids, sel) {
		g.sel = sel
	}
	f.active = g.sel
	m.addFloat(f)
	m.normalize()
	if m.outgrown(was) {
		m.load(old)
		return nil
	}
	return f
}

// floatFits reports whether float would keep the layout within m.lim. It
// changes nothing.
func (m *model) floatFits(ids []string) bool {
	return m.try(nil, func() bool { return m.float(ids, ids[0], widget.SavedWindow{}) != nil })
}

// show opens closed panel id where it was last and reports whether it
// did: not when it is not closed, or there is no room for it (restore).
func (m *model) show(id string) bool {
	if !m.known[id] || !m.closed[id] {
		return false
	}
	if !m.restore(id, m.last[id]) {
		return false
	}
	delete(m.closed, id)
	delete(m.last, id)
	return true
}

// redock docks floating panel id where it was before it floated, and
// reports whether it did: not when it does not float, or there is no
// room for it in the dock (restore).
func (m *model) redock(id string) bool {
	if m.floatOf(m.group(id)) == nil {
		return false
	}
	old := m.save()
	m.remove(id)
	p := m.home[id]
	p.float = false
	if !m.restore(id, p) {
		m.load(old)
		return false
	}
	delete(m.home, id)
	return true
}

// restore puts panel id, which is in no group, at place p: as a tab
// beside p.with, beside p.beside (docked or in a floating window, as it
// was), in a new floating window, in the center area for a document or a
// panel that was there, where the default layout puts it, or at the
// dock's End; on p.edge's strip when it was on one. Where that would go
// over m.lim, a floating panel is docked instead, and a docked one
// becomes a tab of a group there is. It reports false, leaving id in no
// group, when there is no such group.
func (m *model) restore(id string, p place) bool {
	// A panel that goes back to a strip leaves the shown tab alone.
	shown := map[*node]string{}
	walk(m.root, func(n *node) bool {
		shown[n] = n.sel
		return true
	})
	if !m.restorePinned(id, p) {
		return false
	}
	if p.edge != Tab && m.unpin(id, p.edge) {
		if g := m.group(id); shown[g] != "" {
			g.sel = shown[g]
		}
	}
	m.normalize()
	return true
}

func (m *model) restorePinned(id string, p place) bool {
	was, old := m.measure(), m.save()
	m.putBack(id, p)
	if !m.outgrown(was) {
		return true
	}
	m.load(old)
	if p.float {
		m.putBack(id, place{})
		if !m.outgrown(was) {
			delete(m.home, id)
			return true
		}
		m.load(old)
	}
	g := m.dockedLeaf(p.beside)
	if m.tabbed && (p.center || m.docs[id]) {
		g = m.centerLeaf()
	}
	return m.asTab(id, g)
}

// asTab adds panel id, which is in no group, as the last tab of docked
// group g, or, when g is nil or takes no tabs, of the last one that does,
// which is the nearest to the dock's End. It adds nothing to the
// layout's size. It reports false when no docked group takes a tab.
func (m *model) asTab(id string, g *node) bool {
	takes := func(g *node) bool { return len(g.panels) > 0 || g.center && m.tabbed && g.leaf() }
	if g == nil || !takes(g) {
		g = nil
		for _, k := range slices.Backward(m.groups()) {
			if takes(k) {
				g = k
				break
			}
		}
	}
	if g == nil {
		return false
	}
	delete(m.home, id)
	m.insertTab(id, g, len(g.panels))
	return true
}

// putBack is restore without the limits and the strips.
func (m *model) putBack(id string, p place) {
	defer m.normalize()
	if g := m.group(p.with); p.with != "" && g != nil && (m.floatOf(g) != nil) == p.float && (!p.center || m.inCenter(g)) {
		m.insertTab(id, g, p.index)
		return
	}
	if p.float && !m.noFloat {
		if !m.restoreBeside(id, p, m.floatLeaf) {
			g := &node{panels: []string{id}, sel: id}
			m.addFloat(&floatWin{root: g, win: p.win, inside: p.inside})
		}
		return
	}
	if m.restoreBeside(id, p, func(id string) *node { return m.anchorNode(id, p.center) }) {
		return
	}
	if m.tabbed && (p.center || m.docs[id]) {
		g := m.centerLeaf()
		m.insertTab(id, g, slices.Index(g.panels, g.sel)+1)
		return
	}
	if !m.placeDefault(id) {
		m.edge(id, End, 0)
	}
}

// restoreBeside puts panel id on p.side of the areas of p.beside and
// p.besideLast, found by leaf, and reports whether it could.
func (m *model) restoreBeside(id string, p place, leaf func(string) *node) bool {
	a := leaf(p.beside)
	if a == nil || p.side == Tab {
		return false
	}
	t := a
	if b := leaf(p.besideLast); b != nil && b != a && b.top() == a.top() {
		t = m.span(a, b)
	}
	m.splitAt(id, t, p.side, p.size, p.center)
	return true
}

// dockedLeaf returns the docked group of panel id, or the center for
// centerID, or nil.
func (m *model) dockedLeaf(id string) *node {
	switch id {
	case "":
		return nil
	case centerID:
		return m.centerNode()
	}
	if g := m.group(id); g != nil && m.floatOf(g) == nil {
		return g
	}
	return nil
}

// floatLeaf returns the floating group of panel id, or nil.
func (m *model) floatLeaf(id string) *node {
	if g := m.group(id); g != nil && m.floatOf(g) != nil {
		return g
	}
	return nil
}

// span returns the smallest area that holds docked groups a and b: their
// lowest common split, or, when they are only some of its areas, a new
// split of those areas (and the ones between) put in their place.
func (m *model) span(a, b *node) *node {
	up := map[*node]*node{} // ancestor of a -> its kid on the way to a
	for n := a; n.parent != nil; n = n.parent {
		up[n.parent] = n
	}
	kb := b
	l := b.parent
	for ; l != nil; kb, l = l, l.parent {
		if _, ok := up[l]; ok {
			break
		}
	}
	if l == nil {
		return a.top()
	}
	i, j := up[l].index(), kb.index()
	if i > j {
		i, j = j, i
	}
	if i == 0 && j == len(l.kids)-1 {
		return l
	}
	w := &node{axis: l.axis, parent: l, kids: slices.Clone(l.kids[i : j+1])}
	for _, k := range w.kids {
		k.parent = w
		if k.fill {
			w.fill = true
		}
		w.size += k.size
	}
	if w.fill {
		w.size = 0
	}
	l.kids = slices.Replace(l.kids, i, j+1, w)
	return w
}

// placeDefault puts panel id, which is in no group, into the group of a
// shown panel it shares a group with in the default layout, else at the
// dock's End. It reports false, doing nothing, when the default layout
// does not show id.
func (m *model) placeDefault(id string) bool {
	var dg *Node
	if m.def != nil {
		find := func(n *Node) bool {
			if len(n.Children) == 0 && slices.Contains(n.Panels, id) {
				dg = n
				return false
			}
			return true
		}
		if m.tabbed && inLayoutCenter(&m.def.Root, id) {
			g := m.centerLeaf()
			m.insertTab(id, g, len(g.panels))
			return true
		}
		if walkLayout(&m.def.Root, find) {
			for i := range m.def.Floating {
				if !walkLayout(&m.def.Floating[i].Group, find) {
					break
				}
			}
		}
	}
	if dg == nil {
		return false
	}
	for _, q := range dg.Panels {
		if g := m.dockedLeaf(q); q != id && g != nil {
			shown := g.sel
			m.insertTab(id, g, len(g.panels))
			if dg.hid(id) && m.unpin(id, dg.Edge) {
				g.sel = shown
			}
			return true
		}
	}
	m.edge(id, End, 0)
	if dg.hid(id) {
		m.unpin(id, dg.Edge)
	}
	return true
}

// hid reports whether n's Layout puts panel id on a strip.
func (n *Node) hid(id string) bool { return slices.Contains(n.Unpinned, id) }

func walkLayout(n *Node, fn func(*Node) bool) bool {
	if !fn(n) {
		return false
	}
	for i := range n.Children {
		if !walkLayout(&n.Children[i], fn) {
			return false
		}
	}
	return true
}

// normalize tidies the tree after a change: it removes empty groups,
// splits with one area and splits inside splits of the same axis (the
// center area stays: its node is kept, empty or not), keeps a Fill area
// in each split, adds the center when it is missing, makes selections
// valid and drops empty floating windows.
func (m *model) normalize() {
	r := m.norm(m.root)
	if r == nil {
		r = &node{}
	}
	r.parent, r.size, r.fill = nil, 0, false
	m.root = r
	if m.center && m.centerNode() == nil {
		c := &node{center: true}
		c.fill = true
		switch {
		case r.leaf() && len(r.panels) == 0:
			m.root = c
		case !r.leaf() && r.axis == widget.Horizontal:
			// The center takes the room left: no other area fills.
			for _, k := range r.kids {
				if k.fill {
					k.fill, k.size = false, DefaultSize
				}
			}
			c.parent = r
			r.kids = append(r.kids, c)
		default:
			r.size = DefaultSize
			s := &node{axis: widget.Horizontal, kids: []*node{r, c}}
			r.parent, c.parent = s, s
			m.root = s
		}
	}
	m.floats = slices.DeleteFunc(m.floats, func(f *floatWin) bool {
		walk(f.root, func(n *node) bool {
			n.unpinned, n.edge = nil, 0
			return true
		})
		r := m.norm(f.root)
		if r == nil {
			return true
		}
		r.parent, r.size, r.fill = nil, 0, false
		f.root = r
		return false
	})
	m.fixEdges()
}

// fixSel makes g's selection one of its panels: a pinned one, or the first
// when all are auto-hidden, as none shows then.
func fixSel(g *node) {
	if len(g.panels) == 0 {
		g.sel = ""
		return
	}
	if slices.Contains(g.panels, g.sel) && !g.hid(g.sel) {
		return
	}
	for _, p := range g.panels {
		if !g.hid(p) {
			g.sel = p
			return
		}
	}
	g.sel = g.panels[0]
}

// norm returns what replaces n: n tidied, one of its areas, or nil.
func (m *model) norm(n *node) *node {
	if n.leaf() {
		if n.center && !m.center {
			n.center = false
		}
		if len(n.panels) == 0 && !n.center {
			return nil
		}
		m.tidyUnpinned(n)
		fixSel(n)
		return n
	}
	n.unpinned, n.edge = nil, 0
	var kids []*node
	for _, k := range n.kids {
		k = m.norm(k)
		switch {
		case k == nil:
		case !k.leaf() && k.axis == n.axis && !k.center:
			if k.fill && (m.inCenter(n) || m.floatOf(n) != nil) {
				shareOut(k)
			}
			for _, kk := range k.kids {
				kk.parent = n
				kids = append(kids, kk)
			}
		default:
			k.parent = n
			kids = append(kids, k)
		}
	}
	n.kids = kids
	switch len(kids) {
	case 0:
		if n.center {
			return n // the center area emptied
		}
		return nil
	case 1:
		k := kids[0]
		k.parent, k.size, k.fill = n.parent, n.size, n.fill
		k.center = k.center || n.center
		return k
	}
	if !slices.ContainsFunc(kids, func(k *node) bool { return k.fill }) {
		pick := kids[len(kids)-1]
		for _, k := range kids {
			if firstLeafCenter(k) {
				pick = k
				break
			}
		}
		pick.fill, pick.size = true, 0
	}
	return n
}

// shareOut scales the shares of split k's Fill areas to add up to k's
// own share, for them to take its place in its parent: the two splits'
// shares may be on different scales (1 each, or pixels once a divider
// moved).
func shareOut(k *node) {
	sum := 0.0
	for _, kk := range k.kids {
		if kk.fill {
			sum += kk.share()
		}
	}
	for _, kk := range k.kids {
		if kk.fill {
			kk.size = kk.share() / sum * k.share()
		}
	}
}

func firstLeafCenter(n *node) bool {
	return !walk(n, func(n *node) bool { return !n.center })
}

// apply replaces the model's layout with l, after checking it against
// lim, also with the center and the panels l leaves out added; on error
// nothing changes.
func (m *model) apply(l *Layout, lim limits) error {
	if err := check(l, lim); err != nil {
		return err
	}
	old := m.save()
	m.set(l, lim)
	if err := m.tooLarge(lim); err != nil {
		m.load(old)
		return err
	}
	return nil
}

// trial returns the error apply would, with panels ids, which the model
// does not have, added. It changes nothing.
func (m *model) trial(l *Layout, lim limits, ids []string) (err error) {
	m.try(ids, func() bool {
		err = m.apply(l, lim)
		return err == nil
	})
	return err
}

// tooLarge returns an ErrTooLarge when the layout is over lim.
func (m *model) tooLarge(lim limits) error {
	if n := m.measure(); n.over(lim) {
		return fmt.Errorf("%w: %d areas, %d deep, with what it leaves out", ErrTooLarge, n.nodes, n.depth)
	}
	return nil
}

// set makes l, which check took, the model's layout. Panels l does not
// name go where placeDefault puts them, as tabs when lim leaves no room,
// and start closed when the default layout does not show them either (or
// there is none).
func (m *model) set(l *Layout, lim limits) {
	seen := map[string]bool{}
	m.root = m.conv(&l.Root, seen, nil)
	m.floats = nil
	m.closed = map[string]bool{}
	m.last = map[string]place{}
	m.home = map[string]place{}
	var parked []*node
	for i := range l.Floating {
		f := &floatWin{win: cleanWin(l.Floating[i].Window), inside: cleanRect(l.Floating[i].Inside)}
		f.win.Maximized, f.win.Fullscreen = false, false
		f.root = m.conv(&l.Floating[i].Group, seen, nil)
		if m.noFloat {
			parked = append(parked, f.root)
		} else {
			m.addFloat(f)
		}
	}
	for _, id := range l.Closed {
		if m.known[id] && !m.docs[id] && !seen[id] {
			seen[id] = true
			m.closed[id] = true
		}
	}
	m.normalize()
	for _, n := range parked {
		m.park(n, lim)
	}
	var sels map[*node]string
	if m.keepSel {
		sels = map[*node]string{}
		walk(m.root, func(n *node) bool {
			sels[n] = n.sel
			return true
		})
	}
	for _, id := range m.ids {
		if !seen[id] {
			if m.docs[id] { // an open document is never dropped by a layout
				m.appendCenter(id)
				continue
			}
			was, old := m.measure(), m.save()
			if !m.placeDefault(id) {
				m.closed[id] = true
				continue
			}
			m.normalize()
			if m.measure().outgrown(lim, was) {
				if m.load(old); !m.asTab(id, nil) {
					m.closed[id] = true
				}
			}
		}
	}
	for n, sel := range sels {
		if sel != "" && slices.Contains(n.panels, sel) {
			n.sel = sel
		}
	}
	m.normalize()
}

// settle places the panels that are in no group and not closed, which a
// move that failed halfway would leave: a panel is never lost.
func (m *model) settle() {
	for _, id := range m.ids {
		if !m.closed[id] && m.group(id) == nil && !m.restore(id, place{}) {
			m.closed[id] = true
		}
	}
}

// measure returns the size of the model's layout, as check counts it.
func (m *model) measure() limits {
	n := limits{floats: len(m.floats)}
	var count func(k *node, depth int)
	count = func(k *node, depth int) {
		n.nodes++
		n.depth = max(n.depth, depth)
		for _, c := range k.kids {
			count(c, depth+1)
		}
	}
	count(m.root, 1)
	for _, f := range m.floats {
		count(f.root, 1)
	}
	return n
}

// outgrown reports whether the layout is over m.lim in a way that it was
// not, or was less, at size was.
func (m *model) outgrown(was limits) bool {
	return m.measure().outgrown(m.lim, was)
}

// saved is a model's layout as save took it. Its nodes and windows are
// the model's own, with a copy of what each held, so that load gives
// back the same ones: the widgets know them.
type saved struct {
	root       *node
	floats     []*floatWin
	nodes      map[*node]node
	wins       map[*floatWin]floatWin
	closed     map[string]bool
	last, home map[string]place
}

func (m *model) save() *saved {
	s := &saved{
		root: m.root, floats: slices.Clone(m.floats),
		nodes: map[*node]node{}, wins: map[*floatWin]floatWin{},
		closed: maps.Clone(m.closed), last: maps.Clone(m.last), home: maps.Clone(m.home),
	}
	keep := func(n *node) bool {
		c := *n
		c.kids, c.panels, c.unpinned = slices.Clone(n.kids), slices.Clone(n.panels), slices.Clone(n.unpinned)
		s.nodes[n] = c
		return true
	}
	walk(m.root, keep)
	for _, f := range m.floats {
		s.wins[f] = *f
		walk(f.root, keep)
	}
	return s
}

// load puts the layout back as it was at s.
func (m *model) load(s *saved) {
	m.root, m.floats = s.root, slices.Clone(s.floats)
	m.closed, m.last, m.home = maps.Clone(s.closed), maps.Clone(s.last), maps.Clone(s.home)
	for n, c := range s.nodes {
		c.kids, c.panels, c.unpinned = slices.Clone(c.kids), slices.Clone(c.panels), slices.Clone(c.unpinned)
		*n = c
	}
	for f, c := range s.wins {
		*f = c
	}
}

// conv makes the model's node for n, keeping the panels that are known
// and not yet seen.
func (m *model) conv(n *Node, seen map[string]bool, parent *node) *node {
	out := &node{parent: parent, axis: n.Axis, center: n.Center, fill: n.Fill}
	s := n.Size
	if math.IsNaN(s) || math.IsInf(s, 0) || s < 0 {
		s = 0
	}
	out.size = min(s, maxSize)
	if out.size == 0 && !out.fill {
		out.size = DefaultSize
	}
	if len(n.Children) > 0 {
		for i := range n.Children {
			out.kids = append(out.kids, m.conv(&n.Children[i], seen, out))
		}
		return out
	}
	for _, id := range n.Panels {
		if m.known[id] && !seen[id] {
			seen[id] = true
			out.panels = append(out.panels, id)
		}
	}
	out.sel = n.Selected
	if m.autoHide {
		for _, id := range out.panels {
			if n.hid(id) {
				out.unpinned = append(out.unpinned, id)
			}
		}
		if len(out.unpinned) > 0 {
			out.edge = n.Edge
		}
	}
	fixSel(out)
	return out
}

// layout returns the model as a Layout.
func (m *model) layout() Layout {
	l := Layout{Version: LayoutVersion, Root: export(m.root)}
	for _, f := range m.floats {
		l.Floating = append(l.Floating, Float{Group: export(f.root), Window: f.win, Inside: f.inside})
	}
	for _, id := range m.ids {
		if m.closed[id] {
			l.Closed = append(l.Closed, id)
		}
	}
	return l
}

func export(n *node) Node {
	out := Node{Center: n.center, Size: n.size, Fill: n.fill}
	if !n.leaf() {
		out.Axis = n.axis
		out.Children = make([]Node, len(n.kids))
		for i, k := range n.kids {
			out.Children[i] = export(k)
		}
		return out
	}
	if len(n.panels) > 0 { // nil for a center that emptied, as restored
		out.Panels = slices.Clone(n.panels)
	}
	out.Selected = n.sel
	if len(n.unpinned) > 0 {
		out.Unpinned = slices.Clone(n.unpinned)
		out.Edge = n.edge
	}
	return out
}

// cleanWin returns a floating window's saved placement from a Layout
// with what is out of range dropped: a size outside 1 to
// widget.MaxSavedWindowSide, and a position outside
// ±widget.MaxSavedWindowPos or with a monitor name over
// widget.MaxSavedMonitorName bytes.
func cleanWin(s widget.SavedWindow) widget.SavedWindow {
	if s.Width <= 0 || s.Height <= 0 || s.Width > widget.MaxSavedWindowSide || s.Height > widget.MaxSavedWindowSide {
		s.Width, s.Height = 0, 0
	}
	if !s.Positioned || !inPos(s.X) || !inPos(s.Y) || len(s.Monitor) > widget.MaxSavedMonitorName {
		s.Positioned, s.X, s.Y, s.Monitor = false, 0, 0, ""
	}
	return s
}
