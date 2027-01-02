package terminal

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// Lines of double width and height, and right-to-left text (Options.Bidi).
// What a cell says, where the cursor is, what is selected, found or linked are
// all in the order of the text, and a wide line has half as many cells. Only
// drawing, and finding the cell under the pointer, asks where the cells are.

// rowLayout says where the cells of a row are drawn.
type rowLayout struct {
	size  vt.LineSize
	order *vt.RowOrder // nil: as they lie
	n     int          // how many of the cells can have text
	wide  int          // the columns of the grid that each takes up: 1 or 2
}

// rowLayout returns the layout of stable line ln, which is line.
func (c *core) rowLayout(ln int64, line []vt.Cell) rowLayout {
	l := rowLayout{size: c.scr.LineSize(line), order: c.scr.Order(ln), n: c.cols, wide: 1}
	if l.size != vt.LineNormal {
		l.n, l.wide = c.cols/2, 2
	}
	if len(line) < l.n {
		l.order = nil // no such line
	}
	return l
}

// col returns the column that cell x is drawn in, counted in cells.
func (l *rowLayout) col(x int) int {
	if l.order == nil || x >= len(l.order.Col) {
		return x
	}
	return l.order.Col[x]
}

// cell returns the cell that is drawn in column col.
func (l *rowLayout) cell(col int) int {
	if l.order == nil {
		return col
	}
	return l.order.Cell[col]
}

// rtl reports whether the text of cell x goes from right to left.
func (l *rowLayout) rtl(x int) bool {
	return l.order != nil && x < len(l.order.RTL) && l.order.RTL[x]
}

// edgeAt returns the boundary between cells of a row with an order that is
// nearest to x, a position in cells; col is the cell there. Beyond the row it
// is the row's start or end.
func (l *rowLayout) edgeAt(line []vt.Cell, col int, x float64) int {
	if before := x < 0; before || x >= float64(l.n) {
		if before != l.order.FromRight {
			return 0
		}
		return l.n
	}
	if !l.rtl(col) {
		return col + int(math.Round(x-float64(l.col(col))))
	}
	w := 1
	if line[col].Width == 0 && col > 0 {
		col-- // the right half of a wide character
	}
	if line[col].Width == 2 {
		w = 2
	}
	return col + w - int(math.Round(x-float64(l.col(col))))
}

// orderKey is a hash of o. A line in the history can be drawn in
// another order than before when the rest of its paragraph changes.
func orderKey(o *vt.RowOrder) uint64 {
	h := uint64(1)
	for x, col := range o.Col {
		v := uint64(col) << 1
		if o.RTL[x] {
			v |= 1
		}
		h = mix64(h, v)
	}
	return h
}

// onGrid returns the ends of a block selection for the boundaries a and b
// between cells: for a word or a line those around what is drawn of it, and
// for a point, where they are the same, the column across.
func (c *core) onGrid(a, b vt.Pos, across int) (vt.Pos, vt.Pos) {
	if a == b {
		a.Col, b.Col = across, across
		return a, b
	}
	l := c.rowLayout(a.Line, c.scr.AbsLine(a.Line))
	from := l.col(a.Col)
	if l.rtl(a.Col) {
		from++
	}
	a.Col = from * l.wide
	if b.Col > 0 {
		l = c.rowLayout(b.Line, c.scr.AbsLine(b.Line))
		to := l.col(b.Col - 1)
		if !l.rtl(b.Col - 1) {
			to++
		}
		b.Col = min(to*l.wide, c.cols)
	}
	return a, b
}

// boxText returns the text drawn in the columns of the grid from a to b (b not
// included) on lines lo to hi, each row's in the order of the text and without
// the blanks at its end.
func (c *core) boxText(lo, hi int64, a, b int) string {
	var out strings.Builder
	for ln := lo; ln <= hi; ln++ {
		if ln > lo {
			out.WriteByte('\n')
		}
		line := c.scr.AbsLine(ln)
		l := c.rowLayout(ln, line)
		if l.order == nil && l.wide == 1 {
			out.WriteString(c.scr.RectText(vt.Pos{Line: ln, Col: a}, vt.Pos{Line: ln, Col: b - 1}))
			continue
		}
		in := func(x int) bool {
			v := l.col(x) * l.wide
			return v+l.wide > a && v < b
		}
		var row []byte
		for x := range line[:min(l.n, len(line))] {
			switch {
			case !in(x):
			case line[x].Width == 0 && x > 0 && !in(x-1):
				row = append(row, ' ') // half of a wide character
			default:
				row = append(row, c.scr.CellText(line[x])...)
			}
		}
		out.WriteString(strings.TrimRight(string(row), " "))
	}
	return out.String()
}

// setRow sets the transforms for the text of a row of the given size at y.
func (ps *paintState) setRow(size vt.LineSize, y int, scale float64) {
	ps.rx, ps.ry, ps.rdy, ps.rpx, ps.rlg = 1, 1, 0, ps.px, ps.lg
	switch size {
	case vt.LineNormal:
		return
	case vt.LineWide:
		ps.rx = 2
	case vt.LineTallTop:
		ps.rx, ps.ry, ps.rdy = 2, 2, -y
	case vt.LineTallBottom:
		ps.rx, ps.ry, ps.rdy = 2, 2, -y-ps.h
	}
	ps.rpx = gfx.Affine{A: float64(ps.rx), D: float64(ps.ry), F: float64(ps.rdy)}.Then(ps.px)
	ps.rlg = gfx.Scale(scale, scale).Then(ps.rpx)
}

// Bits of runKey.form.
const (
	formRTL    = 1 << iota
	formBefore // joined to the letter before it, on its right
	formAfter  // joined to the letter after it
	formAlone  // without the lines to those, which are drawn on their own, for a canvas that is told the text
)

// tatweel is the stroke that lengthens the line between joined Arabic letters.
const tatweel = "\u0640"

// drawRTL draws s, the character of cell i of line, which goes from right to
// left, in a cell at x in the row at y that is w wide. It is in the middle of
// the cell, and made narrower if it is wider. Where it is joined to the letter
// beside it, the line between them is lengthened to the edge of the cell and
// cut there, so that it goes on in the next one without a gap.
func (c *core) drawRTL(p *widget.Painter, ps *paintState, l *rowLayout, line []vt.Cell, i int, s string, bold bool, x, y, w int, col gfx.Color) {
	k := runKey{s, bold && c.bold != c.face, formRTL}
	left, right := x-ps.w, x+w+ps.w // what it may draw on
	beside := func(j, at int) bool {
		return j >= 0 && j < l.n && l.rtl(j) && l.col(j) == at && line[j].Width == 1 && line[j].Rune > 0x7f
	}
	if beside(i-1, l.col(i)+1) && shape.Joins(c.scr.CellText(line[i-1]), s) {
		k.form |= formBefore
		right = x + w
	}
	if beside(i+1, l.col(i)-1) && shape.Joins(s, c.scr.CellText(line[i+1])) {
		k.form |= formAfter
		left = x
	}
	if _, ok := p.Canvas.(text.GlyphDrawer); ok {
		k.form |= formAlone
	}
	r, ok := c.runs[k]
	if !ok {
		r = c.shapeRTL(k)
		c.runs[k] = r
	}
	sc := c.mScale
	p.Save()
	defer p.Restore()
	p.Canvas.ClipRect(gfx.Rect{X: float64(left) / sc, Y: float64(y) / sc, W: float64(right-left) / sc, H: float64(ps.h) / sc})
	free := float64(w) - r.rtl.w*sc
	at := float64(x) / sc
	if free > -1 {
		at += math.Round(free/2) / sc
	} else {
		narrow := float64(w) / (r.rtl.w * sc)
		p.Canvas.SetTransform(gfx.Affine{A: narrow, D: 1, E: at * (1 - narrow)}.Then(ps.rlg))
	}
	drawRun(p, r.run, s, at-r.rtl.x, float64(y)/sc+c.ascent, col)
	if r.rtl.lines != nil {
		drawRun(p, *r.rtl.lines, "", at-r.rtl.x, float64(y)/sc+c.ascent, col)
	}
}

// shapeRTL shapes the character of k with what joins it to others.
func (c *core) shapeRTL(k runKey) textRun {
	f := c.face
	if k.bold {
		f = c.bold
	}
	s, from := k.s, 0
	if k.form&formBefore != 0 {
		s, from = tatweel+s, len(tatweel)
	}
	if k.form&formAfter != 0 {
		s += tatweel
	}
	run := f.Shape(s, true)
	r := textRun{run: run, rtl: new(rtlRun)}
	var own, lines []text.Glyph
	pen := 0.0
	for _, g := range run.Glyphs {
		if g.Cluster >= from && g.Cluster < from+len(k.s) {
			if len(own) == 0 {
				r.rtl.x = pen
			}
			r.rtl.w += g.Advance
			g.Cluster -= from
			own = append(own, g)
		} else {
			lines = append(lines, g)
		}
		pen += g.Advance
	}
	if len(own) == 0 { // the font has one glyph for all
		run = f.Shape(k.s, true)
		return textRun{run: run, rtl: &rtlRun{w: run.Advance}}
	}
	same := true
	for _, g := range lines {
		same = same && g.Font == own[0].Font // the lines of two fonts don't meet
	}
	if !same || k.form&formAlone != 0 {
		r.run.Glyphs, r.run.Start, r.run.End = own, 0, len(k.s)
		if same && len(lines) > 0 {
			run.Glyphs = lines
			r.rtl.lines = &run
		}
	}
	return r
}
