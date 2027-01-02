package vt

import (
	"bytes"
	"slices"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
)

// Right-to-left text, as https://terminal-wg.pages.freedesktop.org/bidi/ has
// it: the cells lie in the order of the text, which is what programs count
// on, and Order says where each is to be drawn.
//
// The orders are worked out when they are asked for, a paragraph at a time,
// and kept until the screen changes. A paragraph that is then what it was keeps
// those it had. Nothing is looked at while no right-to-left character has
// come, which print notes.

// RowOrder is where the cells of a row are drawn.
//
// Experimental: new in 1.6.
type RowOrder struct {
	Col  []int  // the column that cell x is drawn in
	Cell []int  // the cell that is drawn in column x
	RTL  []bool // whether the text of cell x runs from right to left

	// FromRight says that the row's paragraph goes from right to left: the
	// row starts at its right end.
	FromRight bool
}

// bidiState is what a Screen keeps for it.
type bidiState struct {
	on  bool        // SetBidi
	any bool        // whether a cell can hold a right-to-left character
	set [2]bidiMode // of the main and the alternate screen

	due    bool // the orders of the rows can be others than those drawn
	orders map[int64]*RowOrder
	drawn  []*RowOrder // by row, as of the last ClearDirty

	// paras are the paragraphs with right-to-left text that were put in order
	// last, by their first lines; turn counts the changes of the screen
	// between which orders were asked for.
	paras map[int64]*bidiPara
	turn  uint64

	text  []byte // for paragraphOrders
	units []bidiUnit
	rows  []bidiRow
}

// bidiPara is a paragraph, or a piece of one, and the orders of its rows,
// which are not changed any more.
type bidiPara struct {
	text   []byte
	units  []bidiUnit
	rows   []bidiRow
	mode   bidiMode
	cols   int
	orders []*RowOrder
	turn   uint64 // when it was last asked for
}

// bidiMode is what programs can set.
type bidiMode struct {
	explicit bool // BDSM reset: the program has put the text in order itself
	rtl      bool // SCP 2: paragraphs go from right to left
	auto     bool // mode 2501: unless the first letter says otherwise
}

// bidiUnit is a character, or the part of a block of sized text in one row.
type bidiUnit struct{ x, w int }

// bidiRow is a row of a paragraph: its units are those up to end.
type bidiRow struct {
	end  int
	cols int // the columns that can have text
	used int // the cells that the units cover
	tall bool
}

// maxBidiRows is the most rows that are put in order together. A longer
// paragraph is taken in pieces.
const maxBidiRows = 200

// SetBidi sets whether the front end draws right-to-left text in the order that
// Order gives. Off, as in a new Screen, Order is nil for every line, and
// programs that ask are told that the order is theirs to make. It is a setting
// of the front end, and a reset leaves it alone.
//
// Experimental: new in 1.6.
func (s *Screen) SetBidi(on bool) {
	if s.bidi.on != on {
		s.bidi.on = on
		s.staleOrders()
		s.markAllDirty()
	}
}

// Order returns how line n (see Pos) is drawn, or nil if its cells are drawn
// as they lie, as those of nearly all lines are. It says where each cell goes:
// the cells themselves, and with them the cursor, Pos, copying and searching,
// are in the order of the text. To draw a character whose RTL is set, take its
// mirror image if it has one (see bidi.Mirror), and join Arabic letters (see
// shape.Joins in package font/shape).
//
// A line that was wrapped is put in order with the rest of its paragraph, at
// most 200 rows at a time. Paragraphs go from left to right unless a program
// asks for something else (SCP, mode 2501), and a program that puts its text
// in order itself can turn this off (BDSM, mode 8). Line drawing characters
// separate the text on their two sides, so text stays in its pane or column.
// The two cells of a wide character stay as they are, next to each other, and
// so do the cells of sized text. A row with text of several rows in it is
// drawn as it lies. In a line of double width (see LineSize) only the first
// half of the cells and of the columns changes places.
//
// Dirty also reports the rows that are drawn in another order than before
// because another row of their paragraph has changed.
//
// The result belongs to the Screen: don't modify it, and use it only until the
// next call that changes the Screen.
//
// Experimental: new in 1.6.
func (s *Screen) Order(n int64) *RowOrder {
	if !s.bidi.on { // inlined, as front ends ask for each row they draw
		return nil
	}
	return s.orderOf(n)
}

func (s *Screen) orderOf(n int64) *RowOrder {
	b := &s.bidi
	if !b.any && !s.bidiMode().rtl {
		return nil
	}
	o, ok := b.orders[n]
	if !ok {
		if len(b.orders) > 4*maxBidiRows+4*s.rows { // the view goes through the history
			s.staleOrders()
		}
		s.paragraphOrders(n)
		o = b.orders[n]
	}
	return o
}

// bidiMode is what the program on the screen shown has set.
func (s *Screen) bidiMode() *bidiMode {
	if s.buf == s.alt {
		return &s.bidi.set[1]
	}
	return &s.bidi.set[0]
}

// setBidiMode takes m for the screen shown.
func (s *Screen) setBidiMode(m bidiMode) {
	if now := s.bidiMode(); *now != m {
		*now = m
		if s.bidi.on {
			s.markAllDirty()
		}
	}
}

// staleOrders forgets the orders: the screen has changed, or will.
func (s *Screen) staleOrders() {
	b := &s.bidi
	b.due = true
	if len(b.orders) == 0 {
		return
	}
	clear(b.orders)
	for n, p := range b.paras {
		if p.turn != b.turn {
			delete(b.paras, n)
		}
	}
	b.turn++
}

// newOrder returns an order for a row of cols cells, each in its place.
func newOrder(cols int) *RowOrder {
	places := make([]int, 2*cols)
	o := &RowOrder{Col: places[:cols:cols], Cell: places[cols:], RTL: make([]bool, cols)}
	for x := range cols {
		o.Col[x], o.Cell[x] = x, x
	}
	return o
}

// dirtyOrders marks the rows dirty that are to be drawn in another order than
// they were at the last ClearDirty. A program changes one row, and others of
// its paragraph can move.
func (s *Screen) dirtyOrders() {
	b := &s.bidi
	b.due = false
	if len(b.drawn) == 0 && (!b.on || !b.any && !s.bidiMode().rtl) {
		return
	}
	for y := range s.dirty {
		if s.dirty[y] {
			continue
		}
		var was *RowOrder
		if y+s.shift < len(b.drawn) {
			was = b.drawn[y+s.shift]
		}
		now := s.Order(s.hist.total + int64(y))
		if was != now && (was == nil || now == nil || !slices.Equal(was.Cell, now.Cell) || !slices.Equal(was.RTL, now.RTL)) {
			s.dirty[y] = true
		}
	}
}

// drawnOrders keeps the orders of the rows, which have been drawn.
func (s *Screen) drawnOrders() {
	b := &s.bidi
	b.drawn = b.drawn[:0]
	if !b.on || !b.any && !s.bidiMode().rtl {
		return
	}
	for y := range s.rows {
		b.drawn = append(b.drawn, s.Order(s.hist.total+int64(y)))
	}
}

// mayBeRTL reports whether r is in a block with right-to-left characters.
func mayBeRTL(r rune) bool {
	return r >= 0x590 && (r <= 0x8ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfeff ||
		r >= 0x10800 && r <= 0x10fff || r >= 0x1e800 && r <= 0x1efff)
}

// noteRTL is told of every character that goes into a cell but those that
// aloneWidth knows.
func (s *Screen) noteRTL(r rune) {
	if mayBeRTL(r) {
		s.bidi.any = true
	}
}

// paragraphOrders works out the order of line n, and of the others of its
// paragraph with it.
func (s *Screen) paragraphOrders(n int64) {
	b := &s.bidi
	if b.orders == nil {
		b.orders, b.paras = map[int64]*RowOrder{}, map[int64]*bidiPara{}
	}
	first, last := s.FirstLine(), s.LastLine()
	b.orders[n] = nil
	if n < first || n > last {
		return
	}
	// Up to where the paragraph starts, or not much further than one piece.
	up := func(n int64) (int64, bool) {
		for range maxBidiRows - 1 {
			if n == first || !s.lineWrapped(n-1) {
				return n, true
			}
			n--
		}
		return n, n == first || !s.lineWrapped(n-1)
	}
	from, whole := up(n)
	keep := from // the first line for which this is the piece it is in
	if !whole {
		// Too far from its start: the pieces are those between multiples of
		// maxBidiRows, whichever line is asked for. Those of its lines that
		// are near enough to the start have been, or will be, put in order
		// with that.
		from = n - n%maxBidiRows
		keep = from
		if a, ok := up(from); ok {
			keep = max(from, a+maxBidiRows)
			from = max(from, a)
		}
	}
	mode := *s.bidiMode()
	end := from
	b.text, b.units, b.rows = b.text[:0], b.units[:0], b.rows[:0]
	foreign := false
	for ; end <= last && end < from+maxBidiRows; end++ {
		l := s.AbsLine(end)
		foreign = s.bidiRow(l, wrappedLine(l)) || foreign
		if !wrappedLine(l) {
			end++
			break
		}
	}
	for m := keep; m < end; m++ {
		b.orders[m] = nil
	}
	if !mode.rtl && (mode.explicit || !foreign) {
		return
	}
	p := b.paras[from]
	if p == nil || p.mode != mode || p.cols != s.cols || !slices.Equal(p.rows, b.rows) || !bytes.Equal(p.text, b.text) || !slices.Equal(p.units, b.units) {
		p = &bidiPara{text: bytes.Clone(b.text), units: slices.Clone(b.units), rows: slices.Clone(b.rows), mode: mode, cols: s.cols}
		p.order()
		b.paras[from] = p
	}
	p.turn = b.turn
	for m := keep; m < end; m++ {
		b.orders[m] = p.orders[m-from]
	}
}

// order puts the rows in order.
func (p *bidiPara) order() {
	p.orders = make([]*RowOrder, len(p.rows))
	dir := bidi.LeftToRight
	if p.mode.rtl {
		dir = bidi.RightToLeft
	}
	var res *bidi.Result
	if !p.mode.explicit {
		if p.mode.auto {
			for _, r := range string(p.text) {
				if c := bidi.LookupClass(r); c == bidi.L {
					dir = bidi.LeftToRight
					break
				} else if c == bidi.R || c == bidi.AL {
					dir = bidi.RightToLeft
					break
				}
			}
		}
		res = bidi.Resolve(p.text, dir)
	}
	from := 0
	for i, r := range p.rows {
		if !r.tall {
			p.orders[i] = p.rowOrder(res, from, r, dir == bidi.RightToLeft)
		}
		from = r.end
	}
}

// bidiRow adds a row to the paragraph, and reports whether it has text that
// may go from right to left. Blanks at the end of one that does not go on are
// left out.
func (s *Screen) bidiRow(l []Cell, wrapped bool) (foreign bool) {
	b := &s.bidi
	r := bidiRow{cols: len(l), used: len(l)}
	if lineSize(l) != LineNormal {
		r.cols = len(l) / 2
		r.used = r.cols
	}
	if !wrapped {
		for r.used > 0 && (l[r.used-1].Rune == ' ' || l[r.used-1].Rune == 0 && l[r.used-1].Width == 1) {
			r.used--
		}
	}
	for x := 0; x < r.used; {
		c, w := l[x].Rune, max(int(l[x].Width), 1)
		switch {
		case c < 0x7f:
			if c < ' ' {
				c = ' '
			}
		case isSized(c) && !isPad(c):
			k := s.sizedKey(c)
			r.tall = r.tall || k.scale > 1
			for x+w < r.used && l[x+w].Rune == c+rune(w) && (c+rune(w))%sizedRow > 0 {
				w++
			}
			c = s.Base(c)
		case c >= 0x2500 && c <= 0x259f:
			c = '\u2029' // a paragraph of its own on either side
		default:
			c = s.Base(c)
		}
		if mayBeRTL(c) {
			foreign = true
		} else if c >= 0x7f && c != '\u2029' && bidi.LookupClass(c) == bidi.B || c >= 0x200e && c <= 0x2069 && bidi.LookupClass(c) >= bidi.LRE {
			c = ' ' // no cell should hold one
		}
		b.text = utf8.AppendRune(b.text, c)
		b.units = append(b.units, bidiUnit{x, w})
		x += w
	}
	r.end = len(b.units)
	b.rows = append(b.rows, r)
	return foreign
}

// place puts the cells of unit u into the columns from col on.
func (o *RowOrder) place(u bidiUnit, col int, rtl bool) {
	for i := range u.w {
		o.Col[u.x+i], o.Cell[col+i], o.RTL[u.x+i] = col+i, u.x+i, rtl
	}
}

// rowOrder is the order of a row, whose units start at from, or nil when none
// of it goes from right to left. Without res all of it does. rtl is the
// direction of the paragraph.
func (p *bidiPara) rowOrder(res *bidi.Result, from int, r bidiRow, rtl bool) *RowOrder {
	var levels []uint8
	if res != nil {
		for from+len(levels) < r.end {
			part, _ := res.LineLevels(from+len(levels), r.end) // up to a line drawing character
			levels = append(levels, part...)
		}
		if !rtl && !slices.ContainsFunc(levels, func(l uint8) bool { return l&1 == 1 }) {
			return nil
		}
	}
	o, col := newOrder(p.cols), 0
	o.FromRight = rtl
	if rtl {
		for ; col < r.cols-r.used; col++ {
			o.place(bidiUnit{r.cols - 1 - col, 1}, col, true)
		}
	}
	if res == nil {
		for _, u := range p.units[from:r.end] {
			o.place(u, r.cols-u.x-u.w, true)
		}
	}
	for _, k := range visualOrder(levels) {
		u := p.units[from+k]
		o.place(u, col, levels[k]&1 == 1)
		col += u.w
	}
	return o
}

// visualOrder is rule L2 of the algorithm: the characters with these levels
// from left to right.
func visualOrder(levels []uint8) []int {
	order := make([]int, len(levels))
	most := uint8(0)
	for i, l := range levels {
		order[i], most = i, max(most, l)
	}
	for ; most > 0; most-- {
		for i := 0; i < len(levels); i++ {
			first := i
			for i < len(levels) && levels[i] >= most {
				i++
			}
			slices.Reverse(order[first:i])
		}
	}
	return order
}
