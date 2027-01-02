package vt

import uw "git.radon.win/radon/radgo/radlib/unicode/width"

// The VT420's operations on rectangles of cells: DECCRA copies one, DECFRA
// fills it, DECERA and DECSERA erase it, DECCARA and DECRARA change the
// attributes in it. None moves the cursor. What xterm does decides where
// DEC's manual leaves room.

// rect is a rectangle of cells, the edges inclusive.
type rect struct{ top, left, bot, right int }

// rectBounds is how far a rectangle can go: in origin mode to the margins.
func (s *Screen) rectBounds() rect {
	if s.cur.origin {
		return rect{s.top, s.left, s.bot, s.right}
	}
	return rect{0, 0, s.rows - 1, s.cols - 1}
}

// rectAt reads a rectangle from the parameters i to i+3: top, left, bottom
// and right. Those left out are the edges, and so are those past them. ok is
// false for one that ends before it begins.
func (s *Screen) rectAt(p *params, i int) (r rect, ok bool) {
	b := s.rectBounds()
	r.top, r.left = s.rectCorner(p, i)
	r.bot = min(b.top+p.get(i+2, s.rows)-1, b.bot)
	r.right = min(b.left+p.get(i+3, s.cols)-1, b.right)
	return r, r.top <= r.bot && r.left <= r.right
}

// rectCorner reads the first two of them.
func (s *Screen) rectCorner(p *params, i int) (top, left int) {
	b := s.rectBounds()
	return min(b.top+p.get(i, 1)-1, b.bot), min(b.left+p.get(i+1, 1)-1, b.right)
}

// rectangle does the control function CSI ... $ final, and reports whether it
// is one of these.
func (s *Screen) rectangle(p *params, final byte) bool {
	switch final {
	case 'v', 'x', 'z', '{', 'r', 't':
		if s.pend.armed && s.buf == s.primary {
			s.redrawResize() // as before text
		}
	}
	switch final {
	case 'v': // DECCRA
		if r, ok := s.rectAt(p, 0); ok {
			s.copyRect(r, p)
		}
	case 'x': // DECFRA
		// A character that needs two cells, or none, can't fill one.
		c := rune(p.get(0, ' '))
		if c >= 0x5f && c <= 0x7e && s.cur.charset[s.cur.gl] == charsetDECGraphics {
			c = decGraphics[c-0x5f]
		}
		if r, ok := s.rectAt(p, 1); ok && c >= ' ' && !isControlRune(c) && uw.Rune(c) == 1 {
			s.noteRTL(c)
			s.fillRect(r, Cell{Rune: c, Width: 1, Style: s.cur.style})
		}
	case 'z': // DECERA
		if r, ok := s.rectAt(p, 0); ok {
			s.fillRect(r, blank(s.cur.style))
		}
	case '{': // DECSERA
		if r, ok := s.rectAt(p, 0); ok {
			s.wipeRect(r)
		}
	case 'r', 't': // DECCARA, DECRARA
		if r, ok := s.rectAt(p, 0); ok && p.n > 4 {
			s.changeRect(r, p, final == 't')
		}
	default:
		return false
	}
	return true
}

// clearForRect makes room for new cells in columns left to right of row y:
// what is cut by the edges, or has a cell in there, goes.
func (s *Screen) clearForRect(y, left, right int) {
	line := s.buf.lines[y]
	s.splitWide(line, left)
	s.splitWide(line, right+1)
	if s.sized.any {
		s.eraseSizedRow(y, left, right+1)
	}
	s.dirty[y] = true
}

func (s *Screen) fillRect(r rect, c Cell) {
	for y := r.top; y <= r.bot; y++ {
		right := min(r.right, s.rowCols(y)-1)
		if r.left > right {
			continue
		}
		s.clearForRect(y, r.left, right)
		fillCells(s.buf.lines[y][r.left:right+1], c)
	}
}

// wipeRect is DECSERA: characters that are not protected (DECSCA) become
// blanks, which keep their colours and attributes.
func (s *Screen) wipeRect(r rect) {
	for y := r.top; y <= r.bot; y++ {
		for x := r.left; x <= min(r.right, s.rowCols(y)-1); x++ {
			if st := s.buf.lines[y][x].Style; st.Attr&AttrProtected == 0 {
				s.setCell(x, y, Cell{Rune: ' ', Width: 1, Style: st})
			}
		}
	}
}

// copyRect is DECCRA: a copy of from goes to the row and column in parameters
// 5 and 6, as far as it fits. There is one page only, so those in 4 and 7 say
// nothing. Half a wide character, and text of other sizes, are copied as
// blanks.
func (s *Screen) copyRect(from rect, p *params) {
	b := s.rectBounds()
	top, left := s.rectCorner(p, 5)
	h, w := min(from.bot-from.top, b.bot-top)+1, min(from.right-from.left, b.right-left)+1
	cells := make([]Cell, 0, h*w) // the two can overlap
	for y := from.top; y < from.top+h; y++ {
		row := s.buf.lines[y][from.left : from.left+w]
		for x, c := range row {
			if c.Width == 0 && x == 0 || c.Width == 2 && x == w-1 || c.Width == 1 && c.Rune == 0 || isSized(c.Rune) {
				c = blank(c.Style)
			}
			c.Wrapped = false
			cells = append(cells, c)
		}
	}
	full := w
	for i := range h {
		if w := min(w, s.rowCols(top+i)-left); w > 0 {
			s.clearForRect(top+i, left, left+w-1)
			line := s.buf.lines[top+i]
			copy(line[left:left+w], cells[i*full:])
			s.fixWideEdge(line[:left+w])
		}
	}
}

// changeRect is DECCARA, which changes the text by the SGR codes that follow
// the rectangle, and DECRARA (reverse), which turns attributes over. Unless
// DECSACE has asked for the rectangle, it is the text from its first corner to
// its last that changes, whole lines between. DECCARA takes all codes, as in
// kitty, but 0 leaves the colours alone, as in xterm.
func (s *Screen) changeRect(r rect, p *params, reverse bool) {
	var flip Attr
	for _, v := range p.vals[4:p.n] {
		flip ^= rectAttr(v)
	}
	var sgr styleChange
	if !reverse {
		sgr = s.styleChange(p)
	}
	change := func(st *Style) {
		if !reverse {
			sgr.apply(st)
			return
		}
		a := st.Attr ^ flip
		if flip&AttrUnderline != 0 { // its style goes with it
			u := UnderlineNone
			if a&AttrUnderline != 0 {
				u = UnderlineSingle
			}
			a = a.WithUnderline(u)
		}
		st.Attr = a
	}
	for y := r.top; y <= r.bot; y++ {
		left, right := r.left, r.right
		if s.rectExtent != 2 {
			if y > r.top {
				left = 0
			}
			if y < r.bot {
				right = s.cols - 1
			}
		}
		line := s.buf.lines[y]
		if right = min(right, s.rowCols(y)-1); left > right {
			continue
		}
		// A wide character goes by its first half.
		if line[left].Width == 0 && left > 0 {
			left++
		}
		if line[right].Width == 2 && right+1 < s.rowCols(y) {
			right++
		}
		for x := left; x <= right; x++ {
			change(&line[x].Style)
		}
		s.dirty[y] = true
	}
}

// styleChange is what DECCARA's codes do to any style, worked out once: a code
// sets a part of a style or leaves it, whatever it was.
type styleChange struct {
	to         Style
	keep       Attr // the attributes that stay
	fg, bg, ul bool // the colours that stay
}

func (s *Screen) styleChange(p *params) styleChange {
	const none Color = 0xff << colorKindShift // no code gives this
	set := Style{FG: none, BG: none, Attr: ^Attr(0)}
	clear := Style{FG: none, BG: none, UL: 1}
	s.changeStyle(&set, p, 4)
	s.changeStyle(&clear, p, 4)
	// The underline colour is the one of the second time: the table may have
	// given the first one's id away in between, as no cell has it yet.
	return styleChange{to: clear, keep: set.Attr &^ clear.Attr,
		fg: clear.FG == none, bg: clear.BG == none, ul: set.UL == 0 && clear.UL == 1}
}

func (c *styleChange) apply(st *Style) {
	st.Attr = st.Attr&c.keep | c.to.Attr
	if !c.fg {
		st.FG = c.to.FG
	}
	if !c.bg {
		st.BG = c.to.BG
	}
	if !c.ul {
		st.UL = c.to.UL
	}
}

// rectAttr is the attribute that SGR v sets, of those DECRARA can turn over,
// and for 0 the four that a VT420 has.
func rectAttr(v int) Attr {
	switch v {
	case 0:
		return AttrBold | AttrUnderline | AttrBlink | AttrReverse
	case 1:
		return AttrBold
	case 4:
		return AttrUnderline
	case 5:
		return AttrBlink
	case 7:
		return AttrReverse
	case 8:
		return AttrInvisible
	}
	return 0
}

// selectExtent is DECSACE: whether DECCARA and DECRARA change a stream of text
// (0 and 1) or a rectangle (2).
func (s *Screen) selectExtent(v int) {
	if v > 2 {
		s.unknown()
		return
	}
	s.rectExtent = uint8(v)
}
