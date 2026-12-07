package widget

import (
	"math"
	"sort"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
	"git.radon.win/radon/radui-go/window"
)

// RowState describes a row for painting.
type RowState struct {
	Selected bool
	Hovered  bool
	Cursor   bool // the keyboard cursor is on it and the list has focus
}

// List is a virtualized, scrolling list of equal-height rows: only the
// rows on screen are painted or built, so it handles millions of rows.
// Rows show Text(i) by default; set PaintRow to draw them yourself, or
// Row to use widgets (built only for visible rows and recycled).
//
// Keyboard: arrows, Page Up/Down, Home and End move the cursor; Shift
// extends a multiple selection and Ctrl (Command) + Space toggles a
// row; Enter activates.
type List struct {
	Base
	s     scrollState
	count int
	// RowHeight is each row's height; 0 uses the theme's control height.
	RowHeight float64
	// Text returns row i's label for the default painter.
	Text func(i int) string
	// PaintRow, if set, draws row i inside r (list content coordinates).
	PaintRow func(p *Painter, i int, r gfx.Rect, st RowState)
	// Row, if set, returns the widget for row i. reuse is a widget made
	// earlier for another row (or nil): update and return it to recycle.
	Row func(i int, reuse Widget) Widget
	// Multi allows selecting several rows.
	Multi bool
	// OnSelect is called when the selection changes; OnActivate on a
	// double click or Enter.
	OnSelect   func()
	OnActivate func(i int)

	selected  map[int]bool
	cursor    int
	anchor    int
	hoverRow  int
	rows      map[int]Widget // visible row widgets
	spare     []Widget
	textCache map[int]*text.Layout
	table     *Table // the table whose rows these are, if any
}

// NewList returns a list of n rows labeled by label.
func NewList(n int, label func(i int) string) *List {
	l := &List{count: n, Text: label, selected: map[int]bool{}, hoverRow: -1, rows: map[int]Widget{}}
	l.s.owner = &l.Base
	l.s.area = func() gfx.Rect { return fieldScrollArea(&l.Base) }
	l.s.v = true
	l.s.onScroll = l.syncRows
	l.SetFocusable(true)
	l.SetClip(true)
	return l
}

// Count returns the number of rows.
func (l *List) Count() int { return l.count }

// SetCount changes the number of rows (the model changed). Selections
// past the end are dropped and visible rows rebuilt.
func (l *List) SetCount(n int) {
	l.count = max(0, n)
	for i := range l.selected {
		if i >= l.count {
			delete(l.selected, i)
		}
	}
	l.cursor = min(l.cursor, max(0, l.count-1))
	l.Refresh()
}

// Refresh redraws rows and rebuilds row widgets after the data changed.
func (l *List) Refresh() {
	l.textCache = nil
	for i, w := range l.rows {
		delete(l.rows, i)
		l.spare = append(l.spare, w)
	}
	l.Relayout()
	l.Invalidate()
}

func (l *List) rowH() float64 {
	if l.RowHeight > 0 {
		return l.RowHeight
	}
	if t := l.Theme(); t != nil {
		return t.ControlHeight - 2
	}
	return 28
}

// Selected returns the selected rows in order.
func (l *List) Selected() []int {
	out := make([]int, 0, len(l.selected))
	for i := range l.selected {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// SelectedIndex returns the first selected row, or -1.
func (l *List) SelectedIndex() int {
	s := l.Selected()
	if len(s) == 0 {
		return -1
	}
	return s[0]
}

// IsSelected reports whether row i is selected.
func (l *List) IsSelected(i int) bool { return l.selected[i] }

// Select selects only row i (-1 clears) and moves the cursor there,
// without calling OnSelect.
func (l *List) Select(i int) {
	clear(l.selected)
	if i >= 0 && i < l.count {
		l.selected[i] = true
		l.cursor, l.anchor = i, i
		l.ScrollToRow(i)
	}
	l.Invalidate()
}

// ScrollToRow scrolls row i into view.
func (l *List) ScrollToRow(i int) {
	h := l.rowH()
	l.s.reveal(gfx.Rect{Y: float64(i) * h, W: 1, H: h})
	l.syncRows()
}

func (l *List) Measure(c Constraints) Size {
	return c.Clamp(Size{max(c.MinW, 200), min(max(c.MinH, 8*l.rowH()), c.MaxH)})
}

func (l *List) Arrange() {
	if l.rect.W != l.s.view.W {
		l.textCache = nil // truncation depends on the width
	}
	l.s.view = l.Size()
	l.s.content = Size{l.rect.W, float64(l.count) * l.rowH()}
	l.s.clampNow()
	l.syncRows()
}

// ChildOffset scrolls the row widgets.
func (l *List) ChildOffset() gfx.Point { return gfx.Point{X: 0, Y: -l.s.off.Y} }

// visible returns the range of rows on screen.
func (l *List) visible() (first, last int) {
	h := l.rowH()
	first = max(0, int(l.s.off.Y/h))
	last = min(l.count, int(math.Ceil((l.s.off.Y+l.rect.H)/h)))
	return
}

// syncRows builds, recycles and places row widgets for the visible rows.
func (l *List) syncRows() {
	if l.Row == nil {
		return
	}
	first, last := l.visible()
	for i, w := range l.rows {
		if i < first || i >= last {
			delete(l.rows, i)
			l.spare = append(l.spare, w)
		}
	}
	h := l.rowH()
	kids := make([]Widget, 0, last-first)
	for i := first; i < last; i++ {
		w, ok := l.rows[i]
		if !ok {
			var reuse Widget
			if n := len(l.spare); n > 0 {
				reuse = l.spare[n-1]
				l.spare = l.spare[:n-1]
			}
			w = l.Row(i, reuse)
			l.rows[i] = w
		}
		kids = append(kids, w)
	}
	changed := len(kids) != len(l.children)
	for k := 0; !changed && k < len(kids); k++ {
		changed = kids[k] != l.children[k]
	}
	if changed {
		// Swap children without a relayout of the whole tree: only the
		// list's own rows change.
		for _, c := range l.children {
			if !containsWidget(kids, c) {
				l.detachChild(c)
			}
		}
		old := l.children
		l.children = kids
		l.accessChanged()
		for _, c := range kids {
			if !containsWidget(old, c) {
				l.attachChild(c)
			}
		}
	}
	for i := first; i < last; i++ {
		w := l.rows[i]
		w.WidgetBase().SetRect(gfx.Rect{Y: float64(i) * h, W: l.rect.W, H: h})
		arrangeTree(w)
	}
}

func (l *List) rowAt(p gfx.Point) int {
	i := int((p.Y + l.s.off.Y) / l.rowH())
	if p.Y < 0 || i < 0 || i >= l.count {
		return -1
	}
	return i
}

func (l *List) Paint(p *Painter) {
	t := p.Theme
	focused := l.focused && l.Root().WindowFocused()
	p.FillRound(l.Bounds(), t.Radius, t.Field)
	p.Save()
	p.Clip(l.Bounds().Inset(1))
	defer p.Restore()
	first, last := l.visible()
	h := l.rowH()
	face := t.Body()
	for i := first; i < last; i++ {
		r := gfx.Rect{X: 0, Y: float64(i)*h - l.s.off.Y, W: l.rect.W, H: h}
		st := RowState{Selected: l.selected[i], Hovered: i == l.hoverRow, Cursor: focused && i == l.cursor}
		row := r.Inset(1)
		switch {
		case st.Selected && focused:
			p.FillRound(row, 3, t.Selection)
		case st.Selected:
			p.FillRound(row, 3, Mix(t.Selection, t.Field, 0.45))
		case st.Hovered:
			p.FillRound(row, 3, t.Hover)
		}
		if st.Cursor && l.Multi {
			p.StrokeRound(row, 3, 1, t.Accent.WithAlpha(150))
		}
		if l.PaintRow != nil {
			p.Save()
			p.Translate(0, -l.s.off.Y)
			l.PaintRow(p, i, gfx.Rect{Y: float64(i) * h, W: l.rect.W, H: h}, st)
			p.Restore()
			continue
		}
		if l.Row == nil && l.Text != nil {
			lay := l.layoutRow(face, i)
			col := t.Text
			if st.Selected {
				col = t.SelectionText
			}
			p.DrawLayout(lay, t.Padding, r.Y+(h-lay.Height)/2, col)
		}
	}
}

func (l *List) layoutRow(face *text.Face, i int) *text.Layout {
	if l.textCache == nil || len(l.textCache) > 512 {
		l.textCache = map[int]*text.Layout{}
	}
	if lay := l.textCache[i]; lay != nil {
		return lay
	}
	lay := face.Layout(l.Text(i), text.Options{MaxWidth: max(1, l.rect.W-2*l.Theme().Padding), Truncate: true})
	l.textCache[i] = lay
	return lay
}

func (l *List) PaintOver(p *Painter) {
	l.s.paintBars(p)
	p.StrokeRound(l.Bounds(), p.Theme.Radius, 1, p.Theme.Border)
}

func (l *List) Overflows() bool { return false }

func (l *List) Intercepts(p gfx.Point) bool { return l.s.barAt(p) != 0 || l.s.dragBar != 0 }

func (l *List) notify() {
	l.Invalidate()
	if l.OnSelect != nil {
		l.OnSelect()
	}
}

// pick applies a click or key move to row i.
func (l *List) pick(i int, mods window.Mods, toggle bool) {
	if i < 0 || i >= l.count {
		return
	}
	switch {
	case l.Multi && mods.Has(window.ModShift):
		clear(l.selected)
		a, b := min(l.anchor, i), max(l.anchor, i)
		for k := a; k <= b; k++ {
			l.selected[k] = true
		}
	case l.Multi && toggle:
		if l.selected[i] {
			delete(l.selected, i)
		} else {
			l.selected[i] = true
		}
		l.anchor = i
	default:
		clear(l.selected)
		l.selected[i] = true
		l.anchor = i
	}
	l.cursor = i
	l.ScrollToRow(i)
	l.notify()
}

func (l *List) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		if l.s.event(e) {
			return true
		}
		switch e.Kind {
		case PointerMove, PointerEnter:
			if i := l.rowAt(e.Pos); i != l.hoverRow {
				l.hoverRow = i
				l.Invalidate()
			}
		case PointerLeave:
			l.hoverRow = -1
			l.Invalidate()
		case PointerDown:
			i := l.rowAt(e.Pos)
			if i < 0 {
				return true
			}
			if e.Button == window.ButtonLeft || !l.selected[i] {
				l.pick(i, e.Mods, e.Mods.Has(ModCommand))
			}
			if e.Clicks == 2 && e.Button == window.ButtonLeft && l.OnActivate != nil {
				l.OnActivate(i)
			}
			return true
		case PointerUp:
			return true
		}
	case *KeyEvent:
		if !e.Pressed || l.count == 0 {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		page := max(1, int(l.rect.H/l.rowH())-1)
		next := -1
		switch e.Key {
		case window.KeyDown:
			next = l.cursor + 1
		case window.KeyUp:
			next = l.cursor - 1
		case window.KeyPageDown:
			next = l.cursor + page
		case window.KeyPageUp:
			next = l.cursor - page
		case window.KeyHome:
			next = 0
		case window.KeyEnd:
			next = l.count - 1
		case window.KeySpace:
			if l.Multi && m.Has(ModCommand) {
				l.pick(l.cursor, 0, true)
				return true
			}
			return false
		case window.KeyA:
			if l.Multi && m == ModCommand {
				for k := 0; k < l.count; k++ {
					l.selected[k] = true
				}
				l.notify()
				return true
			}
			return false
		case window.KeyEnter, window.KeyKPEnter:
			if l.OnActivate != nil && l.cursor < l.count {
				l.OnActivate(l.cursor)
				return true
			}
			return false
		default:
			return false
		}
		next = max(0, min(next, l.count-1))
		if m.Has(ModCommand) && l.Multi {
			l.cursor = next // move the cursor without selecting
			l.ScrollToRow(next)
			l.Invalidate()
			return true
		}
		l.pick(next, m, false)
		return true
	case *FocusEvent:
		l.Invalidate()
	}
	return false
}
