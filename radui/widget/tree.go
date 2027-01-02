package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Tree shows a hierarchy as an expandable, virtualized list. N is the
// node type: anything comparable (a pointer, an ID, a path). The tree
// asks for children only of expanded nodes, so huge or lazy hierarchies
// are fine. The hierarchy may contain cycles (a node that is its own
// ancestor): such a node is shown as a leaf where it repeats.
//
// Keyboard: as List, plus Right expands (or moves to the first child)
// and Left collapses (or moves to the parent). Type-ahead and inline
// rename (BeginEdit, OnRename) work as in List, on RowLabel; OnRename
// gets the row, and Node(i) names the node.
//
// In a right-to-left layout (Base.Direction) rows are indented from the
// right, the expander arrow of a closed node points left, and Left
// expands while Right collapses.
//
// Rows drag and take drops as a List's do (OnDragStart, OnDragOver,
// OnDrop, with row indices; Node names a row's node). A drag of its
// rows carries the dragged nodes, a []N, as Drag.Items when
// OnDragStart leaves Items nil: rows move during a drag, so the row
// indices given to OnDragStart are good only there. A closed node
// opens when a drag rests on it, the drop line between rows is
// indented to the depth the drop goes in, and DropPlace says which
// node's children a drop between rows goes among.
//
// In a Reorderable tree a node cannot be moved into itself: neither a
// drag nor Alt+Up and Alt+Down offers a place among what is in a moved
// node, and Alt+Down on an open node goes past all of it. (OnDragOver may
// still take such a place for a copy, window.DragCopy.)
//
// With Checkable set each row has a check box after its arrow, for
// choosing parts of the hierarchy (components to install, folders to
// back up). Checking a node checks everything inside it, loaded or not;
// a node shows mixed (CheckMixed) while only some of what is inside it
// is checked, and checked or unchecked once all its children agree. A
// click on the box or Space toggles it (a mixed node becomes checked);
// CheckedNodes reads the result. Checks are kept by node, so each node
// should appear once in the hierarchy. A check remembers the node's
// ancestors as they were when it was made: after nodes with checks
// below them move or go away, call ClearChecks (and check again) so
// that no row shows mixed for a node that is no longer there.
//
// Make one with NewTree; the zero Tree is not usable. Children must be
// set.
type Tree[N comparable] struct {
	List
	roots []N
	// Children returns a node's children; it must be set. HasChildren,
	// if set, answers without building them (for lazy loading).
	// RowLabel names a node; nil leaves rows blank.
	Children    func(N) []N
	HasChildren func(N) bool
	RowLabel    func(N) string
	// OnExpand, if set, is called when a node is expanded or collapsed,
	// by the user or by SetExpanded.
	OnExpand func(n N, expanded bool)
	// Icon, if set, returns the icon drawn before a node's label (nil
	// for none), such as a folder or a file.
	Icon func(N) Icon
	// Checkable shows a check box on each row (see the type's doc).
	Checkable bool
	// OnCheck, if set, is called after the user checks or unchecks n,
	// with on its new state; what is inside n and the rows above it have
	// changed with it. SetChecked and ClearChecks do not call it.
	OnCheck func(n N, on bool)

	checks   treeChecks[N]
	expanded map[N]bool
	flat     []treeRow[N]
	labels   map[int]treeLabel // laid out, by row (labelLayout)
	accIDs   treeAccKeys[N]
	indent   float64
	// In a TreeTable: colSpan returns where the tree column starts,
	// laid out left to right, and its width, and rowsChanged is called
	// after the rows were rebuilt.
	colSpan     func() (x, w float64)
	rowsChanged func()
}

type treeRow[N comparable] struct {
	node   N
	depth  int
	parent int // row index of the parent, or -1
	kids   bool
}

// NewTree returns a tree with the given top-level nodes.
func NewTree[N comparable](roots []N, children func(N) []N, label func(N) string) *Tree[N] {
	t := &Tree[N]{roots: roots, Children: children, RowLabel: label, expanded: map[N]bool{}, indent: 18}
	l := NewList(0, nil)
	t.List = *l
	t.List.s.owner = &t.Base
	t.List.s.area = func() gfx.Rect { return fieldScrollArea(&t.Base) }
	t.List.s.onScroll = t.List.scrolled // as NewList sets it (#309)
	t.PaintRow = t.paintRow
	t.accKeys = func() func(int) int { return t.accIDs.walk(t.flat) }
	t.accRow = func(key int) int { return t.accIDs.row(t.flat, key) }
	t.labelHook = func(i int) string { return t.rowLabel(t.flat[i].node) }
	t.editBoxHook = t.editBox
	t.springHook = t.springOpen
	// A drag carries the nodes, not row indices: a node that springs
	// open under the drag moves the rows below it (#298).
	t.dragItemsHook = func(rows []int) any {
		out := make([]N, 0, len(rows))
		for _, i := range rows {
			if i >= 0 && i < len(t.flat) {
				out = append(out, t.flat[i].node)
			}
		}
		return out
	}
	t.byNode = true
	t.parentHook = func(i int) int {
		if i < 0 || i >= len(t.flat) {
			return -1
		}
		return t.flat[i].parent
	}
	t.followHook = func(rows []int, to, _ int) func() (int, bool) { return t.followMove(rows, to) }
	t.dropIndentHook = func(gap int) float64 {
		if gap < 0 || gap >= len(t.flat) {
			return 0
		}
		return float64(t.flat[gap].depth) * t.indent
	}
	t.flatten()
	t.count = len(t.flat)
	return t
}

// rowLabel names a node by RowLabel.
func (t *Tree[N]) rowLabel(n N) string {
	if t.RowLabel != nil {
		return t.RowLabel(n)
	}
	return ""
}

// SelectNode selects n alone and scrolls it into view, reporting
// whether it was found among the visible rows (expand its ancestors
// first with SetExpanded). OnSelect is not called.
func (t *Tree[N]) SelectNode(n N) bool {
	for i, row := range t.flat {
		if row.node == n {
			t.Select(i)
			t.ScrollToRow(i)
			return true
		}
	}
	return false
}

// SetRoots replaces the top-level nodes.
func (t *Tree[N]) SetRoots(roots []N) {
	t.roots = roots
	t.Refresh()
}

// treePlace names a row by its node and which of that node's rows it
// is (Children may put a node in more than one place), to find it again
// after the rows changed. ok is unset for no row.
type treePlace[N comparable] struct {
	node N
	nth  int
	ok   bool
}

func (t *Tree[N]) placeOf(i int) (p treePlace[N]) {
	if i < 0 || i >= len(t.flat) {
		return p
	}
	p.node, p.ok = t.flat[i].node, true
	for _, r := range t.flat[:i] {
		if r.node == p.node {
			p.nth++
		}
	}
	return p
}

// rowOf returns p's row, else its node's first row, or -1.
func (t *Tree[N]) rowOf(p treePlace[N]) int {
	first := -1
	if !p.ok {
		return first
	}
	for i, r := range t.flat {
		if r.node != p.node {
			continue
		}
		if p.nth == 0 {
			return i
		}
		if first < 0 {
			first = i
		}
		p.nth--
	}
	return first
}

// Refresh rebuilds the visible rows after the hierarchy changed,
// keeping expansion and, where the nodes still exist, the selection, the
// keyboard cursor and the anchor of a Shift range. A cursor whose node
// is gone goes to the first selected row, else to row 0. The view does
// not scroll.
func (t *Tree[N]) Refresh() {
	// The selected nodes as a set: looking every row up in a slice of
	// them takes rows x selected steps, a second for each expand with
	// 40,000 rows selected (#259).
	sel := make(map[N]struct{}, len(t.selected))
	for i := range t.selected {
		if i >= 0 && i < len(t.flat) {
			sel[t.flat[i].node] = struct{}{}
		}
	}
	var editNode N
	editing := t.rename.field != nil && t.rename.row < len(t.flat)
	if editing {
		editNode = t.flat[t.rename.row].node
	}
	// A press or a drag names rows by number; they follow their nodes
	// (#306).
	var was []N
	if t.holdsRows() {
		was = t.rowNodes()
	}
	cursor, anchor := t.placeOf(t.cursor), t.placeOf(t.anchor)
	t.flatten()
	var now func(int) int
	if t.holdsRows() {
		now = rowsNow(was, t.rowNodes())
	}
	if editing {
		// The rename follows its node to its new row, or ends with it.
		row := slices.IndexFunc(t.flat, func(r treeRow[N]) bool { return r.node == editNode })
		if row < 0 {
			t.EndEdit(false)
		} else {
			t.rename.row = row
			t.placeEditor()
		}
	}
	clear(t.selected)
	firstSel := -1
	if len(sel) > 0 {
		for i, r := range t.flat {
			if _, ok := sel[r.node]; ok {
				t.selected[i] = true
				if firstSel < 0 {
					firstSel = i
				}
			}
		}
	}
	t.List.replaceRows(len(t.flat), now)
	// The cursor and the anchor follow their nodes, as in
	// ListOf.SetItems: left on their rows, Enter would activate another
	// node than the one selected (#323).
	if cursor.ok {
		if t.cursor = t.rowOf(cursor); t.cursor < 0 {
			t.cursor = max(firstSel, 0)
		}
	}
	if anchor.ok {
		if t.anchor = t.rowOf(anchor); t.anchor < 0 {
			t.anchor = firstSel
		}
		if t.anchor < 0 {
			t.anchor = t.cursor
		}
	}
	if t.rowsChanged != nil {
		t.rowsChanged()
	}
}

// followMove is the followHook. A Tree's selection is kept by node
// (Refresh), so after a move it stands: row arithmetic would select
// other nodes, such as the children of a folder the app moved or, where
// the app sorts them, a neighbor (#323). Moved nodes that became other
// values, as one that holds its path does in another folder, are
// selected where movedTo finds them.
func (t *Tree[N]) followMove(rows []int, to int) func() (int, bool) {
	was, labels := t.rowNodes(), t.rowLabels()
	parents, closed := make([]int, len(t.flat)), make([]bool, len(t.flat))
	for i, r := range t.flat {
		parents[i], closed[i] = r.parent, r.kids && !t.expanded[r.node]
	}
	sel := t.selected[rows[0]]
	had := make(map[N]bool, len(t.selected))
	for _, n := range t.SelectedNodes() {
		had[n] = true
	}
	return func() (int, bool) {
		for _, n := range t.SelectedNodes() {
			if !had[n] {
				return -1, true // OnMove selected another
			}
		}
		at, stay := t.movedTo(rows, to, was, labels, parents, closed)
		if len(at) == 0 {
			return -1, true
		}
		if !sel {
			// A cursor row outside the selection was moved (Alt+arrow).
			clear(t.selected)
		} else if stay >= 0 && !t.selected[stay] {
			return -1, true // OnMove changed the selection
		}
		for _, i := range at {
			t.selected[i] = true
		}
		t.cursor, t.anchor = at[0], at[0]
		return at[0], true
	}
}

// movedTo returns the rows, in order, that the nodes on rows have after
// a move to the gap to; was, labels, parents and closed are what the rows
// showed before it, closed which were folders with their children hidden. A node that is gone is taken for the new one with its label
// if there can be no mistake, and left out otherwise: the application
// may have turned the move down, sorted the nodes or put them in a
// closed folder, and to select another node is worse than to select
// none. stay is the row of a moved node that is still there, or -1.
func (t *Tree[N]) movedTo(rows []int, to int, was []N, labels []string, parents []int, closed []bool) (at []int, stay int) {
	stay = -1
	now := rowsNow(was, t.rowNodes())
	moved := make(map[int]bool, len(rows))
	for _, i := range rows {
		moved[i] = true
		if j := now(i); j >= 0 {
			at = append(at, j)
			if stay < 0 {
				stay = j
			}
		}
	}
	if len(at) == len(rows) {
		slices.Sort(at)
		return at, stay
	}

	// The nodes that went and those that came, by label.
	type change struct {
		moved, other int   // went: how many were moved, and were not
		came         []int // rows
		unsure       bool  // one of them may have been hidden before
	}
	changes := map[string]*change{}
	changeOf := func(label string) *change {
		c := changes[label]
		if c == nil {
			c = &change{}
			changes[label] = c
		}
		return c
	}
	old := make(map[int]bool, len(was))
	for i := range was {
		if j := now(i); j >= 0 {
			old[j] = true
		} else if c := changeOf(labels[i]); moved[i] {
			c.moved++
		} else {
			c.other++
		}
	}
	is := t.rowLabels()
	// A folder that was closed may have had the node all along, and the moved
	// one be hidden in another. Only the folder just before the gap is
	// taken to be open because of the move.
	shut := map[int]bool{}
	for i := range was {
		if closed[i] && i != to-1 {
			if j := now(i); j >= 0 {
				shut[j] = true
			}
		}
	}
	for j, label := range is {
		if p := t.flat[j].parent; p >= 0 && !old[j] && shut[p] {
			shut[j] = true // and what is in it
		}
		if !old[j] {
			c := changeOf(label)
			c.came = append(c.came, j)
			c.unsure = c.unsure || shut[j]
		}
	}
	var unclear []int // moved rows whose label others have too
	done := map[string]bool{}
	for _, i := range rows {
		if now(i) >= 0 || done[labels[i]] {
			continue
		}
		if c := changes[labels[i]]; c.other > 0 {
			unclear = append(unclear, i)
		} else if len(c.came) == c.moved && !c.unsure {
			done[labels[i]] = true
			at = append(at, c.came...)
		}
	}

	// Those are where the move puts them if every row now reads as it
	// does after the move, open folders taking along what is in them,
	// and not as before it.
	if len(unclear) > 0 && len(is) == len(labels) && !slices.Equal(is, labels) {
		order := make([]int, len(labels))
		var block []int
		in := make([]bool, len(labels))
		for i := range order {
			order[i] = i
			if in[i] = moved[i] || parents[i] >= 0 && in[parents[i]]; in[i] {
				block = append(block, i)
			}
		}
		order = MoveRows(order, block, to)
		same := true
		for j, i := range order {
			same = same && is[j] == labels[i]
		}
		if same {
			for _, i := range unclear {
				at = append(at, slices.Index(order, i))
			}
		}
	}
	slices.Sort(at)
	return at, stay
}

// rowLabels returns the label of each row's node.
func (t *Tree[N]) rowLabels() []string {
	out := make([]string, len(t.flat))
	for i, r := range t.flat {
		out[i] = t.rowLabel(r.node)
	}
	return out
}

// rowNodes returns the node on each row.
func (t *Tree[N]) rowNodes() []N {
	out := make([]N, len(t.flat))
	for i, r := range t.flat {
		out[i] = r.node
	}
	return out
}

func (t *Tree[N]) hasKids(n N) bool {
	if t.HasChildren != nil {
		return t.HasChildren(n)
	}
	return len(t.Children(n)) > 0
}

func (t *Tree[N]) flatten() {
	t.flat = t.flat[:0]
	// Walk with an explicit stack, not recursion, so a very deep
	// hierarchy cannot overflow the goroutine stack. onPath holds the
	// expanded ancestors of the current level: a node that is already
	// one of its own ancestors (a cycle in the data, such as a symlink
	// back to a parent folder) is shown as a leaf, not walked again
	// (#218).
	type level struct {
		ns     []N
		i      int
		depth  int
		parent int // row index of the node whose children ns are
	}
	onPath := map[N]bool{}
	stack := []level{{ns: t.roots, parent: -1}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.i >= len(top.ns) {
			if top.parent >= 0 {
				delete(onPath, t.flat[top.parent].node)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		n := top.ns[top.i]
		top.i++
		idx := len(t.flat)
		cyclic := onPath[n]
		t.flat = append(t.flat, treeRow[N]{node: n, depth: top.depth, parent: top.parent, kids: !cyclic && t.hasKids(n)})
		if !cyclic && t.expanded[n] {
			onPath[n] = true
			stack = append(stack, level{ns: t.Children(n), depth: top.depth + 1, parent: idx})
		}
	}
	// The row count goes through List.SetCount (Refresh, Attached), not
	// set here: SetCount ends a reorder drag when the count changes,
	// and would see no change if flatten had set it already (#209).
}

// Node returns the node shown on row i.
func (t *Tree[N]) Node(i int) N { return t.flat[i].node }

// SelectedNodes returns the selected nodes.
func (t *Tree[N]) SelectedNodes() []N {
	var out []N
	for _, i := range t.Selected() {
		if i < len(t.flat) {
			out = append(out, t.flat[i].node)
		}
	}
	return out
}

// springOpen returns what opens row i's node when a drag hovers over
// it, or nil for a leaf or an open node.
func (t *Tree[N]) springOpen(i int) func() {
	if i < 0 || i >= len(t.flat) || !t.flat[i].kids || t.expanded[t.flat[i].node] {
		return nil
	}
	n := t.flat[i].node
	return func() { t.SetExpanded(n, true) }
}

// DropPlace says where a drop into a gap (DropAt.On not set) goes in
// the hierarchy: into parent's children (top set: among the top-level
// nodes, parent unset) at index, counted in the children before the
// drop. A gap takes the parent of the row below it; the gap after the
// last row is the end of the top level. For a drop onto a row (On) it
// returns that row's node and index -1.
func (t *Tree[N]) DropPlace(at DropAt) (parent N, top bool, index int) {
	if at.On {
		if at.Index >= 0 && at.Index < len(t.flat) {
			return t.flat[at.Index].node, false, -1
		}
		return parent, true, len(t.roots)
	}
	g := at.Index
	if g < 0 || g >= len(t.flat) {
		return parent, true, len(t.roots)
	}
	p := t.flat[g].parent
	for j := p + 1; j < g; j++ {
		if t.flat[j].parent == p {
			index++
		}
	}
	if p < 0 {
		return parent, true, index
	}
	return t.flat[p].node, false, index
}

// Expanded reports whether n is expanded.
func (t *Tree[N]) Expanded(n N) bool { return t.expanded[n] }

// SetExpanded expands or collapses n, keeping the keyboard cursor on
// the same node. Unlike most setters it calls OnExpand, when the state
// changes. For many nodes at once use SetExpandedNodes.
func (t *Tree[N]) SetExpanded(n N, open bool) { t.SetExpandedNodes([]N{n}, open) }

// SetExpandedNodes is SetExpanded for many nodes, as an "Expand All" or
// "Collapse All" menu item needs: the rows are rebuilt once, not once
// for each node, which takes seconds with thousands of them. A node
// need not be visible: one inside a closed node shows open when that is
// opened. OnExpand is called, after the rows are rebuilt, for each node
// whose state changed, in the order of nodes.
//
// Experimental: new in 0.7.
func (t *Tree[N]) SetExpandedNodes(nodes []N, open bool) {
	var changed []N
	for _, n := range nodes {
		if t.expanded[n] == open {
			continue
		}
		if open {
			t.expanded[n] = true
		} else {
			delete(t.expanded, n)
		}
		changed = append(changed, n)
	}
	if len(changed) == 0 {
		return
	}
	// Refresh keeps the cursor and the anchor on their nodes. A collapse
	// that hides the cursor's node leaves the cursor on its row.
	row, cur, anc := t.cursor, t.placeOf(t.cursor), t.placeOf(t.anchor)
	t.Refresh()
	if cur.ok && t.rowOf(cur) < 0 {
		t.cursor = min(row, max(0, t.count-1))
	}
	if t.rowOf(anc) < 0 {
		t.anchor = t.cursor
	}
	for _, n := range changed {
		if t.OnExpand != nil {
			t.OnExpand(n, open)
		}
	}
}

// Attached builds the rows once a theme is known.
func (t *Tree[N]) Attached() {
	// The nodes may have changed while the tree was out of its Root. Then
	// it takes them as Refresh does, so that a waiting drop follows its
	// node (#344). Unchanged rows are left alone: Refresh selects every
	// row of a node that is shown twice.
	old := slices.Clone(t.flat)
	was := t.rowNodes()
	t.flatten()
	if !slices.Equal(was, t.rowNodes()) {
		t.flat = old
		t.Refresh()
		return
	}
	t.List.SetCount(len(t.flat))
	if t.rowsChanged != nil {
		t.rowsChanged()
	}
}

// paintRow draws row i, laid out left to right from the indent and
// mirrored within r in a right-to-left tree.
func (t *Tree[N]) paintRow(p *Painter, i int, r gfx.Rect, st RowState) {
	if i >= len(t.flat) {
		return
	}
	th := p.Theme
	row := t.flat[i]
	rtl := t.rtl()
	m := func(g gfx.Rect) gfx.Rect {
		if rtl {
			g.X = 2*r.X + r.W - g.X - g.W
		}
		return g
	}
	x := th.Padding*0.5 + float64(row.depth)*t.indent
	col := th.Text
	if st.Selected {
		col = th.SelectionText
	}
	if row.kids {
		dir, cx := 0, r.X+x+7 // closed: toward the end
		if rtl {
			dir, cx = 2, 2*r.X+r.W-cx
		}
		if t.expanded[row.node] {
			dir = 1
		}
		p.Chevron(cx, r.Y+r.H/2, 8, dir, 1.5, Mix(col, th.Field, 0.25))
	}
	x += 18
	if t.Checkable {
		var box gfx.Rect
		box, x = t.checkBox(i, r, x)
		paintCheck(p, m(box), t.rowCheck(i), t.Disabled())
	}
	if t.Icon != nil {
		if ic := t.Icon(row.node); ic != nil {
			is := min(16, r.H-6)
			ic(p, m(gfx.Rect{X: r.X + x, Y: r.Y + (r.H-is)/2, W: is, H: is}), Mix(col, th.Field, 0.15))
			x += is + 6
		}
	}
	box := m(gfx.Rect{X: r.X + x, W: max(1, r.W-x-4)})
	lay := t.labelLayout(th.Body(), i, t.rowLabel(row.node), text.Options{MaxWidth: box.W, Truncate: true, Align: t.visualAlign(text.AlignStart)})
	p.DrawLayout(lay, box.X, r.Y+(r.H-lay.Height)/2, col)
}

// treeLabel is a row's label as laid out for what it holds.
type treeLabel struct {
	s    string
	face *text.Face
	opt  text.Options
	lay  *text.Layout
}

// labelLayout lays out row i's label, or returns the layout of the last time
// if nothing changed: most rows are painted many times while the tree scrolls.
func (t *Tree[N]) labelLayout(face *text.Face, i int, s string, opt text.Options) *text.Layout {
	if l, ok := t.labels[i]; ok && l.s == s && l.face == face && l.opt == opt {
		return l.lay
	}
	if t.labels == nil || len(t.labels) > 512 {
		t.labels = map[int]treeLabel{}
	}
	lay := face.Layout(s, opt)
	t.labels[i] = treeLabel{s, face, opt, lay}
	return lay
}

// editBox returns where row i's rename field goes within the row r:
// over the label, after the indent, arrow and icon.
func (t *Tree[N]) editBox(i int, r gfx.Rect) gfx.Rect {
	th := t.Theme()
	if th == nil || i >= len(t.flat) {
		return r
	}
	x := th.Padding*0.5 + float64(t.flat[i].depth)*t.indent + 18
	if t.Checkable {
		_, x = t.checkBox(i, r, x)
	}
	if t.Icon != nil && t.Icon(t.flat[i].node) != nil {
		x += min(16, r.H-6) + 6
	}
	// The field's text starts its padding in: line it up with the label.
	x = max(0, x-th.Padding)
	b := gfx.Rect{X: r.X + x, Y: r.Y, W: max(1, r.W-x), H: r.H}
	if t.rtl() {
		b.X = 2*r.X + r.W - b.X - b.W
	}
	return b
}

// Event handles an input event for the Tree and reports whether it used it (Widget).
func (t *Tree[N]) Event(e Event) bool {
	if t.rename.field != nil {
		return t.List.Event(e) // keys left by the rename field do not expand or collapse
	}
	switch e := e.(type) {
	case *PointerEvent:
		if e.Kind == PointerDown && e.Button == window.ButtonLeft && t.s.barAt(e.Pos) == 0 {
			if i := t.rowAt(e.Pos); i >= 0 {
				row := t.flat[i]
				x0 := t.Theme().Padding*0.5 + float64(row.depth)*t.indent
				px := e.Pos.X
				if t.rtl() {
					px = t.rect.W - px // the arrow, mirrored
				}
				inCol := true
				if t.colSpan != nil {
					cx, cw := t.colSpan() // the tree column of a TreeTable
					px -= cx
					inCol = px >= 0 && px < cw // arrow and box are clipped to it
				}
				if row.kids && (e.Clicks == 2 || (inCol && px >= x0 && px < x0+18)) {
					if e.Clicks != 2 {
						t.List.Event(e)       // select it too
						t.rename.slowRow = -1 // a click on the arrow renames nothing
					}
					t.SetExpanded(row.node, !t.expanded[row.node])
					return true
				}
				if t.Checkable && e.Clicks != 2 && inCol {
					_, h := t.rowSpan(i)
					box, _ := t.checkBox(i, gfx.Rect{H: h}, x0+18)
					if px >= box.X-2 && px < box.X+box.W+2 {
						p := t.placeOf(i)
						t.List.Event(e)       // select it too
						t.rename.slowRow = -1 // a click on the box renames nothing
						// OnSelect may have changed the rows (#324).
						if j := t.rowOf(p); j >= 0 {
							t.toggleRow(j)
						}
						return true
					}
				}
			}
		}
	case *KeyEvent:
		if e.Pressed && t.cursor < len(t.flat) && !commandMods(e) {
			row := t.flat[t.cursor]
			switch t.visualKey(e.Key) {
			case window.KeyRight:
				if row.kids && !t.expanded[row.node] {
					t.SetExpanded(row.node, true)
				} else if t.cursor+1 < len(t.flat) && t.flat[t.cursor+1].parent == t.cursor {
					// A folder without children, or still loading them,
					// has nowhere to go to.
					t.pick(t.cursor+1, 0, false)
				}
				return true
			case window.KeySpace:
				if t.Checkable && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 && !t.typingAhead() {
					t.toggleRow(t.cursor)
					return true
				}
			case window.KeyLeft:
				if row.kids && t.expanded[row.node] {
					t.SetExpanded(row.node, false)
				} else if row.parent >= 0 {
					t.pick(row.parent, 0, false)
				}
				return true
			}
		}
	}
	return t.List.Event(e)
}
