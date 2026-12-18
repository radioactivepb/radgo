package widget

import (
	"slices"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// CheckState is the state of a check box that can be partly on: that
// of a parent row in a checkable Tree (Tree.Checkable).
type CheckState uint8

// CheckState values.
const (
	CheckOff   CheckState = iota // unchecked
	CheckOn                      // checked
	CheckMixed                   // some of what is inside is checked, some not
)

// treeChecks holds the check marks of a checkable Tree. A mark records
// a node that was checked or unchecked, unlike its parent, with the
// path to it; every node without a mark takes its parent's state, and
// the top-level nodes are unchecked by default. So checking a folder
// checks everything in it, loaded or not, without walking it, and a
// node shows mixed while marks lie below it.
type treeChecks[N comparable] struct {
	marks map[N]treeMark[N]
	below map[N]int // for each node, how many marks lie below it; nil when stale
}

type treeMark[N comparable] struct {
	on   bool
	path []N // the node's ancestors, top-level node first
}

// belowCount returns how many marks lie below n.
func (t *Tree[N]) belowCount(n N) int {
	c := &t.checks
	if len(c.marks) == 0 {
		return 0
	}
	if c.below == nil {
		c.below = map[N]int{}
		for _, m := range c.marks {
			for _, a := range m.path {
				c.below[a]++
			}
		}
	}
	return c.below[n]
}

// rowPath returns the nodes above row i, top-level node first.
func (t *Tree[N]) rowPath(i int) []N {
	var path []N
	for p := t.flat[i].parent; p >= 0; p = t.flat[p].parent {
		path = append(path, t.flat[p].node)
	}
	slices.Reverse(path)
	return path
}

// rowOn reports whether row i is checked, by its own mark or else the
// nearest mark above it; -1 is above the top level, unchecked.
func (t *Tree[N]) rowOn(i int) bool {
	for ; i >= 0; i = t.flat[i].parent {
		if m, ok := t.checks.marks[t.flat[i].node]; ok {
			return m.on
		}
	}
	return false
}

// rowCheck returns the check state of row i.
func (t *Tree[N]) rowCheck(i int) CheckState {
	if t.belowCount(t.flat[i].node) > 0 {
		return CheckMixed
	}
	if t.rowOn(i) {
		return CheckOn
	}
	return CheckOff
}

// markRow checks or unchecks row i and everything below it.
func (t *Tree[N]) markRow(i int, on bool) {
	c := &t.checks
	n := t.flat[i].node
	for k, m := range c.marks {
		if k == n || slices.Contains(m.path, n) {
			delete(c.marks, k)
		}
	}
	if on != t.rowOn(t.flat[i].parent) {
		if c.marks == nil {
			c.marks = map[N]treeMark[N]{}
		}
		c.marks[n] = treeMark[N]{on: on, path: t.rowPath(i)}
	}
	c.below = nil
}

// setRowCheck checks or unchecks row i and everything below it, then
// gives each row above it the state of all its children when they now
// agree, so that a folder whose items are all checked shows checked.
func (t *Tree[N]) setRowCheck(i int, on bool) {
	t.markRow(i, on)
	for p := t.flat[i].parent; p >= 0; p = t.flat[p].parent {
		pOn := t.rowOn(p)
		kids := t.Children(t.flat[p].node)
		agree := len(kids) > 0
		for _, k := range kids {
			kOn := pOn
			if m, ok := t.checks.marks[k]; ok {
				kOn = m.on
			}
			if kOn != on || t.belowCount(k) > 0 {
				agree = false
				break
			}
		}
		if !agree {
			break
		}
		t.markRow(p, on)
	}
	t.Invalidate()
}

// toggleRow is the user checking or unchecking row i: a mixed or
// unchecked row becomes checked, a checked one unchecked.
func (t *Tree[N]) toggleRow(i int) {
	on := t.rowCheck(i) != CheckOn
	t.setRowCheck(i, on)
	if t.OnCheck != nil {
		t.OnCheck(t.flat[i].node, on)
	}
}

// CheckState returns the state of n's check box, and whether n is on a
// shown row (see Node); for a node that is not, it returns CheckOff and
// false.
func (t *Tree[N]) CheckState(n N) (CheckState, bool) {
	for i, r := range t.flat {
		if r.node == n {
			return t.rowCheck(i), true
		}
	}
	return CheckOff, false
}

// SetChecked checks or unchecks n and everything inside it, as a click
// on its check box does but without calling OnCheck, and reports
// whether n was found among the shown rows (expand its ancestors first
// with SetExpanded). The rows above n become checked or unchecked when
// all their children now agree, and mixed otherwise.
func (t *Tree[N]) SetChecked(n N, on bool) bool {
	for i, r := range t.flat {
		if r.node == n {
			t.setRowCheck(i, on)
			return true
		}
	}
	return false
}

// ClearChecks unchecks every node.
func (t *Tree[N]) ClearChecks() {
	clear(t.checks.marks)
	t.checks.below = nil
	t.Invalidate()
}

// CheckedNodes returns the checked nodes that are not inside another
// checked node, in tree order: a checked folder stands for everything
// in it, which is not listed, loaded or walked. Only mixed nodes have
// their Children asked for. To list every checked leaf, walk the
// returned nodes' children.
func (t *Tree[N]) CheckedNodes() []N {
	if len(t.checks.marks) == 0 {
		return nil
	}
	var out []N
	onPath := map[N]bool{}
	var visit func(ns []N, inherit bool)
	visit = func(ns []N, inherit bool) {
		for _, n := range ns {
			on := inherit
			if m, ok := t.checks.marks[n]; ok {
				on = m.on
			}
			if t.belowCount(n) == 0 || onPath[n] {
				if on {
					out = append(out, n)
				}
				continue
			}
			// Mixed: only nodes on the path to a mark are walked, so
			// the recursion is no deeper than the deepest mark.
			onPath[n] = true
			visit(t.Children(n), on)
			delete(onPath, n)
		}
	}
	visit(t.roots, false)
	return out
}

// checkBox returns where row i's check box goes within the row r,
// before mirroring, and the x at which the content after it starts.
func (t *Tree[N]) checkBox(i int, r gfx.Rect, x float64) (gfx.Rect, float64) {
	s := min(14, r.H-6)
	return gfx.Rect{X: r.X + x, Y: r.Y + (r.H-s)/2, W: s, H: s}, x + s + 6
}

// paintCheck draws a check box in box in state st.
func paintCheck(p *Painter, box gfx.Rect, st CheckState, disabled bool) {
	th := p.Theme
	accent := th.Accent
	if disabled {
		accent = Mix(th.Accent, th.Window, 0.55)
	}
	switch st {
	case CheckOn:
		p.FillRound(box, 3, accent)
		p.Check(box.Inset(1), 2, th.AccentText)
	case CheckMixed:
		p.FillRound(box, 3, accent)
		y := box.Y + box.H/2
		p.Line(box.X+box.W*0.25, y, box.X+box.W*0.75, y, 2, th.AccentText)
	default:
		p.FillRound(box, 3, th.Field)
		p.StrokeRound(box, 3, 1, th.BorderStrong)
	}
}

// typingAhead reports whether a type-ahead search is under way, in
// which a space is part of the search, not a toggle.
func (t *Tree[N]) typingAhead() bool {
	if t.rename.ahead == "" {
		return false
	}
	now := t.rename.aheadAt
	if r := t.root; r != nil {
		now = r.now()
	}
	return now.Sub(t.rename.aheadAt) <= typeAheadPause
}
