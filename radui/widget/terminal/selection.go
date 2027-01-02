package terminal

import (
	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Selection units: characters, words (double-click) and lines
// (triple-click).
const (
	selChars = iota
	selWords
	selLines
)

// selection is the selected text. a is the anchor and b the moving end,
// both column boundaries (Col from 0 to cols) on stable lines, so the
// selection stays on its text while output arrives. wa and wb are the
// word or line the selection started on, kept whole while dragging.
// In a block the columns are those of the grid, which are not the cells of a
// row that is drawn in another order or twice as wide (see rowLayout).
type selection struct {
	on     bool
	block  bool
	unit   int
	a, b   vt.Pos
	wa, wb vt.Pos
	// before are the cells left of a, b, wa and wb, while a resize keeps
	// all of them on their text: see resized.
	before [4]vt.Pos
	kept   [4]bool // which of before are in use
}

// bounds returns the selection's boundaries, in the order of before.
func (s *selection) bounds() [4]*vt.Pos { return [4]*vt.Pos{&s.a, &s.b, &s.wa, &s.wb} }

// track returns the positions the screen keeps on their text when it
// resizes.
func (s *selection) track() []*vt.Pos {
	if !s.on {
		return nil
	}
	var track []*vt.Pos
	for i, p := range s.bounds() {
		track = append(track, p)
		if s.kept[i] = p.Col > 0; s.kept[i] {
			s.before[i] = vt.Pos{Line: p.Line, Col: p.Col - 1}
			track = append(track, &s.before[i])
		}
	}
	return track
}

// resized is called when the screen has a new size, cols wide. It keeps
// positions on a cell, so a boundary right of the last column is given as
// that column, where the cell before it is too.
func (s *selection) resized(cols int) {
	for i, p := range s.bounds() {
		if s.kept[i] && p.Col == cols-1 && *p == s.before[i] {
			p.Col = cols
		}
	}
	s.kept = [4]bool{}
}

// ordered returns the selection's start and end boundaries.
func (s *selection) ordered() (lo, hi vt.Pos) {
	if s.b.Less(s.a) {
		return s.b, s.a
	}
	return s.a, s.b
}

// empty reports whether nothing is selected.
func (s *selection) empty() bool { return !s.on || s.a == s.b }

// dropGone clears a selection whose text left the history.
func (s *selection) dropGone(first int64) {
	if s.on {
		if lo, _ := s.ordered(); lo.Line < first {
			*s = selection{}
		}
	}
}

// selected reports whether the cell at p, in a row laid out as l, is selected.
func (c *core) selected(p vt.Pos, l *rowLayout) bool {
	s := &c.sel
	if s.empty() {
		return false
	}
	lo, hi := s.ordered()
	if p.Line < lo.Line || p.Line > hi.Line {
		return false
	}
	if s.block {
		v := l.col(p.Col) * l.wide
		return v+l.wide > min(s.a.Col, s.b.Col) && v < max(s.a.Col, s.b.Col)
	}
	return !p.Less(lo) && p.Less(hi)
}

// startSel starts a selection at widget point p.
func (c *core) startSel(p gfx.Point, clicks int, mods window.Mods) {
	cell, edge, across := c.cellAt(p)
	c.sel = selection{on: true, block: mods.Has(window.ModAlt)}
	switch {
	case clicks == 2:
		c.sel.unit = selWords
		c.sel.wa, c.sel.wb = c.wordAround(cell)
	case clicks >= 3:
		if a, b, ok := c.outputAt(cell.Line); ok && mods.Has(window.ModPrimary) {
			c.sel.unit, c.sel.wa, c.sel.wb = selLines, a, b
			break
		}
		c.sel.unit = selLines
		c.sel.wa, c.sel.wb = c.lineAround(cell.Line)
	default:
		at := vt.Pos{Line: cell.Line, Col: edge}
		c.sel.wa, c.sel.wb = at, at
	}
	if c.sel.block {
		c.sel.wa, c.sel.wb = c.onGrid(c.sel.wa, c.sel.wb, across)
	}
	c.sel.a, c.sel.b = c.sel.wa, c.sel.wb
	c.refresh()
}

// extendSel moves the selection's end to widget point p.
func (c *core) extendSel(p gfx.Point) {
	if !c.sel.on {
		return
	}
	cell, edge, across := c.cellAt(p)
	var a, b vt.Pos
	switch c.sel.unit {
	case selWords:
		a, b = c.wordAround(cell)
	case selLines:
		a, b = c.lineAround(cell.Line)
	default:
		a = vt.Pos{Line: cell.Line, Col: edge}
		b = a
	}
	if c.sel.block {
		a, b = c.onGrid(a, b, across)
	}
	c.sel.kept = [4]bool{} // a size that is still waiting has the old ones
	// Keep the unit the selection started on whole.
	if a.Less(c.sel.wa) {
		c.sel.a, c.sel.b = c.sel.wb, a
	} else {
		if b.Less(c.sel.wb) {
			b = c.sel.wb
		}
		c.sel.a, c.sel.b = c.sel.wa, b
	}
	c.refresh()
}

// wordAround returns the boundaries of the word at cell p, or of the
// cell alone when it is not in a word.
func (c *core) wordAround(p vt.Pos) (vt.Pos, vt.Pos) {
	if !c.scr.IsWordAt(p) {
		return p, vt.Pos{Line: p.Line, Col: p.Col + 1}
	}
	a, b := c.scr.WordAt(p)
	b.Col++
	return a, b
}

// lineAround returns the boundaries of the logical line (rows joined
// by soft wraps) holding line ln.
func (c *core) lineAround(ln int64) (vt.Pos, vt.Pos) {
	a, b := ln, ln
	first, last := c.scr.FirstLine(), c.scr.LastLine()
	for a > first && wrapped(c.scr.AbsLine(a-1)) {
		a--
	}
	for b < last && wrapped(c.scr.AbsLine(b)) {
		b++
	}
	return vt.Pos{Line: a}, vt.Pos{Line: b, Col: c.cols}
}

func wrapped(l []vt.Cell) bool { return len(l) > 0 && l[len(l)-1].Wrapped }

// selectedText is the selection as plain text: soft-wrapped rows are
// joined, hard line ends become "\n" and trailing blanks are dropped.
func (c *core) selectedText() string {
	if c.sel.empty() {
		return ""
	}
	lo, hi := c.sel.ordered()
	if c.sel.block {
		a, b := min(c.sel.a.Col, c.sel.b.Col), max(c.sel.a.Col, c.sel.b.Col)
		if a == b {
			return ""
		}
		return c.boxText(lo.Line, hi.Line, a, b)
	}
	end := vt.Pos{Line: hi.Line, Col: hi.Col - 1}
	if hi.Col == 0 {
		// Ends at the start of a line: the line break before it.
		if hi.Line == lo.Line {
			return ""
		}
		end = vt.Pos{Line: hi.Line - 1, Col: c.cols - 1}
		var s string
		if !end.Less(lo) {
			s = c.scr.Text(lo, end)
		}
		if !wrapped(c.scr.AbsLine(hi.Line - 1)) {
			s += "\n"
		}
		return s
	}
	return c.scr.Text(lo, end)
}

// selectAll selects the whole history and screen.
func (c *core) selectAll() {
	c.sel = selection{on: true, a: vt.Pos{Line: c.scr.FirstLine()}, b: vt.Pos{Line: c.scr.LastLine(), Col: c.cols}}
	c.sel.wa, c.sel.wb = c.sel.a, c.sel.b
	c.refresh()
	c.selectionDone()
}

// clearSel removes the selection.
func (c *core) clearSel() {
	if c.sel.on {
		c.sel = selection{}
		c.refresh()
	}
}
