package widget

import "git.radon.win/radon/radgo/radui/gfx"

// Grid lays its children out in rows of Cols cells, filled row by row.
// Each column is as wide as its widest child and each row as tall as its
// tallest; ColGrow shares spare width between the columns. Children fill
// their cell's width and sit in its height by AlignSelf (centered by
// default). Hidden children take no cell.
//
// When the columns are wider than the grid may be, those with a ColGrow
// weight give way first, so that text in them wraps, and then the widest
// of the others.
//
// The zero Grid is usable: one column, with the theme's spacing.
//
// In a right-to-left subtree (see Base.SetDirection) the layout is the
// mirror image of the left-to-right one: the first column is at the
// right, so a Form shows its labels on the right of their fields.
type Grid struct {
	Base
	// Cols is the number of columns; less than 1 means 1.
	Cols           int
	ColGap, RowGap float64 // 0 means the theme's spacing
	// ColGrow weights each column's share of spare width; missing
	// entries are 0. (Grow, from Base, is the grid's own share of its
	// parent's spare space, as on every widget.)
	ColGrow []float64
	Padding Insets

	sizes []Size
	colW  []float64
	rowH  []float64
}

// NewGrid returns a grid of cols columns.
func NewGrid(cols int, children ...Widget) *Grid {
	g := &Grid{Cols: max(1, cols)}
	g.Add(children...)
	return g
}

// Help is a line of help in a Form, under the field before it: what the
// field is for, or what it takes. It is smaller and muted, and screen
// readers read it as the field's description.
//
//	widget.Form("Email", email, widget.Help("We never share it."))
//
// Experimental: new in 1.5, may change in a minor release.
type Help string

// Form returns a two-column grid of labels and fields: pass a label and
// its widget, then the next pair. Strings become labels, which also
// name the widget after them for screen readers unless its Label does
// (a field's placeholder then becomes its description; a widget with
// text of its own, such as a checkbox, keeps it). An empty string names
// nothing. A Help goes under the field before it. Arguments of other
// types are ignored. The field column takes the spare width.
func Form(pairs ...any) *Grid {
	g := NewGrid(2)
	g.ColGrow = []float64{0, 1}
	label := ""
	var field *Base // the widget a Help is about
	for _, p := range pairs {
		switch v := p.(type) {
		case Help:
			if field == nil || v == "" {
				continue
			}
			if field.formDesc == "" {
				field.formDesc, field.formHelp = string(v), true
			}
			line := NewParagraph(string(v))
			line.Muted, line.Role = true, TypeSmall
			line.Margin.Top = -4 // closer to its field than the next row
			g.Add(NewSpacer(), line)
			field = nil
		case string:
			g.Add(NewLabel(v))
			label = v
		case Widget:
			// The label names the field for screen readers.
			if b := v.WidgetBase(); label != "" && b.formLabel == "" {
				b.formLabel = label
			}
			g.Add(v)
			label, field = "", v.WidgetBase()
		}
	}
	return g
}

func (g *Grid) gaps() (float64, float64) {
	cg, rg := g.ColGap, g.RowGap
	if t := g.Theme(); t != nil {
		if cg == 0 {
			cg = t.Spacing
		}
		if rg == 0 {
			rg = t.Spacing
		}
	}
	return cg, rg
}

func (g *Grid) cells() []Widget {
	out := make([]Widget, 0, len(g.children))
	for _, c := range g.children {
		if !c.WidgetBase().hidden {
			out = append(out, c)
		}
	}
	return out
}

// measureCells fills sizes, colW and rowH for children measured within
// width w.
func (g *Grid) measureCells(w, h float64) []Widget {
	cols := max(1, g.Cols)
	cells := g.cells()
	rows := (len(cells) + cols - 1) / cols
	g.sizes = g.sizes[:0]
	g.colW = append(g.colW[:0], make([]float64, cols)...)
	g.rowH = append(g.rowH[:0], make([]float64, rows)...)
	for i, c := range cells {
		b := c.WidgetBase()
		s := MeasureChild(c, Loose(Size{w, h}))
		s.W += b.Margin.H()
		s.H += b.Margin.V()
		g.sizes = append(g.sizes, s)
		g.colW[i%cols] = max(g.colW[i%cols], s.W)
		g.rowH[i/cols] = max(g.rowH[i/cols], s.H)
	}
	if narrow := g.narrowColumns(w); narrow != nil {
		clear(g.rowH)
		for i, c := range cells {
			if b := c.WidgetBase(); narrow[i%cols] {
				s := MeasureChild(c, Loose(Size{max(0, g.colW[i%cols]-b.Margin.H()), h}))
				g.sizes[i] = Size{s.W + b.Margin.H(), s.H + b.Margin.V()}
			}
			g.rowH[i/cols] = max(g.rowH[i/cols], g.sizes[i].H)
		}
	}
	return cells
}

// gridLeast is the width, in logical pixels, that the columns that do not
// grow leave free for each one that does, if it asks for that much.
const gridLeast = 80

// narrowColumns makes the columns fit in w and reports which ones it
// narrowed; nil when they fit as they are.
func (g *Grid) narrowColumns(w float64) []bool {
	cg, _ := g.gaps()
	cols := len(g.colW)
	room := w - cg*float64(cols-1)
	total := 0.0
	for _, x := range g.colW {
		total += x
	}
	if total <= room+wrapSlack {
		return nil
	}
	room = max(0, room)
	// The growing columns have their weights in grow, the others 1 in keep.
	grow, keep := make([]float64, cols), make([]float64, cols)
	least := 0.0
	for i, x := range g.colW {
		if i < len(g.ColGrow) && g.ColGrow[i] > 0 {
			grow[i] = g.ColGrow[i]
			least += min(x, gridLeast, room/float64(cols))
		} else {
			keep[i] = 1
		}
	}
	narrow := make([]bool, cols)
	used := shareWidth(g.colW, keep, room-least, narrow)
	shareWidth(g.colW, grow, room-used, narrow)
	return narrow
}

// shareWidth narrows the columns with a weight until they fit in room: a
// column that asks for less than its share by weight keeps its width, and
// the others share the rest. It marks those it narrowed and returns the
// width of all of them.
func shareWidth(colW, weight []float64, room float64, narrow []bool) float64 {
	left, sum, used := room, 0.0, 0.0
	for i, w := range weight {
		if w > 0 {
			sum += w
			used += colW[i]
		}
	}
	if used <= room {
		return used
	}
	kept := make([]bool, len(colW))
	for again := true; again; {
		again = false
		for i, w := range weight {
			if w > 0 && !kept[i] && colW[i]*sum <= left*w {
				kept[i], again = true, true
				left -= colW[i]
				sum -= w
			}
		}
	}
	for i, w := range weight {
		if w > 0 && !kept[i] {
			colW[i], narrow[i] = left*w/sum, true
		}
	}
	return room
}

// Measure returns the size the Grid wants within c (Widget).
func (g *Grid) Measure(c Constraints) Size {
	cg, rg := g.gaps()
	inner := g.Padding.Shrink(gfx.Rect{W: c.MaxW, H: c.MaxH})
	g.measureCells(inner.W, inner.H)
	var s Size
	for i, w := range g.colW {
		s.W += w
		if i > 0 {
			s.W += cg
		}
	}
	for i, h := range g.rowH {
		s.H += h
		if i > 0 {
			s.H += rg
		}
	}
	s.W += g.Padding.H()
	s.H += g.Padding.V()
	return c.Clamp(s)
}

// Arrange places the Grid's children in its bounds (Widget).
func (g *Grid) Arrange() {
	cg, rg := g.gaps()
	inner := g.Padding.Shrink(g.Bounds())
	cells := g.measureCells(inner.W, inner.H)
	cols := max(1, g.Cols)
	used, weight := 0.0, 0.0
	for i, w := range g.colW {
		used += w
		if i > 0 {
			used += cg
		}
		if i < len(g.ColGrow) && g.ColGrow[i] > 0 {
			weight += g.ColGrow[i]
		}
	}
	if spare := inner.W - used; spare > 0 && weight > 0 {
		for i := range g.colW {
			if i < len(g.ColGrow) && g.ColGrow[i] > 0 {
				g.colW[i] += spare * g.ColGrow[i] / weight
			}
		}
	}
	rtl := len(cells) > 0 && g.rtl()
	y := inner.Y
	for r, rh := range g.rowH {
		// band is the height the row's cells centre in: the row's
		// height, less the room a field keeps for a validation message
		// under its box, so a Form's label stays beside the box.
		band := 0.0
		for c := 0; c < cols && r*cols+c < len(cells); c++ {
			i := r*cols + c
			band = max(band, g.sizes[i].H-measuredUnder(cells[i]))
		}
		x := inner.X
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(cells) {
				break
			}
			b := cells[i].WidgetBase()
			s := g.sizes[i]
			cell := gfx.Rect{X: x, Y: y, W: g.colW[c], H: rh}
			h := s.H
			off := max(0, min(rh-h, (band-h+measuredUnder(cells[i]))/2))
			switch b.AlignSelf {
			case AlignStart:
				off = 0
			case AlignEnd:
				off = rh - h
			case AlignStretch:
				off, h = 0, rh
			}
			cr := b.Margin.Shrink(gfx.Rect{X: cell.X, Y: cell.Y + off, W: cell.W, H: h})
			if rtl {
				cr = mirrorX(cr, g.rect.W)
			}
			b.SetRect(cr)
			x += g.colW[c] + cg
		}
		y += rh + rg
	}
}
