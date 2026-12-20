package dock

import (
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
	float  *floatWin // set on a floating window's group
}

func (n *node) leaf() bool { return len(n.kids) == 0 }

// index returns n's place among its parent's kids.
func (n *node) index() int { return slices.Index(n.parent.kids, n) }

// floatWin is a floating window: its group and its placement.
type floatWin struct {
	group *node
	win   widget.SavedWindow
}

// centerID names the center in a place.
const centerID = "\x00center"

// place is where a panel was before it was closed or floated, to put it
// back there.
type place struct {
	with   string // a panel it shared a group with
	index  int    // its tab index there
	beside string // else a panel (or centerID) in the area next to it
	up     int    // how many levels beside is below that area
	side   Side   // where it was relative to that area
	size   float64
	float  bool               // it was floating
	win    widget.SavedWindow // the floating window, when float and alone
}

// maxSize caps a node's size, so a damaged layout cannot ask for an
// absurd number of pixels.
const maxSize = 1 << 20

type model struct {
	ids     []string // every panel, in the order New got them
	known   map[string]bool
	center  bool // the dock has a center widget
	noFloat bool // floating groups are docked instead

	root   *node
	floats []*floatWin
	closed map[string]bool
	last   map[string]place // where a closed panel was
	home   map[string]place // where a floating panel was docked
	def    *Layout          // where panels go that a layout leaves out
}

func newModel(ids []string, center bool) *model {
	m := &model{
		ids:    ids,
		known:  make(map[string]bool, len(ids)),
		center: center,
		closed: map[string]bool{},
		last:   map[string]place{},
		home:   map[string]place{},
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
			if !walk(f.group, find) {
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

// firstLeaf returns the first panel (or centerID) in n's subtree, or
// "", and how many levels below n its group is.
func firstLeaf(n *node) (string, int) {
	for up := 0; ; up++ {
		switch {
		case len(n.panels) > 0:
			return n.panels[0], up
		case n.center:
			return centerID, up
		case n.leaf():
			return "", 0
		}
		n = n.kids[0]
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
	var p place
	i := slices.Index(g.panels, id)
	g.panels = slices.Delete(g.panels, i, i+1)
	if g.sel == id && len(g.panels) > 0 {
		g.sel = g.panels[min(i, len(g.panels)-1)]
	}
	switch {
	case len(g.panels) > 0:
		p.with, p.index = g.sel, i
		p.float = g.float != nil
	case g.float != nil:
		p.float, p.win = true, g.float.win
		m.floats = slices.DeleteFunc(m.floats, func(f *floatWin) bool { return f == g.float })
	case g.center:
	default:
		if pa := g.parent; pa != nil {
			k := g.index()
			p.size = g.size
			if g.fill {
				p.size = 0
			}
			if k+1 < len(pa.kids) {
				p.beside, p.up = firstLeaf(pa.kids[k+1])
				p.side = Start
			} else {
				p.beside, p.up = firstLeaf(pa.kids[k-1])
				p.side = End
			}
			if pa.axis == widget.Vertical {
				p.side += Top - Start
			}
		}
		m.cut(g)
	}
	m.normalize()
	return p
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

// splitBeside puts panel id in a new group on side of node t (a docked
// area) and returns the group.
func (m *model) splitBeside(id string, t *node, side Side, size float64) *node {
	n := newGroup(id, size)
	ax := side.axis()
	if pa := t.parent; pa != nil && pa.axis == ax {
		k := t.index()
		if !side.before() {
			k++
		}
		pa.kids = slices.Insert(pa.kids, k, n)
		n.parent = pa
		return n
	}
	s := &node{axis: ax, size: t.size, fill: t.fill, parent: t.parent}
	if t.parent != nil {
		t.parent.kids[t.index()] = s
	} else {
		m.root = s
	}
	t.size, t.fill = 0, true
	if side.before() {
		s.kids = []*node{n, t}
	} else {
		s.kids = []*node{t, n}
	}
	n.parent, t.parent = s, s
	return n
}

// edge puts panel id in a new group along the whole side of the dock
// and returns the group.
func (m *model) edge(id string, side Side, size float64) *node {
	r := m.root
	switch {
	case r.leaf() && len(r.panels) == 0 && !r.center:
		m.root = &node{panels: []string{id}, sel: id}
		return m.root
	case !r.leaf() && r.axis == side.axis():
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

// target is where a drop or a move puts panels: into or beside group
// (nil for the dock's edge).
type target struct {
	group *node
	side  Side
	index int // the tab index, for Tab
}

// drop moves panels ids (shown or closed; in tab order) to t, selecting
// sel (or the first) in their new group, and reports whether anything
// changed. Moving a group into or beside itself does nothing; dropping
// tabs into their own group reorders them.
func (m *model) drop(ids []string, sel string, t target) bool {
	if len(ids) == 0 {
		return false
	}
	g := t.group
	switch {
	case g == nil && t.side == Tab:
		return false
	case g != nil && g.float != nil && t.side != Tab:
		return false
	case g != nil && g.center && t.side == Tab:
		return false
	}
	// An anchor finds the target group again after the panels leave it:
	// a panel staying in it, or the center.
	anchor := ""
	if g != nil {
		if g.center {
			anchor = centerID
		}
		for _, p := range g.panels {
			if !slices.Contains(ids, p) {
				anchor = p
				break
			}
		}
		if anchor == "" {
			if t.side != Tab {
				return false // beside itself
			}
			// Reorder within the group.
			idx := t.index
			for _, id := range ids {
				if k := slices.Index(g.panels, id); k >= 0 && k < t.index {
					idx--
				}
			}
			old := slices.Clone(g.panels)
			g.panels = slices.DeleteFunc(g.panels, func(p string) bool { return slices.Contains(ids, p) })
			idx = max(0, min(idx, len(g.panels)))
			g.panels = slices.Insert(g.panels, idx, ids...)
			if slices.Contains(ids, sel) {
				g.sel = sel
			}
			return !slices.Equal(old, g.panels)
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
	toFloat := g != nil && g.float != nil
	size := 0.0
	for _, id := range ids {
		was := m.group(id)
		fromFloat := was != nil && was.float != nil
		p := m.remove(id)
		size = max(size, p.size)
		switch {
		case !toFloat:
			delete(m.home, id)
		case !fromFloat && was != nil:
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
	case g == nil:
		ng = m.edge(ids[0], t.side, size)
	case t.side == Tab:
		ng, i, start = g, t.index, 0
	default:
		ng = m.splitBeside(ids[0], g, t.side, size)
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
	m.normalize()
	return true
}

// move moves panel id into next's group as the tab after next (Tab),
// or beside next's group, or along the dock's edge when next is "", and
// reports whether it did.
func (m *model) move(id, next string, side Side) bool {
	if !m.known[id] || side > Bottom {
		return false
	}
	if next == "" {
		return m.drop([]string{id}, id, target{side: side})
	}
	g := m.group(next)
	if g == nil {
		return false
	}
	if next == id && side == Tab {
		return false
	}
	return m.drop([]string{id}, id, target{group: g, side: side, index: slices.Index(g.panels, next) + 1})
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
// win, selecting sel, and returns it. Each docked panel remembers where
// it was, for redock.
func (m *model) float(ids []string, sel string, win widget.SavedWindow) *floatWin {
	g := &node{}
	f := &floatWin{group: g, win: win}
	g.float = f
	for _, id := range ids {
		wasFloat := m.group(id) != nil && m.group(id).float != nil
		p := m.remove(id)
		if !wasFloat && !m.closed[id] {
			m.home[id] = p
		}
		delete(m.closed, id)
		g.panels = append(g.panels, id)
	}
	g.sel = ids[0]
	if slices.Contains(ids, sel) {
		g.sel = sel
	}
	m.floats = append(m.floats, f)
	m.normalize()
	return f
}

// show opens closed panel id where it was last and reports whether it
// was closed.
func (m *model) show(id string) bool {
	if !m.known[id] || !m.closed[id] {
		return false
	}
	delete(m.closed, id)
	m.restore(id, m.last[id])
	delete(m.last, id)
	return true
}

// redock docks floating panel id where it was before it floated, and
// reports whether it was floating.
func (m *model) redock(id string) bool {
	g := m.group(id)
	if g == nil || g.float == nil {
		return false
	}
	m.remove(id)
	p := m.home[id]
	p.float = false
	if w := m.group(p.with); w != nil && w.float != nil {
		p.with = ""
	}
	m.restore(id, p)
	delete(m.home, id)
	return true
}

// restore puts panel id, which is in no group, at place p: as a tab
// beside p.with, in a floating window, beside p.beside, where the
// default layout puts it, or at the dock's End.
func (m *model) restore(id string, p place) {
	defer m.normalize()
	if g := m.group(p.with); p.with != "" && g != nil {
		m.insertTab(id, g, p.index)
		return
	}
	if p.float && !m.noFloat {
		f := &floatWin{win: p.win}
		f.group = &node{panels: []string{id}, sel: id, float: f}
		m.floats = append(m.floats, f)
		return
	}
	var t *node
	if p.beside == centerID {
		t = m.centerNode()
	} else if p.beside != "" {
		t = m.group(p.beside)
	}
	if t != nil && t.float == nil && p.side != Tab {
		for range p.up {
			if t.parent == nil {
				break
			}
			t = t.parent
		}
		m.splitBeside(id, t, p.side, p.size)
		return
	}
	if !m.placeDefault(id) {
		m.edge(id, End, 0)
	}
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
		if g := m.group(q); q != id && g != nil {
			m.insertTab(id, g, len(g.panels))
			return true
		}
	}
	m.edge(id, End, 0)
	return true
}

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
// splits with one area and splits inside splits of the same axis, keeps
// a Fill area in each split, adds the center when it is missing, makes
// selections valid and drops empty floating windows.
func (m *model) normalize() {
	r := m.norm(m.root)
	if r == nil {
		r = &node{}
	}
	r.parent, r.size, r.fill = nil, 0, false
	m.root = r
	if m.center && m.centerNode() == nil {
		c := &node{center: true}
		if r.leaf() && len(r.panels) == 0 {
			m.root = c
		} else {
			if r.size == 0 {
				r.size = DefaultSize
			}
			c.fill = true
			s := &node{axis: widget.Horizontal, kids: []*node{r, c}}
			r.parent, c.parent = s, s
			m.root = s
		}
	}
	m.floats = slices.DeleteFunc(m.floats, func(f *floatWin) bool {
		g := f.group
		g.kids, g.center, g.size, g.fill, g.axis, g.parent = nil, false, 0, false, 0, nil
		fixSel(g)
		return len(g.panels) == 0
	})
}

func fixSel(g *node) {
	if len(g.panels) > 0 && !slices.Contains(g.panels, g.sel) {
		g.sel = g.panels[0]
	}
	if len(g.panels) == 0 {
		g.sel = ""
	}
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
		fixSel(n)
		return n
	}
	var kids []*node
	for _, k := range n.kids {
		k = m.norm(k)
		switch {
		case k == nil:
		case !k.leaf() && k.axis == n.axis:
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
		return nil
	case 1:
		k := kids[0]
		k.parent, k.size, k.fill = n.parent, n.size, n.fill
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
		pick.fill = true
	}
	return n
}

func firstLeafCenter(n *node) bool {
	return !walk(n, func(n *node) bool { return !n.center })
}

// apply replaces the model's layout with l, after checking it against
// lim; on error nothing changes. Panels l does not name go where
// placeDefault puts them, and start closed when the default layout does
// not show them either (or there is none).
func (m *model) apply(l *Layout, lim limits) error {
	if err := check(l, lim); err != nil {
		return err
	}
	seen := map[string]bool{}
	m.root = m.conv(&l.Root, seen, nil)
	m.floats = nil
	m.closed = map[string]bool{}
	m.last = map[string]place{}
	m.home = map[string]place{}
	var parked []*node
	for i := range l.Floating {
		f := &floatWin{win: l.Floating[i].Window}
		f.win.Maximized, f.win.Fullscreen = false, false
		g := m.conv(&l.Floating[i].Group, seen, nil)
		g.float = f
		f.group = g
		if m.noFloat {
			parked = append(parked, g)
		} else {
			m.floats = append(m.floats, f)
		}
	}
	for _, id := range l.Closed {
		if m.known[id] && !seen[id] {
			seen[id] = true
			m.closed[id] = true
		}
	}
	m.normalize()
	for _, g := range parked {
		fixSel(g)
		if len(g.panels) > 0 {
			ng := m.edge(g.panels[0], End, 0)
			for _, id := range g.panels[1:] {
				m.insertTab(id, ng, len(ng.panels))
			}
			ng.sel = g.sel
		}
	}
	for _, id := range m.ids {
		if !seen[id] {
			if !m.placeDefault(id) {
				m.closed[id] = true
			}
		}
	}
	m.normalize()
	return nil
}

// conv makes the model's node for n, keeping the panels that are known
// and not yet seen.
func (m *model) conv(n *Node, seen map[string]bool, parent *node) *node {
	out := &node{parent: parent, axis: n.Axis, center: n.Center, fill: n.Fill}
	s := n.Size
	if math.IsNaN(s) || s < 0 {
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
	fixSel(out)
	return out
}

// layout returns the model as a Layout.
func (m *model) layout() Layout {
	l := Layout{Version: LayoutVersion, Root: export(m.root)}
	for _, f := range m.floats {
		l.Floating = append(l.Floating, Float{Group: Node{Panels: slices.Clone(f.group.panels), Selected: f.group.sel}, Window: f.win})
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
	out.Panels = slices.Clone(n.panels)
	out.Selected = n.sel
	return out
}
