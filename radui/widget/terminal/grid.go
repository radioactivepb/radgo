package terminal

import (
	"image"
	"math"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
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
//
// The grid is painted in cells of whole device pixels from an origin on
// a whole device pixel. px is the transform for coordinates in device
// pixels from that origin, and lg the one for logical units from it,
// which text is drawn with.
type paintState struct {
	fg, bg, cur, selFG, selBG gfx.Color

	px, lg gfx.Affine
	w, h   int // the cell's size
	// rpx and rlg are px and lg for the text of the row under way, which can
	// be rx times as wide and ry times as high as others (setRow). In it a
	// position in device pixels is at (x*rx, y*ry+rdy) from the origin.
	rpx, rlg    gfx.Affine
	rx, ry, rdy int
	thick       int // line thickness for underlines
	// device reports that the canvas has the window's pixels: ox, oy is
	// then the origin on it. Otherwise (printing, a PDF) box characters
	// come from the font.
	device bool
	ox, oy int
	view   image.Rectangle // the part of the grid shown
	clip   image.Rectangle // the part of view to paint
}

// clipper is a canvas that says what part of it is painted, in device
// pixels.
type clipper interface{ Clip() image.Rectangle }

// snapPx rounds v, in device pixels, to a whole one. A position on the
// middle of a pixel up to rounding error always goes the same way, as
// the painter and dirty.go must agree on it.
func snapPx(v float64) int { return int(math.Floor(v + 0.5 + 1e-6)) }

// viewPx is where the grid goes when the widget's top left corner is at
// (x, y) in device pixels: the grid's origin, and the part of the grid
// that is shown, relative to it. That is whole rows downwards, and
// sideways up to the widget's edge, so that a wide glyph in the last
// column is not cut. It never reaches past a pixel the widget has a part
// of.
func (c *core) viewPx(x, y float64) (origin image.Point, view image.Rectangle) {
	sz, s := c.base.Size(), c.mScale
	origin = image.Pt(snapPx(x+pad*s), snapPx(y+pad*s))
	right, bottom := int(math.Floor(x+sz.W*s+1e-6)), int(math.Floor(y+sz.H*s+1e-6))
	return origin, image.Rect(-int(math.Ceil(s)), 0, right-origin.X, min(c.rows*c.cellPx[1], bottom-origin.Y))
}

// paint draws the grid, the selection, find marks, the cursor, the input
// method's preedit and the scroll bar. It changes nothing that shows:
// what a partial repaint draws must match the rest of the window, so
// everything that changes the picture calls refresh.
func (c *core) paint(p *widget.Painter) {
	if !c.opt.NoPictures {
		start := time.Now()
		defer func() {
			if c.ps.device { // not for a printer or a file
				c.pics.paint = time.Since(start)
			}
		}()
	}
	c.metrics()
	ps := &c.ps
	*ps = paintState{w: c.cellPx[0], h: c.cellPx[1], thick: lineThick(c.cellPx[1])}
	ps.fg, ps.bg, ps.cur, ps.selFG, ps.selBG = c.shownColors()
	m, s := p.Canvas.Transform(), c.mScale
	_, glyphs := p.Canvas.(text.GlyphDrawer)
	ps.device = !glyphs && m.B == 0 && m.C == 0 && m.A == m.D && math.Abs(m.A-s) < 1e-9
	if ps.device {
		var o image.Point
		o, ps.view = c.viewPx(m.E, m.F)
		ps.ox, ps.oy, ps.clip = o.X, o.Y, ps.view
		ps.px = gfx.Translate(float64(ps.ox), float64(ps.oy))
		if cl, ok := p.Canvas.(clipper); ok {
			ps.clip = ps.clip.Intersect(cl.Clip().Sub(image.Pt(ps.ox, ps.oy)))
		}
	} else {
		_, ps.view = c.viewPx(0, 0)
		ps.clip = ps.view
		ps.px = gfx.Scale(1/s, 1/s).Then(gfx.Translate(pad, pad)).Then(m)
	}
	ps.lg = gfx.Scale(s, s).Then(ps.px)

	// The shaped-text cache holds at least a screenful; it is emptied
	// only between paints, so one paint never shapes a cell twice.
	if len(c.runs) > max(4096, 2*c.rows*c.cols) {
		clear(c.runs)
	}
	c.trimSized()
	if !c.shown.ok || !ps.device {
		c.syncPictures(!ps.device)
	}
	sz := c.base.Size()
	p.Fill(gfx.Rect{W: sz.W, H: sz.H}, ps.bg)
	if !ps.clip.Empty() {
		p.Save()
		p.Canvas.SetTransform(ps.px)
		fr := c.fracPx()
		first := c.firstShown()
		for i := (ps.clip.Min.Y + fr) / ps.h; i*ps.h-fr < ps.clip.Max.Y; i++ {
			c.paintRow(p, ps, first+int64(i), i*ps.h-fr)
		}
		p.Restore()
	}
	c.bar.Paint(p)
	c.paintMarks(p)
}

// fracPx is c.frac in device pixels.
func (c *core) fracPx() int { return int(math.Round(c.frac * c.mScale)) }

// shownColors are the colours in use: themeColors, changed places in
// reverse video.
func (c *core) shownColors() (fg, bg, cur, selFG, selBG gfx.Color) {
	fg, bg, cur, selFG, selBG = c.themeColors()
	if c.scr.Modes().ReverseVideo {
		fg, bg = bg, fg
	}
	return
}

// fillPx fills a rectangle under the px transform.
func fillPx(p *widget.Painter, x, y, w, h int, col gfx.Color) {
	if w > 0 && h > 0 {
		p.Canvas.FillRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, col)
	}
}

// cellLook is how one cell is drawn.
type cellLook struct {
	fg, bg gfx.Color
	bold   bool
}

// look works out a cell's colours: its style, then the selection and
// find marks over it. at is the cell's position, or that of the cell that
// stands for it (see blockAt).
func (c *core) look(ps *paintState, cell vt.Cell, at vt.Pos, l *rowLayout, mark int) cellLook {
	st := cell.Style
	bold := st.Attr&vt.AttrBold != 0
	k := cellLook{
		fg:   c.resolve(st.FG, ps.fg, bold && c.opt.BoldFonts == nil),
		bg:   c.resolve(st.BG, ps.bg, false),
		bold: bold,
	}
	if st.Attr&vt.AttrReverse != 0 {
		k.fg, k.bg = k.bg, k.fg
	}
	if st.Attr&vt.AttrFaint != 0 {
		k.fg = mix(k.fg, k.bg, 0.45)
	}
	if st.Attr&vt.AttrInvisible != 0 {
		k.fg = k.bg
	}
	switch {
	case c.selected(at, l):
		k.fg, k.bg = ps.selFG, ps.selBG
	case mark == 2:
		k.fg, k.bg = ps.bg, c.colors[3]
	case mark == 1:
		k.bg = mix(k.bg, c.colors[3], 0.45)
	}
	return k
}

// paintRow draws stable line ln with its top at y, clipped to its row:
// what a row shows depends on nothing outside it, so rows can be painted
// again one by one. The canvas has the px transform.
func (c *core) paintRow(p *widget.Painter, ps *paintState, ln int64, y int) {
	line := c.scr.AbsLine(ln)
	if line == nil {
		return
	}
	p.Save()
	defer p.Restore()
	l := c.rowLayout(ln, line)
	ps.setRow(l.size, y, c.mScale)
	v := ps.view
	p.Canvas.ClipRect(gfx.RectFrom(image.Rect(v.Min.X, max(y, v.Min.Y), v.Max.X, min(y+ps.h, v.Max.Y))))
	// The columns to draw. A cell's text stays within a cell of it (see
	// drawText), and a wide one starts a column before its second half.
	// These are the columns they are drawn in: see rowLayout.
	w := ps.w * ps.rx
	from := max(0, ps.clip.Min.X/w-3)
	to := min(l.n, ps.clip.Max.X/w+2)
	if from >= to {
		return
	}
	spans := c.findMark.line(ln)
	c.paintPictures(p, ps, ln, y, math.MinInt32, belowBackground-1)
	p.Canvas.SetTransform(ps.rpx)
	// Backgrounds, in runs of one colour.
	runStart, runBG := from, ps.bg
	flush := func(end int) {
		if runBG != ps.bg {
			fillPx(p, runStart*ps.w, y, (end-runStart)*ps.w, ps.h, runBG)
		}
	}
	if len(c.looks) < c.cols {
		c.looks = make([]cellLook, c.cols)
	}
	looks := c.looks
	for col := from; col < to; col++ {
		x := l.cell(col)
		var cell vt.Cell
		if x < len(line) {
			cell = line[x]
		}
		at, mark := vt.Pos{Line: ln, Col: x}, 0
		if vt.IsCluster(cell.Rune) {
			if t, ok := c.scr.SizedText(cell); ok {
				at, _ = c.blockAt(at, t)
			}
		}
		if at.Line == ln {
			mark = markOf(spans, at)
		} else {
			mark = c.findMark.markAt(at)
		}
		k := c.look(ps, cell, at, &l, mark)
		looks[col] = k
		if k.bg != runBG {
			flush(col)
			runStart, runBG = col, k.bg
		}
	}
	flush(to)
	p.Canvas.SetTransform(ps.px)
	c.paintPictures(p, ps, ln, y, belowBackground, -1)
	p.Canvas.SetTransform(ps.rpx)
	c.paintPlaceholders(p, ps, &l, line, y)
	// Text, then the lines on it.
	if len(line) < l.n {
		to = min(to, len(line)) // a row that is not whole has no order
	}
	p.Canvas.SetTransform(ps.rlg)
	lines, sized := false, false
	for col := from; col < to; col++ {
		x := l.cell(col)
		cell := &line[x]
		if cell.Width == 0 || cell.Spacer() {
			continue
		}
		if vt.IsCluster(cell.Rune) {
			if _, ok := c.scr.SizedText(*cell); ok {
				sized = true
				continue
			}
		}
		c.drawCell(p, ps, &l, line, x, y, looks[col].bold, looks[col].fg)
		lines = lines || c.decorated(cell)
	}
	p.Canvas.SetTransform(ps.rpx)
	deco := decoLook{thick: ps.thick, ascent: int(math.Round(c.ascent * c.mScale)), h: ps.h, scale: c.mScale}
	for col := from; lines && col < to; col++ {
		if cell := &line[l.cell(col)]; cell.Width != 0 && !cell.Spacer() && c.decorated(cell) {
			if _, ok := c.scr.SizedText(*cell); !ok {
				c.decorate(p, &deco, *cell, col*ps.w, y, int(cell.Width)*ps.w, looks[col].fg)
			}
		}
	}
	for col := from; sized && col < to; col++ {
		x := l.cell(col)
		t, ok := c.scr.SizedText(line[x])
		if !ok {
			continue
		}
		end := col + c.sizedEnd(line, t, x, min(len(line), x+to-col)) - x
		for i := col + 1; i < end; i++ {
			if looks[i] != looks[col] {
				end = i
			}
		}
		c.drawSized(p, ps, t, line[x], col, end, y, looks[col].bold, looks[col].fg)
		col = end - 1
	}
	p.Canvas.SetTransform(ps.px)
	c.paintPictures(p, ps, ln, y, 0, math.MaxInt32)
	c.paintCursor(p, ps, &l, ln, line, y)
	if ln == c.cursorLine() {
		c.paintPreedit(p, ps, &l, y)
	}
}

// textRun is a cell's shaped text; spill marks text that may reach
// further than a cell out of its own.
type textRun struct {
	run   text.Run
	spill bool
	rtl   *rtlRun // for right-to-left text
}

// rtlRun is where in a textRun of right-to-left text the character itself is,
// and the lines that join it to others if they are not in the run.
type rtlRun struct {
	x, w  float64
	lines *text.Run
}

// drawCell draws the character of cell i of line, which is laid out as l and is
// at y. The canvas has the rlg transform.
func (c *core) drawCell(p *widget.Painter, ps *paintState, l *rowLayout, line []vt.Cell, i, y int, bold bool, fg gfx.Color) {
	cell := &line[i]
	if cell.Rune == 0 || cell.Rune == ' ' || cell.Style.Attr&vt.AttrInvisible != 0 {
		return
	}
	x, w := l.col(i)*ps.w, int(cell.Width)*ps.w
	if ps.device && drawsBox(cell.Rune) && !c.opt.FontBoxDrawing {
		p.Canvas.DrawMask(c.boxMask(cell.Rune, w*ps.rx, ps.h*ps.ry), ps.ox+x*ps.rx, ps.oy+y*ps.ry+ps.rdy, fg)
		return
	}
	// (A cell can have no text: one left at the end of a row where a block
	// of sized text did not fit.)
	if s := c.scr.CellText(*cell); s != "" && !(!c.opt.NoPictures && strings.HasPrefix(s, string(rune(vt.PlaceholderRune)))) {
		if l.rtl(i) {
			c.drawRTL(p, ps, l, line, i, s, bold, x, y, w, fg)
			return
		}
		c.drawText(p, ps, s, bold, x, y, w, fg)
	}
}

// drawText draws s in the row at y, starting at x in a cell w wide. What
// it draws never reaches more than a cell's width out of that cell, so a
// repaint of a part of the row knows which cells it needs.
func (c *core) drawText(p *widget.Painter, ps *paintState, s string, bold bool, x, y, w int, col gfx.Color) {
	k := runKey{s: s, bold: bold && c.bold != c.face}
	r, ok := c.runs[k]
	if !ok {
		f := c.face
		if k.bold {
			f = c.bold
		}
		// An ASCII character of any font is narrower than two cells,
		// which are as wide as its M.
		r = textRun{run: f.Shape(s, false), spill: len(s) > 1 || s[0] >= 0x7f}
		c.runs[k] = r
	}
	sc := c.mScale
	if r.spill {
		p.Save()
		defer p.Restore()
		p.Canvas.ClipRect(gfx.Rect{X: float64(x-ps.w) / sc, Y: float64(y) / sc, W: float64(w+2*ps.w) / sc, H: float64(ps.h) / sc})
	}
	drawRun(p, r.run, s, float64(x)/sc, float64(y)/sc+c.ascent, col)
}

// drawRun draws run, whose text is s. A canvas that draws text as text, such
// as a PDF's, is told the text, so that it can be copied and found there.
func drawRun(p *widget.Painter, run text.Run, s string, x, y float64, col gfx.Color) {
	if d, ok := p.Canvas.(text.GlyphDrawer); ok && d.DrawGlyphs(run, s, x, y, col) {
		return
	}
	p.Text.DrawRun(p.Canvas, run, x, y, col)
}

// decorated reports whether decorate draws something on cell.
func (c *core) decorated(cell *vt.Cell) bool {
	return cell.Style.Attr.Underline() != vt.UnderlineNone || cell.Style.Attr&(vt.AttrStrike|vt.AttrOverline) != 0 ||
		cell.Link != 0 && cell.Link == c.hoverLink
}

// decoLook is what the lines on text of one size look like, in device
// pixels.
type decoLook struct {
	thick  int     // of a line
	ascent int     // from the top of the text to its baseline
	h      int     // the text's height
	scale  float64 // device pixels in a logical one, at the normal size
}

// decorate draws a cell's underline, strikethrough and overline, and
// the underline of a hovered link. The cell is at (x, y) and w wide, and
// the canvas has the rpx transform.
func (c *core) decorate(p *widget.Painter, d *decoLook, cell vt.Cell, x, y, w int, fg gfx.Color) {
	st := cell.Style
	u := st.Attr.Underline()
	if cell.Link != 0 && cell.Link == c.hoverLink && u == vt.UnderlineNone {
		u = vt.UnderlineSingle
	}
	t, asc, bottom := d.thick, d.ascent, y+d.h
	if u != vt.UnderlineNone {
		col := fg
		if v, ok := c.scr.UnderlineColor(st); ok {
			col = c.resolve(v, fg, false)
		}
		uy := min(y+asc+2*t, bottom-t)
		switch u {
		case vt.UnderlineDouble:
			fillPx(p, x, uy-t, w, t, col)
			fillPx(p, x, min(uy+t, bottom-t), w, t, col)
		case vt.UnderlineCurly:
			// Two waves a cell, zero at its edges, so cells join.
			amp := math.Max(float64(t), 2*d.scale) / 2
			var pts []gfx.Point
			for i := 0; i <= 16; i++ {
				pts = append(pts, gfx.Point{
					X: float64(x) + float64(w*i)/16,
					Y: float64(uy) - amp*(1-math.Sin(float64(i)*math.Pi/4)),
				})
			}
			p.Polyline(pts, float64(t), col)
		case vt.UnderlineDotted:
			for dx := 0; dx < w; dx += 2 * t {
				fillPx(p, x+dx, uy, t, t, col)
			}
		case vt.UnderlineDashed:
			for i := range 2 {
				a, b := w*i/2, w*i/2+(w+2)/4
				fillPx(p, x+a, uy, b-a, t, col)
			}
		default:
			fillPx(p, x, uy, w, t, col)
		}
	}
	if st.Attr&vt.AttrStrike != 0 {
		fillPx(p, x, y+int(math.Round(float64(asc)*0.7)), w, t, fg)
	}
	if st.Attr&vt.AttrOverline != 0 {
		fillPx(p, x, y, w, t, fg)
	}
}

// How the cursor is drawn (cursorLook).
const (
	cursorHidden = iota
	cursorHollow
	cursorBlock
	cursorBar
	cursorUnder
)

// cursorLook is how the cursor is drawn now. Without the focus, or while
// an input method composes on it, it is hollow and does not blink.
func (c *core) cursorLook() uint8 {
	m := c.scr.Modes()
	switch {
	case !c.showCursor || !m.CursorVisible:
		return cursorHidden
	case !c.base.Focused() || c.preedit != "":
		return cursorHollow
	case c.blinkOff:
		return cursorHidden
	case m.CursorShape == vt.CursorBar:
		return cursorBar
	case m.CursorShape == vt.CursorUnderline:
		return cursorUnder
	}
	return cursorBlock
}

// cursorLine is the stable number of the cursor's line.
func (c *core) cursorLine() int64 {
	_, cy := c.scr.Cursor()
	return c.scr.LastLine() - int64(c.rows) + 1 + int64(cy)
}

// paintCursor draws what line ln, which is line laid out as l and is at y,
// shows of the text cursor. The canvas has the px transform.
func (c *core) paintCursor(p *widget.Painter, ps *paintState, l *rowLayout, ln int64, line []vt.Cell, y int) {
	look := c.cursorLook()
	if look == cursorHidden || ln != c.cursorLine() && !c.opt.TextSizing {
		return
	}
	a, b, top, bottom := c.cursorCells(ln)
	if a >= b {
		return
	}
	v := l.col(a) // the cells of a wide character or a block stay together
	x, w, h := v*ps.w*ps.rx, (b-a)*ps.w*ps.rx, ps.h
	t := max(ps.thick, int(math.Round(c.mScale*1.5)))
	switch look {
	case cursorHollow:
		if top {
			fillPx(p, x, y, w, t, ps.cur)
		}
		if bottom {
			fillPx(p, x, y+h-t, w, t, ps.cur)
		}
		fillPx(p, x, y, t, h, ps.cur)
		fillPx(p, x+w-t, y, t, h, ps.cur)
	case cursorBar:
		if l.rtl(a) {
			x += w - t
		}
		fillPx(p, x, y, t, h, ps.cur)
	case cursorUnder:
		if bottom {
			fillPx(p, x, y+h-t, w, t, ps.cur)
		}
	default:
		fillPx(p, x, y, w, h, ps.cur)
		if a >= len(line) || line[a].Width == 0 || line[a].Spacer() {
			return
		}
		cell := line[a]
		bold := cell.Style.Attr&vt.AttrBold != 0
		if s, ok := c.scr.SizedText(cell); ok {
			cell.Style, cell.Link = vt.Style{Attr: cell.Style.Attr & vt.AttrInvisible}, 0
			p.Canvas.SetTransform(ps.rpx)
			c.drawSized(p, ps, s, cell, v, v+b-a, y, bold, c.pal.CursorText)
			p.Canvas.SetTransform(ps.px)
			return
		}
		p.Canvas.SetTransform(ps.rlg)
		c.drawCell(p, ps, l, line, a, y, bold, c.pal.CursorText)
		p.Canvas.SetTransform(ps.px)
	}
}

// paintPreedit draws the text an input method is composing at the
// cursor, whose row is laid out as l and is at y. It has the normal size in
// every row, as half of it could not be read. The canvas has the px transform.
func (c *core) paintPreedit(p *widget.Painter, ps *paintState, l *rowLayout, y int) {
	if c.preedit == "" {
		return
	}
	cx, _ := c.scr.Cursor()
	x, w := l.col(cx)*ps.w*ps.rx, int(math.Ceil(c.face.Advance(c.preedit)*c.mScale))
	if l.rtl(cx) {
		x = max(0, x+ps.w*ps.rx-w)
	}
	fillPx(p, x, y, w, ps.h, ps.bg)
	fillPx(p, x, y+ps.h-ps.thick, w, ps.thick, ps.fg)
	p.Canvas.SetTransform(ps.lg)
	s := c.mScale
	p.DrawText(c.face, c.preedit, float64(x)/s, float64(y)/s+c.ascent-c.face.Metrics().Ascent, ps.fg)
	p.Canvas.SetTransform(ps.px)
}
