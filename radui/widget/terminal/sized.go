package terminal

import (
	"math"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// Text of other sizes (Options.TextSizing). A block of such text covers
// several rows, and each row draws only its own part of it: the text is
// drawn as if whole, clipped to the row's cells of the block. So rows can
// still be painted one by one, and a block that is partly scrolled away or
// written over shows what is left.

const (
	// maxSizedDraw is how many bytes of a block's text are drawn: more
	// than fit in the widest block at the smallest size.
	maxSizedDraw = 1024
	// minSizedFit is the smallest size, 1 for the normal one, that text
	// too wide for its block is given to fit; what is still too wide then
	// is cut off.
	minSizedFit = 0.25
	// maxSizedCache bounds the cache of laid-out blocks, in bytes, as
	// maxSizedRuns does for their number. It may hold more within a
	// frame.
	maxSizedCache = 8 << 20
	maxSizedRuns  = 4096
)

// sizedID keys the cache of laid-out blocks. Its text's Col and Row are 0.
type sizedID struct {
	t      vt.SizedText
	bold   bool
	rx, ry uint8 // paintState's, for masks
}

// sizedRun is a block laid out. Positions are from the block's top left
// corner.
type sizedRun struct {
	runs []text.Run
	text string  // what runs shows
	x, y float64 // of the start of the baseline, in logical units
	// A box character has a mask instead, at (mx, my) in device pixels, as
	// large as the row's size has it.
	mask   *gfx.Mask
	mx, my int
	deco   decoLook
	dy     int // the top of the text's area, in device pixels
}

// sizedScale is the size t is drawn at, 1 for the normal one.
func sizedScale(t *vt.SizedText) float64 {
	if t.Den > 0 {
		return float64(t.Scale*t.Num) / float64(t.Den)
	}
	return float64(t.Scale)
}

// sizedPlace is how much of free space goes before the text.
func sizedPlace(a vt.SizeAlign, free float64) float64 {
	switch a {
	case vt.SizeEnd:
		return free
	case vt.SizeCenter:
		return free / 2
	}
	return 0
}

// trimSized empties the cache of laid-out blocks when it has grown too
// large. It is called between paints.
func (c *core) trimSized() {
	if len(c.blocks) > max(maxSizedRuns, 2*c.rows*c.cols) || c.blockBytes > maxSizedCache {
		clear(c.blocks)
		c.blockBytes = 0
	}
}

// layoutSized lays out the block of t.
func (c *core) layoutSized(ps *paintState, t vt.SizedText, bold bool) *sizedRun {
	t.Col, t.Row = 0, 0
	bold = bold && c.bold != c.face
	k := sizedID{t, bold, uint8(ps.rx), uint8(ps.ry)}
	if r, ok := c.blocks[k]; ok && (r.mask == nil || ps.device) {
		return r
	}
	s := sizedScale(&t)
	w, h := t.Scale*t.Width*ps.w, t.Scale*ps.h // the block
	th := max(1, int(math.Round(s*float64(ps.h))))
	r := &sizedRun{dy: int(math.Round(sizedPlace(t.VAlign, float64(h)-s*float64(ps.h))))}
	r.deco = decoLook{thick: lineThick(th), ascent: int(math.Round(s * c.ascent * c.mScale)), h: th, scale: s * c.mScale}
	bytes := 256 + len(t.Text)
	if b, n := utf8.DecodeRuneInString(t.Text); n == len(t.Text) && drawsBox(b) && ps.device && !c.opt.FontBoxDrawing {
		tw := max(1, int(math.Round(s*float64(ps.w))))
		r.mask = drawBox(b, tw*ps.rx, th*ps.ry, r.deco.thick*ps.ry)
		r.mx = int(math.Round(sizedPlace(t.HAlign, float64(w-tw)))) * ps.rx
		r.my = r.dy * ps.ry
		bytes += len(r.mask.Pix)
	} else {
		var tw float64
		r.text = cutText(t.Text, maxSizedDraw)
		r.runs, tw = c.shapeSized(r.text, bold, s, float64(w)/c.mScale)
		for _, run := range r.runs {
			bytes += len(run.Glyphs) * 80
		}
		if t.Den > 0 {
			r.x = max(0, sizedPlace(t.HAlign, float64(w)/c.mScale-tw))
		}
		r.y = float64(r.dy)/c.mScale + s*c.ascent
	}
	c.blocks[k] = r
	c.blockBytes += bytes
	return r
}

// cutText returns the start of s, n bytes at most, without a part of a
// character at its end.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// shapeSized lays out s on one line at size times the normal size, or
// smaller if it is wider than maxW. It returns the line's runs and width.
func (c *core) shapeSized(s string, bold bool, size, maxW float64) ([]text.Run, float64) {
	face := *c.face
	if bold {
		face = *c.bold
	}
	// Normal text has a cell for each character, which is not quite as
	// wide as the font says: it is whole device pixels. Give this text the
	// same spacing, so that it has the width the program counts on.
	grid := 1.0
	if m := face.Advance("M"); m > 0 {
		grid = c.cw / m
	}
	face.Size *= size
	var runs []text.Run
	var w float64
	lay := func() {
		l := face.Layout(s, text.Options{Align: text.AlignLeft}).Lines[0]
		runs, w = l.Runs, l.Width*grid
		for i := range runs {
			r := &runs[i]
			r.X = (r.X + l.X) * grid
			r.Advance *= grid
			for j := range r.Glyphs {
				r.Glyphs[j].X *= grid
				r.Glyphs[j].Advance *= grid
			}
		}
	}
	lay()
	if w > maxW*(1+1e-6) {
		face.Size *= min(1, max(minSizedFit/size, maxW/w))
		lay()
	}
	return runs, w
}

// drawSized draws the columns from a to b of the row at y, all of the
// block that t, the cell at a, belongs to. The canvas has the rpx transform.
func (c *core) drawSized(p *widget.Painter, ps *paintState, t vt.SizedText, cell vt.Cell, a, b, y int, bold bool, fg gfx.Color) {
	deco := c.decorated(&cell)
	shows := cell.Style.Attr&vt.AttrInvisible == 0 && t.Text != "" && t.Text != " "
	if !deco && !shows {
		return
	}
	r := c.layoutSized(ps, t, bold)
	x, y := (a-t.Col)*ps.w, y-t.Row*ps.h // the block's corner
	p.Save()
	defer p.Restore()
	p.Canvas.ClipRect(gfx.Rect{X: float64(a * ps.w), Y: float64(y + t.Row*ps.h), W: float64((b - a) * ps.w), H: float64(ps.h)})
	switch {
	case !shows:
	case r.mask != nil:
		p.Canvas.DrawMask(r.mask, ps.ox+x*ps.rx+r.mx, ps.oy+y*ps.ry+ps.rdy+r.my, fg)
	default:
		p.Canvas.SetTransform(ps.rlg)
		s := r.text
		if _, ok := p.Canvas.(text.GlyphDrawer); ok && (t.Row > 0 || t.Col > 0) {
			// The other parts of the block must not repeat its text.
			s = strings.Repeat(" ", len(s))
		}
		for _, run := range r.runs {
			drawRun(p, run, s, float64(x)/c.mScale+r.x+run.X, float64(y)/c.mScale+r.y, fg)
		}
		p.Canvas.SetTransform(ps.rpx)
	}
	if deco {
		w := t.Scale * ps.w
		for i := t.Col / t.Scale; i <= (t.Col+b-a-1)/t.Scale; i++ {
			c.decorate(p, &r.deco, cell, x+i*w, y+r.dy, w, fg)
		}
	}
}

// sizedEnd returns the end of the cells of line from col on that are of
// one block, up to column to; t is the cell at col.
func (c *core) sizedEnd(line []vt.Cell, t vt.SizedText, col, to int) int {
	for col++; col < to; col++ {
		t.Col++
		if u, ok := c.scr.SizedText(line[col]); !ok || u != t {
			break
		}
	}
	return col
}

// blockAt returns the position of the first cell of the block that t, the
// cell at p, belongs to. That cell stands for the block's text: the block
// is selected or marked if the cell is, and copied with it. It is false if
// the cell is gone, or something else is there.
func (c *core) blockAt(p vt.Pos, t vt.SizedText) (vt.Pos, bool) {
	q := vt.Pos{Line: p.Line - int64(t.Row), Col: p.Col - t.Col}
	t.Col, t.Row = 0, 0
	u, ok := c.scr.SizedText(c.cellAtPos(q))
	if !ok || u != t {
		return p, false
	}
	return q, true
}

// cursorCells returns the columns from a to b that the cursor covers on
// line ln. On sized text it covers the whole block, and top and bottom say
// whether ln is the block's first and last row.
func (c *core) cursorCells(ln int64) (a, b int, top, bottom bool) {
	cx, _ := c.scr.Cursor()
	at := vt.Pos{Line: c.cursorLine(), Col: cx}
	cell := c.cellAtPos(at)
	t, ok := c.scr.SizedText(cell)
	if !ok {
		if ln != at.Line {
			return 0, 0, false, false
		}
		return cx, cx + max(1, int(cell.Width)), true, true
	}
	row := int64(t.Row) + ln - at.Line
	if row < 0 || row >= int64(t.Scale) {
		return 0, 0, false, false
	}
	line := c.scr.AbsLine(ln)
	t.Row = int(row)
	first := cx - t.Col
	for i := range t.Scale * t.Width {
		t.Col = i
		if a = first + i; a < 0 || a >= len(line) {
			continue
		}
		if u, ok := c.scr.SizedText(line[a]); ok && u == t {
			return a, c.sizedEnd(line, t, a, len(line)), row == 0, t.Row == t.Scale-1
		}
	}
	return 0, 0, false, false
}

// blocksKey is a hash of what the sized text on line ln shows of other
// rows: whether its blocks are selected or marked (see blockAt).
func (c *core) blocksKey(ln int64) uint64 {
	var h uint64
	line := c.scr.AbsLine(ln)
	for col := 0; col < len(line); col++ {
		t, ok := c.scr.SizedText(line[col])
		if !ok {
			continue
		}
		if at, ok := c.blockAt(vt.Pos{Line: ln, Col: col}, t); ok && t.Row > 0 {
			v := uint64(c.findMark.markAt(at)) << 1
			if c.selected(at, &rowLayout{wide: 1}) { // such rows have no other layout
				v |= 1
			}
			h = (h ^ (v + uint64(col)<<3 + 8)) * 0x100000001b3
			h ^= h >> 29
		}
		col = c.sizedEnd(line, t, col, len(line)) - 1
	}
	return h
}
