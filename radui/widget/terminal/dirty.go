package terminal

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
)

// Repainting only what changed.
//
// Everything a row shows depends on that row alone (paintRow clips it),
// apart from what rowKey.blocks, rowKey.pictures and the cursor say, so the
// core keeps a key for each row in view that says what the row shows. After
// anything changes, refresh works the keys out again and asks for the rows
// whose key is another to be repainted. When the rows
// moved (new output at the end, or the user scrolling) the Root is asked
// to copy their pixels, and only the rows that came into view and those
// that changed are painted.
//
// The keys are of what the next frame will show, not the last one: damage
// adds up in the Root until the frame, so refresh may run any number of
// times between two frames.

// rowKey is what a row in view shows. Rows with equal keys look the same.
type rowKey struct {
	// text identifies the row's cells: a number given to a screen row
	// each time it changes, or for a line of the history its stable
	// number with the top bit set. shownKey.edits says when such a line
	// changed.
	text uint64
	// selA and selB are the selected columns, both 0 for none.
	selA, selB int
	marks      uint64 // a hash of the find marks on the row, 0 for none
	link       uint16 // the hovered link, if the row has a part of it
	blocks     uint64 // see blocksKey, and orderKey; the line's size is in its cells
	pictures   uint64 // see picturesKey
	// The cursor and the text an input method composes, on its row. On
	// sized text the cursor is on all rows of the block.
	// cursorX is the column plus one, also while the cursor is hidden:
	// screen readers follow it, and hear of changes with a repaint.
	cursorX int
	cursor  uint8
	preedit string
}

const historyText = 1 << 63

// shownKey is what the whole widget's look depends on.
type shownKey struct {
	size                      widget.Size
	fg, bg, cur, selFG, selBG gfx.Color
	colors                    uint64 // the 256 colours: programs' changes
	look                      uint64 // core.lookGen
	cols, rows                int
	edits                     int // vt.Screen.HistoryEdits
}

// barKey is what the scroll bar looks like.
type barKey struct {
	thumb   gfx.Rect
	hot, ok bool
	marks   promptMarksKey
}

// shown is what the widget shows, as of the last refresh.
type shown struct {
	ok   bool
	all  shownKey
	rows []rowKey
	frac int // device pixels of the first row scrolled off
	bar  barKey
}

// refresh asks for a repaint of what changed since the last refresh.
// Whatever changes the picture calls it, except for what repaints the
// widget whole anyway.
func (c *core) refresh() {
	c.updateMarks()
	c.syncBlink()
	if c.cw <= 0 || c.base.Root() == nil {
		c.syncText()
		c.shown.ok = false
		c.base.Invalidate()
		return
	}
	c.syncPictures(false)
	c.syncText()
	old := &c.shown
	now := shown{ok: true, rows: c.shownNext[:0], frac: c.fracPx()}
	now.all = shownKey{size: c.base.Size(), look: c.lookGen, cols: c.cols, rows: c.rows, edits: c.scr.HistoryEdits()}
	a := &now.all
	a.fg, a.bg, a.cur, a.selFG, a.selBG = c.shownColors()
	a.colors = c.ovVer
	strip, thumb, hot, ok := c.bar.Look()
	now.bar = barKey{thumb, hot, ok, c.marksKey(trackPx(strip, c.mScale))}
	now.rows = c.rowKeys(now.rows, now.frac)
	defer func() { c.shownNext, c.shown = old.rows, now }()

	if !old.ok || old.all != now.all {
		c.base.Invalidate()
		return
	}
	h := c.cellPx[1]
	// How far the rows moved: by whole rows, and by the parts scrolled
	// off.
	delta := c.movedRows(old.rows, now.rows)
	move := delta*h + now.frac - old.frac
	wr := c.base.WindowRect()
	origin, view := c.viewPx(wr.X*c.mScale, wr.Y*c.mScale)
	y := float64(origin.Y)/c.mScale - wr.Y // the grid's top in the widget
	if move != 0 {
		area := gfx.Rect{Y: y, W: a.size.W, H: float64(view.Dy()) / c.mScale}
		if now.bar.ok {
			area.W = strip.X // the bar stays; its strip is repainted
		}
		if old.bar.ok != now.bar.ok || strip.X < pad || !termhook.Scrolled(c.base, area, gfx.Point{Y: float64(move) / c.mScale}) {
			c.base.Invalidate()
			return
		}
	}
	// A row cut off by the view's edge was not copied whole.
	cut := func(i, frac int) bool { return i*h-frac < 0 || (i+1)*h-frac > view.Max.Y }
	from := -1
	for i := 0; i <= len(now.rows); i++ {
		changed := false
		if i < len(now.rows) {
			j := i + delta
			changed = j < 0 || j >= len(old.rows) || old.rows[j] != now.rows[i] ||
				move != 0 && (cut(j, old.frac) || cut(i, now.frac))
		}
		if changed && from < 0 {
			from = i
		}
		if !changed && from >= 0 {
			y0, y1 := max(0, from*h-now.frac), min(view.Max.Y, i*h-now.frac)
			if y1 > y0 {
				termhook.Invalidate(c.base, gfx.Rect{Y: y + float64(y0)/c.mScale, W: a.size.W, H: float64(y1-y0) / c.mScale})
			}
			from = -1
		}
	}
	if old.bar != now.bar || move != 0 && now.bar.ok {
		termhook.Invalidate(c.base, strip)
	}
}

// syncText gives each screen row that changed a new number. The numbers
// move with the rows when the screen scrolls.
func (c *core) syncText() {
	ids := c.textIDs
	if len(ids) != c.rows {
		ids = make([]uint64, c.rows)
		c.textIDs = ids
		for y := range ids {
			ids[y] = c.newID()
		}
	}
	if n := c.scr.Shifted(); n > 0 && n < len(ids) {
		copy(ids, ids[n:])
	}
	for y := range ids {
		if c.scr.Dirty(y) {
			ids[y] = c.newID()
		}
	}
	c.scr.ClearDirty()
}

func (c *core) newID() uint64 {
	c.lastID++
	return c.lastID
}

// rowKeys appends the keys of the rows in view, the first of which has
// frac pixels scrolled off.
func (c *core) rowKeys(rows []rowKey, frac int) []rowKey {
	n := c.rows
	if frac > 0 {
		n++
	}
	first, screen := c.firstShown(), c.scr.LastLine()-int64(c.rows)+1
	cursor := c.cursorLine()
	for i := range n {
		ln := first + int64(i)
		var k rowKey
		if y := ln - screen; y >= 0 && y < int64(c.rows) {
			k.text = c.textIDs[y]
		} else {
			k.text = historyText | uint64(ln)
		}
		k.selA, k.selB = c.sel.cols(ln, c.cols)
		for _, s := range c.findMark.line(ln) {
			k.marks = s.hash(k.marks, ln)
		}
		if c.hoverLink != 0 {
			for _, cell := range c.scr.AbsLine(ln) {
				if cell.Link == c.hoverLink {
					k.link = c.hoverLink
					break
				}
			}
		}
		if c.opt.TextSizing {
			k.blocks = c.blocksKey(ln)
		}
		k.pictures = c.picturesKey(ln)
		if o := c.scr.Order(ln); o != nil {
			k.blocks = mix64(k.blocks, orderKey(o))
		}
		if ln == cursor && c.showCursor {
			x, _ := c.scr.Cursor()
			k.cursorX, k.cursor, k.preedit = x+1, c.cursorLook(), c.preedit
		} else if c.opt.TextSizing && c.showCursor {
			if a, b, _, _ := c.cursorCells(ln); a < b {
				k.cursorX, k.cursor = a+1, c.cursorLook()
			}
		}
		rows = append(rows, k)
	}
	return rows
}

// movedRows returns how many rows the text in view moved up: row i of now
// was row i+n of old. It is 0 unless more rows are found again that way
// than in their place.
func (c *core) movedRows(old, now []rowKey) int {
	// The common case: nothing moved.
	same := 0
	for i := range min(len(old), len(now)) {
		if old[i].text == now[i].text {
			same++
		}
	}
	if same > len(now)/2 {
		return 0
	}
	if c.oldRow == nil {
		c.oldRow = map[uint64]int{}
	}
	clear(c.oldRow)
	for j, k := range old {
		c.oldRow[k.text] = j
	}
	// Texts move together, but a scroll region may leave several moves.
	c.votes = slices.Grow(c.votes[:0], len(old)+len(now))[:len(old)+len(now)]
	votes := c.votes
	clear(votes)
	best, n := 0, same
	for i, k := range now {
		if j, ok := c.oldRow[k.text]; ok {
			v := &votes[j-i+len(now)]
			if *v++; *v > n {
				best, n = j-i, *v
			}
		}
	}
	return best
}

// blinkTime is how long a blinking cursor stays on, and off, as in
// package widget's text fields.
const blinkTime = 530 * time.Millisecond

// syncBlink starts or stops the cursor's blinking as the program and the
// focus have it. A cursor that moved is on for at least a blinkTime.
func (c *core) syncBlink() {
	m := c.scr.Modes()
	r := c.base.Root()
	want := c.showCursor && m.CursorVisible && m.CursorBlink && c.base.Focused() && r != nil
	x, y := c.scr.Cursor()
	at := [2]int{x, y}
	if want && c.stopBlink != nil && c.blinkRoot == r {
		if at != c.blinkAt {
			c.blinkOff, c.blinkAt, c.blinkMoved = false, at, true
		}
		return
	}
	if c.stopBlink != nil {
		c.stopBlink()
		c.stopBlink = nil
	}
	c.blinkOff, c.blinkAt, c.blinkMoved, c.blinkRoot = false, at, false, r
	if !want {
		return
	}
	var tick func()
	tick = func() {
		c.stopBlink = nil
		if c.base.Root() != r {
			return
		}
		if !c.blinkMoved {
			c.blinkOff = !c.blinkOff
		}
		c.blinkMoved = false
		c.stopBlink = r.After(blinkTime, tick)
		c.refresh()
	}
	c.stopBlink = r.After(blinkTime, tick)
}

// hash mixes the part of the mark on line ln into h.
func (s markSpan) hash(h uint64, ln int64) uint64 {
	a, b := 0, math.MaxInt32
	if s.a.Line == ln {
		a = s.a.Col
	}
	if s.b.Line == ln {
		b = s.b.Col
	}
	cur := uint64(1)
	if s.cur {
		cur = 2
	}
	for _, v := range [3]uint64{uint64(a), uint64(b), cur} {
		h = (h ^ v) * 0x100000001b3
		h ^= h >> 29
	}
	return h
}

// cols returns the selected columns of line ln, from a to b (b not
// included), or 0, 0 for none, in a grid cols wide.
func (s *selection) cols(ln int64, cols int) (a, b int) {
	if s.empty() {
		return 0, 0
	}
	lo, hi := s.ordered()
	if ln < lo.Line || ln > hi.Line {
		return 0, 0
	}
	if s.block {
		a, b = min(s.a.Col, s.b.Col), max(s.a.Col, s.b.Col)
	} else {
		a, b = 0, cols
		if ln == lo.Line {
			a = lo.Col
		}
		if ln == hi.Line {
			b = min(b, hi.Col)
		}
	}
	if a >= b {
		return 0, 0
	}
	return a, b
}
