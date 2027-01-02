package widget

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A Table with ScrollSideways set scrolls its columns with the scroll
// state of its list, whose horizontal axis is on then: the list keeps the
// table's width, with both scroll bars at its edges, and the table draws
// the header and the cells moved by the offset. The offset counts from
// the side the columns start at, so colX takes it off in either direction.

// tableSide is the state of a Table that scrolls sideways.
type tableSide struct {
	last   float64 // the offset the table was last told of
	reveal int     // 1 + the column to show once the table is laid out

	// While a column is resized or moved by dragging: from is the offset
	// at the press, x where the pointer is, lo and hi how far it has been
	// either way, from the start edge, and at the offset the edge scrolls
	// to, not rounded to device pixels.
	from, x, lo, hi, at float64
	stop                func() // stops scrolling at the edge, if it does
}

// The view scrolls while a dragged header or column edge is this close to
// its edge, or past it, by sideRate pixels a second for each pixel in it.
const (
	sideEdge    = 16.0
	sideRate    = 12.0
	sideFastest = 1500.0
)

// sideways returns how far the columns are scrolled toward their end.
func (t *Table) sideways() float64 {
	if !t.ScrollSideways || t.list == nil {
		return 0
	}
	return t.list.s.off.X
}

// contentW returns the width of all the columns, at least the table's.
func (t *Table) contentW() float64 {
	if !t.ScrollSideways {
		return t.rect.W
	}
	w := t.colX(-1) + t.sideways() + 1
	if t.drag >= 0 {
		// Making the last column narrower must not pull the view along,
		// and with it the edge away from the pointer.
		w = max(w, t.sideways()+t.rect.W)
	}
	return max(w, t.rect.W)
}

// fairShare returns the width that room gives each of n columns of Width
// 0 that gets more than its MinWidth, after the others took theirs.
func (t *Table) fairShare(room float64, n int) float64 {
	mins := make([]float64, 0, n)
	for _, c := range t.Columns {
		if c.Width <= 0 && !c.Hidden {
			mins = append(mins, c.minW())
		}
	}
	slices.Sort(mins)
	for _, m := range slices.Backward(mins) {
		if m*float64(n) <= room {
			break
		}
		room -= m
		n--
	}
	if n == 0 {
		return 0
	}
	return max(0, room) / float64(n)
}

// outOfView reports whether column i is scrolled out of the table.
func (t *Table) outOfView(i int) bool {
	if !t.ScrollSideways {
		return false
	}
	x := t.colX(i)
	return x+t.widths[i] <= 0 || x >= t.rect.W
}

// accessSide cuts the box of a cell or header, in table coordinates, to
// what shows of it, for assistive technologies: they click its middle. A
// box that is out of view stays where it is, and off is set.
func (t *Table) accessSide(b gfx.Rect) (box gfx.Rect, off bool) {
	if !t.ScrollSideways {
		return b, false
	}
	x0, x1 := max(b.X, 0), min(b.X+b.W, t.rect.W)
	if x1 <= x0 {
		return b, true
	}
	b.X, b.W = x0, x1-x0
	return b, false
}

// ScrollToColumn scrolls sideways the least distance that shows column col
// completely, at once: its start if it is wider than the table. It does
// nothing for a hidden column, or unless ScrollSideways is set.
//
// Experimental: new in 1.4.
func (t *Table) ScrollToColumn(col int) {
	if !t.ScrollSideways || t.list == nil || col < 0 || col >= len(t.Columns) || t.Columns[col].Hidden {
		return
	}
	s := &t.list.s
	if s.view.W <= 0 {
		t.side.reveal = col + 1
		return
	}
	t.syncSide()
	x0 := t.colX(col) + t.sideways() - 1
	x1 := x0 + t.widths[col] + 2
	off := s.off.X
	switch {
	case x0 < off || x1-x0 > s.view.W:
		off = x0
	case x1 > off+s.view.W:
		off = x1 - s.view.W
	case s.stopAnim == nil || s.target.X == off:
		return // shown, and no glide takes it away again
	}
	s.jump(gfx.Point{X: off, Y: s.off.Y})
}

// syncSide brings the widths and the scroll range up to date with Columns
// before the next layout does.
func (t *Table) syncSide() {
	t.placeColumns()
	s := &t.list.s
	s.h, s.startX = t.ScrollSideways, t.ScrollSideways
	s.content.W = t.contentW()
}

// arranged shows the column that ScrollToColumn was asked for before the
// table had a size (arrangeTree).
func (t *Table) arranged() {
	if c := t.side.reveal - 1; c >= 0 && t.list.s.view.W > 0 {
		t.side.reveal = 0
		t.ScrollToColumn(c)
	}
	t.sideScrolled()
}

// sideScrolled redraws the table if it was scrolled sideways since.
func (t *Table) sideScrolled() {
	x := t.sideways()
	if x == t.side.last {
		return
	}
	t.side.last = x
	if r := t.Root(); r != nil && t.hover >= 0 {
		t.hover = t.colAt(t.ToLocal(r.pointer).X)
	}
	t.list.placeEditor()
	t.Invalidate()
}

// sideWheel scrolls sideways by a wheel or touchpad over the header. What
// turns up and down is left to a ScrollView around the table.
func (t *Table) sideWheel(e *PointerEvent) bool {
	if !t.ScrollSideways || e.Scroll.X == 0 && !e.Mods.Has(window.ModShift) {
		return false
	}
	side := *e
	if side.Scroll.X != 0 {
		side.Scroll.Y = 0
	}
	return t.list.s.event(&side)
}

// A finger on the header scrolls sideways too.
func (t *Table) panAxes() (x, y bool) {
	if !t.ScrollSideways || t.list == nil {
		return false, false
	}
	x, _ = t.list.s.axes()
	return x, false
}

// sideKey scrolls sideways with Left and Right (see ScrollSideways).
func (t *Table) sideKey(e *KeyEvent) bool {
	if !t.ScrollSideways || !e.Pressed || t.Disabled() {
		return false
	}
	s := &t.list.s
	if x, _ := s.axes(); !x {
		return false
	}
	dir := 0.0
	switch t.visualKey(e.Key) {
	case window.KeyRight:
		dir = 1
	case window.KeyLeft:
		dir = -1
	default:
		return false
	}
	from := s.off.X
	if s.stopAnim != nil {
		from = s.target.X // go on from where the last press leads
	}
	page := s.view.W * 0.9
	to := from + dir*page
	switch e.Mods &^ (window.ModCapsLock | window.ModNumLock) {
	case window.ModPrimary:
	case 0:
		to = t.nextColumn(from, dir, page)
	default:
		return false
	}
	s.scrollBy(gfx.Point{X: to - from}, true)
	return true
}

// nextColumn returns the offset that shows the next column cut off at the
// end of the view at from (dir 1) or at its start (-1). A column wider than
// the view takes several steps, at most page each.
func (t *Table) nextColumn(from, dir, page float64) float64 {
	view := t.list.s.view.W
	to := from
	for _, k := range t.ord() {
		if !t.shown(k) {
			continue
		}
		x0 := t.colX(k) + t.sideways() - 1
		x1 := x0 + t.widths[k] + 2
		if dir > 0 && x1 > from+view+0.5 {
			to = x1 - view
			if x0 > from+0.5 {
				to = min(to, x0)
			}
			return min(to, from+page)
		}
		if dir < 0 && x0 < from-0.5 {
			to = x0 // the last such column
		}
	}
	return max(to, from-page)
}

// fromStart returns x, in table coordinates, from the edge the columns
// start at.
func (t *Table) fromStart(x float64) float64 {
	if t.rtl() {
		return t.rect.W - x
	}
	return x
}

// pressSide notes where a drag of a column or its edge starts.
func (t *Table) pressSide(x float64) {
	p := t.fromStart(x)
	t.side.from = t.sideways()
	t.side.x, t.side.lo, t.side.hi = x, p, p
}

// endDrag ends the resizing of a column.
func (t *Table) endDrag() {
	t.drag = -1
	t.stopSide()
	t.Invalidate()
	if t.ScrollSideways {
		t.Relayout() // contentW lets go of the room it kept
	}
}

func (t *Table) stopSide() {
	if t.side.stop != nil {
		t.side.stop()
		t.side.stop = nil
	}
}

// resizeSideways gives the dragged column the width that puts its edge at
// the pointer, or at the edge of the table when the pointer is past that.
func (t *Table) resizeSideways() {
	i := t.drag
	c := t.Columns[i]
	x := clamp(t.fromStart(t.side.x), 0, t.rect.W)
	w := t.dragW + x - t.fromStart(t.dragX) + t.sideways() - t.side.from
	w = max(c.minW(), min(w, max(t.dragW, MaxSavedColumn)))
	if w != c.Width {
		t.Columns[i].Width = w
		t.Relayout()
		t.columnsChanged()
	}
}

// sideSpeed returns how fast the view scrolls for the pointer that drags a
// column or its edge, in pixels a second: 0 away from the edges, and where
// the pointer was pressed until it has moved toward the edge.
func (t *Table) sideSpeed() float64 {
	s := &t.side
	resize := t.drag >= 0 && t.drag < len(t.Columns)
	if !t.ScrollSideways || !resize && !t.moving {
		return 0
	}
	x := t.fromStart(s.x)
	if d := min(x-(t.rect.W-sideEdge), x-s.lo); d > 0 {
		if resize && t.Columns[t.drag].Width >= MaxSavedColumn || !resize && t.sideways() >= t.list.s.max().X {
			return 0
		}
		return min(d*sideRate, sideFastest)
	}
	if d := min(sideEdge-x, s.hi-x); d > 0 {
		if c := t.drag; resize && t.Columns[c].Width <= t.Columns[c].minW() || t.sideways() <= 0 {
			return 0
		}
		return -min(d*sideRate, sideFastest)
	}
	return 0
}

// sideDrag follows the pointer, at x, that drags a column or its edge, and
// scrolls while it is at an edge of the table.
func (t *Table) sideDrag(x float64) {
	s := &t.side
	p := t.fromStart(x)
	s.x, s.lo, s.hi = x, min(s.lo, p), max(s.hi, p)
	r := t.Root()
	if r == nil || s.stop != nil || t.sideSpeed() == 0 {
		return
	}
	s.at = t.sideways()
	last := time.Time{}
	s.stop = r.Animate(func(now time.Time) bool {
		v := t.sideSpeed()
		if v == 0 || t.Root() != r {
			s.stop = nil
			return false
		}
		dt := 0.016
		if !last.IsZero() {
			dt = min(now.Sub(last).Seconds(), 0.1)
		}
		last = now
		s.at = max(0, s.at+v*dt)
		l := t.list
		if t.drag >= 0 {
			// The column grows into the room made here.
			l.s.content.W = max(l.s.content.W, math.Ceil(s.at)+1+t.rect.W)
		} else {
			s.at = min(s.at, l.s.max().X)
		}
		l.s.jump(gfx.Point{X: s.at, Y: l.s.off.Y})
		if t.drag >= 0 {
			t.resizeSideways()
		}
		return true
	})
}
