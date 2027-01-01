package widget

import (
	"slices"
	"sort"

	"git.radon.win/radon/radgo/radui/gfx"
)

// SetSectionHeaders marks rows as section headers: rows of the list's
// own model that start a group, such as a date between chat messages,
// a letter in a contact list or a group title in a settings list. They
// are drawn like any row (Text, PaintRow or Row), but the header of
// the group at the top of the view stays pinned there while its rows
// scroll under it, until the next header pushes it up. Header rows
// cannot be selected: clicks on them select nothing, and the keyboard,
// type-ahead, Shift ranges and Ctrl (Command) + A pass over them. They
// are not activated (no OnActivate on a double click or Enter) and, in
// a Reorderable list, cannot be dragged or moved with Alt+Up/Down.
// A drag over the pinned header drops onto it (DropAt.On) or into the
// gap at its bottom edge, before the first row shown under it.
// A cursor on a row that becomes a header moves to the next row that
// is not one.
//
// rows is copied, sorted and stripped of repeats and of rows outside
// [0, Count); nil removes the headers. InsertRows and RemoveRows move
// the headers with their rows and SetCount drops those past the end;
// after other changes to the model, call it again.
//
// A Row widget for a header should fill its own background, since the
// rows under the pinned header are drawn before it.
//
// Section headers (this method, SectionHeaders, IsSectionHeader and
// ScrollToSection) are for a plain List. A Tree embeds a List, so they
// are promoted to it, but a Tree does not support them: its rows move
// as nodes expand and collapse, and the headers would not move with
// them.
func (l *List) SetSectionHeaders(rows []int) {
	s := slices.Clone(rows)
	slices.Sort(s)
	s = slices.Compact(s)
	s = slices.DeleteFunc(s, func(i int) bool { return i < 0 || i >= l.count })
	if len(s) == 0 {
		s = nil
	}
	for _, h := range s {
		delete(l.selected, h)
	}
	l.secRows = s
	if l.IsSectionHeader(l.cursor) {
		if c := l.selectableFrom(l.cursor, 1); c >= 0 {
			l.cursor = c
		}
	}
	l.syncRows()
	l.Relayout()
	l.Invalidate()
	l.accessChanged()
}

// SectionHeaders returns the header rows SetSectionHeaders kept, as
// moved since by InsertRows and RemoveRows, or nil.
func (l *List) SectionHeaders() []int { return slices.Clone(l.secRows) }

// IsSectionHeader reports whether row i is a section header.
func (l *List) IsSectionHeader(i int) bool {
	_, ok := slices.BinarySearch(l.secRows, i)
	return ok
}

// ScrollToSection scrolls so that header s (the s-th of
// SectionHeaders, counted from 0) is at the top of the view, or as near
// as the end of the rows allows, and stops any scroll animation in
// progress. It does not move the cursor or the selection.
func (l *List) ScrollToSection(s int) {
	if s < 0 || s >= len(l.secRows) {
		return
	}
	i := l.secRows[s]
	if l.s.stopAnim != nil {
		l.s.stopAnim()
		l.s.stopAnim = nil
	}
	if v := l.vh; v != nil {
		v.anchor, v.dy, v.pinned, v.reveal = i, 0, false, 0
		l.syncVar()
		l.Relayout()
		l.Invalidate()
		return
	}
	l.s.content.H = l.contentH()
	l.s.setOffset(gfx.Point{X: l.s.off.X, Y: l.rowTop(i)})
	l.s.target = l.s.off
	l.syncRows()
}

// pinnedAbove returns the height of the header that is pinned over row i
// when the row is at the top of the view: its section's, or 0 for a
// header and for a row before the first one.
func (l *List) pinnedAbove(i int) float64 {
	k := sort.SearchInts(l.secRows, i) - 1
	if k < 0 || l.IsSectionHeader(i) {
		return 0
	}
	_, h := l.rowSpan(l.secRows[k])
	return h
}

// stickyRow returns the header pinned to the top of the view, or -1,
// and its rectangle in view coordinates: at the top, or above it when
// the next header pushes it up. No header is pinned while the top row
// is above the first header or a header shows at its own place.
func (l *List) stickyRow() (row int, r gfx.Rect) {
	if len(l.secRows) == 0 || l.count == 0 || l.rect.H <= 0 {
		return -1, r
	}
	top := l.s.off.Y
	t := l.rowAtContent(top)
	k := sort.SearchInts(l.secRows, t+1) - 1
	if k < 0 {
		return -1, r
	}
	h := l.secRows[k]
	hy, hh := l.rowSpan(h)
	if hy >= top {
		return -1, r
	}
	y := 0.0
	if k+1 < len(l.secRows) {
		y = min(0, l.rowTop(l.secRows[k+1])-top-hh)
	}
	return h, gfx.Rect{Y: y, W: l.rect.W, H: hh}
}

// rowAtContent returns the row at content height y, clamped to the
// rows.
func (l *List) rowAtContent(y float64) int {
	if v := l.vh; v != nil {
		return max(0, min(v.index(y, l.estH()), l.count-1))
	}
	return max(0, min(int(y/l.rowH()), l.count-1))
}

// stickyKids puts the pinned header's Row widget last among kids (the
// visible rows' widgets, first to last), building it when it is not
// among them, so it is drawn over the rows it covers.
func (l *List) stickyKids(kids []Widget, first, last, sticky int) []Widget {
	if sticky < 0 || l.Row == nil {
		return kids
	}
	if sticky >= first && sticky < last {
		w := l.rows[sticky]
		kids = slices.DeleteFunc(kids, func(k Widget) bool { return k == w })
		return append(kids, w)
	}
	w, ok := l.rows[sticky]
	if !ok {
		w = l.Row(sticky, l.takeSpare())
		l.rows[sticky] = w
	}
	return append(kids, w)
}

// placeSticky places the pinned header's Row widget at its pinned
// place (content coordinates, as the list's children are).
func (l *List) placeSticky(sticky int, r gfx.Rect) {
	if sticky < 0 || l.Row == nil {
		return
	}
	w := l.rows[sticky]
	r.Y += l.s.off.Y
	w.WidgetBase().SetRect(r)
	arrangeTree(w)
}

// paintSticky draws the pinned header of a list without Row widgets
// over the rows it covers.
func (l *List) paintSticky(p *Painter) {
	h, r := l.stickyRow()
	if h < 0 || l.Row != nil {
		return
	}
	t := p.Theme
	p.Save()
	p.Clip(l.Bounds().Inset(1))
	defer p.Restore()
	p.Fill(r, t.Field)
	p.Fill(gfx.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border)
	if l.PaintRow != nil {
		p.Save()
		p.Translate(0, r.Y)
		l.PaintRow(p, h, gfx.Rect{W: r.W, H: r.H}, RowState{})
		p.Restore()
		return
	}
	if l.Text != nil {
		lay := l.layoutRow(t.Body(), h)
		p.DrawLayout(lay, t.Padding, r.Y+(r.H-lay.Height)/2, t.Text)
	}
}

// selectableFrom returns the first row from i in direction dir (1 or
// -1) that is not a header, else the first one the other way, else -1.
func (l *List) selectableFrom(i, dir int) int {
	if len(l.secRows) == 0 {
		return i
	}
	for _, d := range [2]int{dir, -dir} {
		for k := i; k >= 0 && k < l.count; k += d {
			if !l.IsSectionHeader(k) {
				return k
			}
		}
	}
	return -1
}

// remapSections moves the headers as remapRows moves the rows.
func (l *List) remapSections(shift func(int) int, gone func(int) bool) {
	if len(l.secRows) == 0 {
		return
	}
	out := l.secRows[:0]
	for _, h := range l.secRows {
		if gone == nil || !gone(h) {
			out = append(out, shift(h))
		}
	}
	if len(out) == 0 {
		out = nil
	}
	l.secRows = out
}
