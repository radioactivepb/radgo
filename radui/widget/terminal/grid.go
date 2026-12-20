package terminal

import (
	"math"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// mix returns a blended toward b by t (0 is a, 1 is b).
func mix(a, b gfx.Color, t float64) gfx.Color {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return gfx.Color{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 255}
}

// resolve returns the colour cell colour v stands for; def is the
// default. bright turns the 8 basic colours bright (bold text without a
// bold font).
func (c *core) resolve(v vt.Color, def gfx.Color, bright bool) gfx.Color {
	if v.IsDefault() {
		return def
	}
	if i, ok := v.Index(); ok {
		if bright && i < 8 {
			i += 8
		}
		return c.colors[i]
	}
	if r, g, b, ok := v.RGB(); ok {
		return gfx.RGB(r, g, b)
	}
	return def
}

// paintState is what painting one frame needs, worked out once.
type paintState struct {
	fg, bg, cur, selFG, selBG gfx.Color
	thick                     float64 // line thickness for underlines
	spans                     []markSpan
}

// paint draws the grid, the selection, find marks, the cursor (when
// showCursor) and the scroll bar.
func (c *core) paint(p *widget.Painter, showCursor, focused bool) {
	c.metrics()
	var ps paintState
	ps.fg, ps.bg, ps.cur, ps.selFG, ps.selBG = c.themeColors()
	modes := c.scr.Modes()
	if modes.ReverseVideo {
		ps.fg, ps.bg = ps.bg, ps.fg
	}
	ps.thick = math.Max(1/c.mScale, math.Round(c.ch/16*c.mScale)/c.mScale)
	c.updateMarks()
	// The shaped-text cache holds at least a screenful; it is emptied
	// only between paints, so one paint never shapes a cell twice.
	if len(c.runs) > max(4096, 2*c.rows*c.cols) {
		clear(c.runs)
	}
	sz := c.base.Size()
	p.Fill(gfx.Rect{W: sz.W, H: sz.H}, ps.bg)
	first := c.firstShown()
	n := c.rows
	if c.frac > 0 {
		n++
	}
	for i := 0; i < n; i++ {
		ln := first + int64(i)
		y := pad + float64(i)*c.ch - c.frac
		if y >= sz.H {
			break
		}
		c.paintRow(p, &ps, ln, y)
	}
	if showCursor && modes.CursorVisible {
		c.paintCursor(p, &ps, modes, focused)
	}
	c.bar.Paint(p)
}

// cellLook is how one cell is drawn.
type cellLook struct {
	fg, bg gfx.Color
	bold   bool
}

// look works out a cell's colours: its style, then the selection and
// find marks over it.
func (c *core) look(ps *paintState, cell vt.Cell, ln int64, col int, mark int) cellLook {
	st := cell.Style
	bold := st.Attr&vt.AttrBold != 0
	l := cellLook{
		fg:   c.resolve(st.FG, ps.fg, bold && c.opt.BoldFonts == nil),
		bg:   c.resolve(st.BG, ps.bg, false),
		bold: bold,
	}
	if st.Attr&vt.AttrReverse != 0 {
		l.fg, l.bg = l.bg, l.fg
	}
	if st.Attr&vt.AttrFaint != 0 {
		l.fg = mix(l.fg, l.bg, 0.45)
	}
	if st.Attr&vt.AttrInvisible != 0 {
		l.fg = l.bg
	}
	switch {
	case c.sel.contains(ln, col):
		l.fg, l.bg = ps.selFG, ps.selBG
	case mark == 2:
		l.fg, l.bg = ps.bg, c.colors[3]
	case mark == 1:
		l.bg = mix(l.bg, c.colors[3], 0.45)
	}
	return l
}

// paintRow draws stable line ln with its top at y.
func (c *core) paintRow(p *widget.Painter, ps *paintState, ln int64, y float64) {
	line := c.scr.AbsLine(ln)
	if line == nil {
		return
	}
	spans := c.findMark.line(ln)
	markAt := func(col int) int {
		m := 0
		for _, s := range spans {
			if s.covers(ln, col) {
				if s.cur {
					return 2
				}
				m = 1
			}
		}
		return m
	}
	ncol := min(len(line), c.cols)
	// Backgrounds, in runs of one colour.
	runStart, runBG := 0, ps.bg
	flush := func(end int) {
		if end > runStart && runBG != ps.bg {
			x0 := pad + float64(runStart)*c.cw
			p.Fill(gfx.Rect{X: x0, Y: y, W: float64(end-runStart) * c.cw, H: c.ch}, runBG)
		}
	}
	looks := make([]cellLook, c.cols)
	for col := 0; col < c.cols; col++ {
		var cell vt.Cell
		if col < ncol {
			cell = line[col]
		}
		l := c.look(ps, cell, ln, col, markAt(col))
		looks[col] = l
		if l.bg != runBG {
			flush(col)
			runStart, runBG = col, l.bg
		}
	}
	flush(c.cols)
	// Text and its lines.
	base := y + c.ascent
	for col := 0; col < ncol; col++ {
		cell := line[col]
		if cell.Width == 0 || cell.Spacer() {
			continue
		}
		l := looks[col]
		x := pad + float64(col)*c.cw
		w := float64(cell.Width) * c.cw
		if cell.Rune != 0 && cell.Rune != ' ' && cell.Style.Attr&vt.AttrInvisible == 0 {
			c.drawText(p, c.scr.CellText(cell), l.bold, x, base, l.fg)
		}
		c.decorate(p, ps, cell, x, y, w, base, l.fg)
	}
}

// drawText draws s with its pen at (x, base).
func (c *core) drawText(p *widget.Painter, s string, bold bool, x, base float64, col gfx.Color) {
	k := runKey{s, bold && c.bold != c.face}
	run, ok := c.runs[k]
	if !ok {
		f := c.face
		if k.bold {
			f = c.bold
		}
		run = f.Shape(s, false)
		c.runs[k] = run
	}
	p.Text.DrawRun(p.Canvas, run, x, base, col)
}

// decorate draws a cell's underline, strikethrough and overline, and
// the underline of a hovered link.
func (c *core) decorate(p *widget.Painter, ps *paintState, cell vt.Cell, x, y, w, base float64, fg gfx.Color) {
	st := cell.Style
	u := st.Attr.Underline()
	if cell.Link != 0 && cell.Link == c.hoverLink && u == vt.UnderlineNone {
		u = vt.UnderlineSingle
	}
	t := ps.thick
	if u != vt.UnderlineNone {
		col := fg
		if v, ok := c.scr.UnderlineColor(st); ok {
			col = c.resolve(v, fg, false)
		}
		uy := math.Min(base+2*t, y+c.ch-t)
		switch u {
		case vt.UnderlineDouble:
			p.Fill(gfx.Rect{X: x, Y: uy - t, W: w, H: t}, col)
			p.Fill(gfx.Rect{X: x, Y: math.Min(uy+t, y+c.ch-t), W: w, H: t}, col)
		case vt.UnderlineCurly:
			amp := math.Max(t, 2)
			var pts []gfx.Point
			for i := 0; i <= 8; i++ {
				px := x + w*float64(i)/8
				py := uy - amp/2 + amp/2*math.Sin(float64(i)*math.Pi/2+math.Pi*(x/c.cw))
				pts = append(pts, gfx.Point{X: px, Y: py})
			}
			p.Polyline(pts, t, col)
		case vt.UnderlineDotted:
			for dx := 0.0; dx < w; dx += 2 * t {
				p.Fill(gfx.Rect{X: x + dx, Y: uy, W: t, H: t}, col)
			}
		case vt.UnderlineDashed:
			dash := w / 4
			p.Fill(gfx.Rect{X: x, Y: uy, W: dash, H: t}, col)
			p.Fill(gfx.Rect{X: x + 2*dash, Y: uy, W: dash, H: t}, col)
		default:
			p.Fill(gfx.Rect{X: x, Y: uy, W: w, H: t}, col)
		}
	}
	if st.Attr&vt.AttrStrike != 0 {
		p.Fill(gfx.Rect{X: x, Y: math.Round((base-c.ascent*0.3)*c.mScale) / c.mScale, W: w, H: t}, fg)
	}
	if st.Attr&vt.AttrOverline != 0 {
		p.Fill(gfx.Rect{X: x, Y: y, W: w, H: t}, fg)
	}
}

// paintCursor draws the text cursor when its row is in view. Unfocused,
// a block cursor is drawn hollow.
func (c *core) paintCursor(p *widget.Painter, ps *paintState, m vt.Modes, focused bool) {
	cx, cy := c.scr.Cursor()
	ln := c.scr.LastLine() - int64(c.rows) + 1 + int64(cy)
	r := c.cellRect(ln, cx)
	if r.Y+r.H <= 0 || r.Y >= c.base.Size().H {
		return
	}
	line := c.scr.AbsLine(ln)
	var cell vt.Cell
	if cx < len(line) {
		cell = line[cx]
	}
	if cell.Width == 2 {
		r.W *= 2
	}
	t := math.Max(ps.thick, math.Round(c.mScale*1.5)/c.mScale)
	switch {
	case !focused:
		p.Fill(gfx.Rect{X: r.X, Y: r.Y, W: r.W, H: t}, ps.cur)
		p.Fill(gfx.Rect{X: r.X, Y: r.Y + r.H - t, W: r.W, H: t}, ps.cur)
		p.Fill(gfx.Rect{X: r.X, Y: r.Y, W: t, H: r.H}, ps.cur)
		p.Fill(gfx.Rect{X: r.X + r.W - t, Y: r.Y, W: t, H: r.H}, ps.cur)
	case m.CursorShape == vt.CursorBar:
		p.Fill(gfx.Rect{X: r.X, Y: r.Y, W: t, H: r.H}, ps.cur)
	case m.CursorShape == vt.CursorUnderline:
		p.Fill(gfx.Rect{X: r.X, Y: r.Y + r.H - t, W: r.W, H: t}, ps.cur)
	default:
		p.Fill(r, ps.cur)
		if cell.Rune != 0 && cell.Rune != ' ' {
			c.drawText(p, c.scr.CellText(cell), cell.Style.Attr&vt.AttrBold != 0, r.X, r.Y+c.ascent, c.pal.CursorText)
		}
	}
}
