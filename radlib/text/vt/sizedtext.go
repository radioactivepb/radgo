package vt

import (
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

// Text of other sizes (kitty's text sizing protocol, OSC 66). A piece of
// text is drawn in a block of cells. Each cell of the block has Width 1 and
// a Rune that says which block it is of and where in it the cell is:
//
//	bit 30      set
//	bits 9-28   the index of the text and its size in Screen.sized
//	bits 6-8    the row in the block
//	bits 0-5    the column in the block
//
// So cells need nothing else to be drawn, also when only part of a block is
// on the screen, and they scroll into the history like any other. The cells
// that belong together are those with the same index at the places that their
// rows and columns say.

const (
	sizedFlag  = 1 << 30
	sizedRow   = 1 << 6
	sizedIndex = 1 << 9

	maxSizedRows = 7    // of a block
	maxSizedText = 4096 // bytes in one sequence, as the protocol says
	// maxSizedBytes bounds the table: the bytes of its texts, and
	// sizedOverhead for each.
	maxSizedBytes = 16 << 20
	sizedOverhead = 128
)

// maxSized is the most entries of the table, as many as fit in a Rune. A
// variable so tests can fill the table quickly.
var maxSized = 1 << 20

// SizeAlign says where in its block text goes that is smaller than it (see
// SizedText).
//
// Experimental: new in 0.6.
type SizeAlign uint8

const (
	SizeStart SizeAlign = iota // top or left, the default
	SizeEnd                    // bottom or right
	SizeCenter
)

// SizedText is a piece of text drawn over a block of Scale*Width by Scale
// cells, at Scale times the normal size. The zero value is normal text.
//
// With Num and Den above 0 the text is drawn at Scale*Num/Den times the
// normal size, in the part of the block that VAlign and HAlign say. If it is
// still too wide for its block, how to make it fit is up to the front end.
//
// Experimental: new in 0.6.
type SizedText struct {
	Text           string
	Scale, Width   int // 1 to 7; Width is in cells of the size Scale
	Num, Den       int // Num < Den, or both 0
	VAlign, HAlign SizeAlign
	Col, Row       int // which cell of the block this one is
}

// sizedKey is an entry of the table: a text and its size.
type sizedKey struct {
	text         string
	scale, width uint8
	num, den     uint8
	valign       SizeAlign
	halign       SizeAlign
}

func (k *sizedKey) cols() int { return int(k.scale) * int(k.width) }

// sizedTable is a screen's table of sized texts. Like that of the clusters,
// it reclaims entries when it is full (see Screen.collectRefs).
type sizedTable struct {
	any   bool // whether cells can hold sized text
	keys  []sizedKey
	ids   map[sizedKey]int
	free  []int
	bytes int
	wait  int
}

func isSized(r rune) bool { return r >= sizedFlag }

func sizedRune(id, col, row int) rune { return rune(sizedFlag | id*sizedIndex | row*sizedRow | col) }

// sizedAt takes a sized cell's Rune apart.
func sizedAt(r rune) (id, col, row int) {
	return int(r&^sizedFlag) / sizedIndex, int(r) % sizedRow, int(r) % sizedIndex / sizedRow
}

// sizedKey returns the entry that a sized cell's Rune names.
func (s *Screen) sizedKey(r rune) *sizedKey {
	if id, _, _ := sizedAt(r); id < len(s.sized.keys) && s.sized.keys[id].scale > 0 {
		return &s.sized.keys[id]
	}
	return &sizedKey{text: "\uFFFD", scale: 1, width: 1}
}

// SizedText returns the block of sized text that c, a cell of s, belongs to.
// It is false for a cell of normal text, and always so when
// Options.TextSizing is not set.
//
// Experimental: new in 0.6.
func (s *Screen) SizedText(c Cell) (SizedText, bool) {
	if !isSized(c.Rune) {
		return SizedText{}, false
	}
	k := s.sizedKey(c.Rune)
	_, col, row := sizedAt(c.Rune)
	return SizedText{Text: k.text, Scale: int(k.scale), Width: int(k.width), Num: int(k.num), Den: int(k.den),
		VAlign: k.valign, HAlign: k.halign, Col: col, Row: row}, true
}

// internSized returns the table's index for k, or false when the table is
// full.
func (s *Screen) internSized(k sizedKey) (int, bool) {
	t := &s.sized
	if id, ok := t.ids[k]; ok {
		return id, true
	}
	full := func() bool {
		return len(t.free) == 0 && len(t.keys) >= maxSized || t.bytes+len(k.text)+sizedOverhead > maxSizedBytes
	}
	if full() {
		if s.refill(&t.wait); full() {
			return 0, false
		}
	}
	if t.ids == nil {
		t.ids = map[sizedKey]int{}
	}
	id := len(t.keys)
	if n := len(t.free); n > 0 {
		id, t.free = t.free[n-1], t.free[:n-1]
		t.keys[id] = k
	} else {
		t.keys = append(t.keys, k)
	}
	t.ids[k] = id
	t.bytes += len(k.text) + sizedOverhead
	t.any = true
	return id, true
}

// collect frees the entries that are not in used (see Screen.collectRefs).
func (t *sizedTable) collect(used []bool) {
	t.free = t.free[:0]
	for id, u := range used {
		if u {
			continue
		}
		if k := t.keys[id]; k.scale > 0 {
			delete(t.ids, k)
			t.bytes -= len(k.text) + sizedOverhead
			t.keys[id] = sizedKey{}
		}
		t.free = append(t.free, id)
	}
	if len(t.free) == len(t.keys) {
		*t = sizedTable{}
		return
	}
	t.wait = 0
	if n := max(len(t.keys)/8, 1); len(t.free) < n {
		t.wait = n
	}
	if t.bytes > maxSizedBytes/8*7 {
		t.wait = max(t.wait, 1<<12) // a few long texts can fill it
	}
}

// printSized draws text as size says. A width of 0 stands for as many cells
// as each character has, with a block for each. part, if not zero, is the
// only part of the block to draw.
func (s *Screen) printSized(text string, size sizedKey, part sizedPart) {
	if size.width == 0 {
		for g := range segment.Graphemes(text) {
			size.width = uint8(min(uw.Cluster(g), 7))
			if size.width == 0 { // a mark on its own
				s.printPlain(g)
				continue
			}
			s.printBlock(g, size, part)
		}
		return
	}
	s.printBlock(text, size, part)
}

// printPlain prints text at the normal size, as one piece.
func (s *Screen) printPlain(text string) {
	for len(text) > 0 {
		r, n := decodeText(text)
		s.print(r)
		text = text[n:]
	}
}

// printCell prints a character that takes w cells by itself, however many
// runes it has, and reports false if text is anything else.
func (s *Screen) printCell(text string, w int) bool {
	if w > 2 || uw.Cluster(text) != w || segment.FirstGrapheme(text) != len(text) || utf8.RuneCountInString(text) > maxRunes {
		return false
	}
	r, n := utf8.DecodeRuneInString(text)
	if fw := uw.Rune(r); fw == 0 || fw > w {
		return false
	}
	s.print(r)
	if x := s.prevCell(); x >= 0 && n < len(text) {
		line := s.buf.lines[s.cur.y]
		for _, r := range text[n:] {
			line[x].Rune = s.combine(line[x].Rune, r)
		}
		s.lastCell = line[x].Rune
		if w == 2 && line[x].Width == 1 {
			s.widen(x)
		}
	}
	return true
}

// sizedPart is the part of a block to draw: cols by rows cells from column x
// and row y of it. The zero value is all of it.
type sizedPart struct{ x, y, cols, rows int }

// printBlock draws text in one block at the cursor. One that is larger than
// the screen is dropped, as the protocol says.
func (s *Screen) printBlock(text string, size sizedKey, part sizedPart) {
	whole := part == sizedPart{}
	if whole {
		if size.scale == 1 && size.den == 0 && s.printCell(text, int(size.width)) {
			return
		}
		part = sizedPart{cols: size.cols(), rows: int(size.scale)}
	}
	r, _ := utf8.DecodeRuneInString(text)
	s.textBegins(r) // this can change the screen's size
	if part.cols > s.cols || part.rows > s.rows {
		return
	}
	size.text = text
	id, ok := s.internSized(size)
	if !ok {
		s.printPlain(text)
		return
	}
	c := &s.cur
	if c.wrapNext && s.autowrap || c.x+part.cols > s.cols && s.autowrap {
		s.wrapLine()
	}
	c.wrapNext = false
	c.x = min(c.x, s.cols-part.cols)
	if whole {
		s.skipSized(part.cols)
	}
	// Make room for the rows below the cursor's.
	bot := s.bot
	if c.y > bot {
		bot = s.rows - 1
	}
	if more := c.y + part.rows - 1 - bot; more > 0 {
		y := c.y - more
		if c.y >= s.top && y >= s.top && c.y <= s.bot {
			c.y = s.bot
			s.indexN(more)
		}
		c.y = max(y, 0)
	}
	if s.insert && size.scale == 1 {
		s.openGap(s.buf.lines[c.y], c.x, part.cols)
	}
	for j := range part.rows {
		for i := range part.cols {
			s.setCell(c.x+i, c.y+j, Cell{Rune: sizedRune(id, part.x+i, part.y+j), Width: 1, Style: c.style, Link: c.link})
		}
	}
	s.lastRune, s.lastCell = 0, -1
	s.lastAtEdge = c.x+part.cols >= s.cols
	if s.lastAtEdge {
		c.x, c.wrapNext = s.cols-1, s.autowrap
	} else {
		c.x += part.cols
	}
}

// wrapLine goes to the next row, where the text of this one goes on.
func (s *Screen) wrapLine() {
	s.buf.lines[s.cur.y][s.cols-1].Wrapped = true
	s.cur.x = 0
	s.index()
}

// skipSized moves the cursor on until none of the w cells from there is in
// the second or a later row of a block: text goes around those. (Text over
// the first row replaces the block, see setCell.)
func (s *Screen) skipSized(w int) {
	for wraps := 0; ; {
		line := s.buf.lines[s.cur.y]
		x := s.cur.x
		for x < min(s.cur.x+w, s.cols) && !(isSized(line[x].Rune) && line[x].Rune%sizedIndex >= sizedRow) {
			x++
		}
		if x == min(s.cur.x+w, s.cols) {
			return
		}
		for r := line[x].Rune; x < s.cols && line[x].Rune == r; r++ {
			x++
		}
		if x+w <= s.cols {
			s.cur.x = x
			continue
		}
		if !s.autowrap || wraps > s.rows {
			s.cur.x = max(s.cols-w, 0)
			return
		}
		wraps++
		s.wrapLine()
	}
}

// eraseSized blanks the block that the cell at x, y is of, as far as it is
// on the screen. What is of it in the history stays.
func (s *Screen) eraseSized(x, y int) { eraseSizedIn(s.buf.lines, x, y, s.sizedKey, s.dirty) }

func eraseSizedIn(lines [][]Cell, x, y int, key func(rune) *sizedKey, dirty []bool) {
	r := lines[y][x].Rune
	k := key(r)
	id, col, row := sizedAt(r)
	for j := range int(k.scale) {
		y := y - row + j
		if y < 0 || y >= len(lines) {
			continue
		}
		line := lines[y]
		for i := range k.cols() {
			if x := x - col + i; x >= 0 && x < len(line) && line[x].Rune == sizedRune(id, i, j) {
				line[x] = blank(line[x].Style)
				if y < len(dirty) {
					dirty[y] = true
				}
			}
		}
	}
}

// eraseSizedRow blanks the blocks with a cell in row y from column a to
// before b.
func (s *Screen) eraseSizedRow(y, a, b int) {
	for x := max(a, 0); x < min(b, s.cols); x++ {
		if isSized(s.buf.lines[y][x].Rune) {
			s.eraseSized(x, y)
		}
	}
}

// moveSized prepares row y for its cells to move, those from column x on to
// the right by n, or for n < 0 those from x-n on to x. It blanks the blocks
// that would be cut, and all that have more rows than this one.
func (s *Screen) moveSized(y, x, n int) {
	line := s.buf.lines[y]
	if n < 0 {
		s.eraseSizedRow(y, x, x-n)
	} else {
		s.eraseSizedRow(y, s.cols-n, s.cols)
		if x > 0 && x < s.cols && isSized(line[x].Rune) && line[x].Rune%sizedRow > 0 {
			s.eraseSized(x, y)
		}
	}
	for x := max(x, 0); x < s.cols; x++ {
		if isSized(line[x].Rune) && s.sizedKey(line[x].Rune).scale > 1 {
			s.eraseSized(x, y)
		}
	}
}

// splitSized blanks the blocks that go on from row y-1 to row y, which are
// about to move apart, or one of them away.
func (s *Screen) splitSized(y int) {
	if y < 0 || y >= s.rows {
		return
	}
	for x, c := range s.buf.lines[y] {
		if isSized(c.Rune) && c.Rune%sizedIndex >= sizedRow && (y == 0 || s.buf.lines[y-1][x].Rune == c.Rune-sizedRow) {
			s.eraseSized(x, y)
		}
	}
}

// markSized adds a combining mark to the block that the cell at x, y is of.
func (s *Screen) markSized(x, y int, mark rune) {
	old := s.buf.lines[y][x].Rune
	k := *s.sizedKey(old)
	if len(k.text)+utf8.UTFMax > maxSizedText {
		return
	}
	k.text += string(mark)
	to, ok := s.internSized(k)
	if !ok {
		return
	}
	id, col, row := sizedAt(old)
	for j := range int(k.scale) {
		for i := range k.cols() {
			x, y := x-col+i, y-row+j
			if x >= 0 && x < s.cols && y >= 0 && y < s.rows && s.buf.lines[y][x].Rune == sizedRune(id, i, j) {
				s.buf.lines[y][x].Rune = sizedRune(to, i, j)
				s.dirty[y] = true
			}
		}
	}
}

// --- resizing ----------------------------------------------------------------

// plainCells returns text at the normal size, in the style of c.
func (s *Screen) plainCells(text string, c Cell) (out []Cell) {
	for g := range segment.Graphemes(text) {
		w := uw.Cluster(g)
		r, n := decodeText(g)
		for n < len(g) {
			m, k := decodeText(g[n:])
			r = s.combine(r, m)
			n += k
		}
		if w == 0 {
			continue
		}
		out = append(out, Cell{Rune: r, Width: uint8(w), Style: c.Style, Link: c.Link})
		if w == 2 {
			out = append(out, Cell{Style: c.Style, Link: c.Link})
		}
	}
	return out
}

// plainRow returns a row with the text of its blocks at the normal size: in
// the block's first row, and blanks in the others. to says where the cell of
// each column has gone.
func (s *Screen) plainRow(l []Cell) (out []Cell, to []int) {
	to = make([]int, len(l))
	for x := 0; x < len(l); x++ {
		c := l[x]
		to[x] = len(out)
		if !isSized(c.Rune) {
			out = append(out, c)
			continue
		}
		if c.Rune%sizedIndex != 0 {
			if c.Rune%sizedIndex >= sizedRow || x == 0 || l[x-1].Rune != c.Rune-1 {
				out = append(out, blank(c.Style)) // no first cell in this row
			} else {
				to[x] = max(len(out)-1, 0)
			}
			continue
		}
		out = append(out, s.plainCells(s.sizedKey(c.Rune).text, c)...)
	}
	if len(out) == 0 {
		out = append(out, blank(Style{}))
	}
	for i := range out {
		out[i].Wrapped = out[i].Wrapped && i == len(out)-1
	}
	out[len(out)-1].Wrapped = wrappedLine(l)
	return out, to
}

// sizedRows tells how the rows of a screen and its history with blocks in
// them are laid out at another width.
type sizedRows uint8

const (
	rowsWrap  sizedRows = iota // like any other
	rowsKeep                   // in their place, cut or longer
	rowsPlain                  // with the text at the normal size, like any other
)

// planSized returns what to do with the rows that have blocks, n of them in
// all, for the width cols. Rows with a block of several rows can't be
// wrapped. They stay as they are if nothing is cut off, and otherwise the
// text of their blocks becomes normal text, so that none is lost.
func (s *Screen) planSized(n, cols int, row func(int) []Cell) map[int]sizedRows {
	plan := map[int]sizedRows{}
	from, fits := -1, true // the rows that hang together, up to this one
	end := func(i int) {
		if from >= 0 {
			for ; from < i; from++ {
				plan[from] = rowsPlain
				if fits {
					plan[from] = rowsKeep
				}
			}
		}
		from, fits = -1, true
	}
	for i := range n {
		l := row(i)
		tall, below, wide := false, false, false
		for _, c := range l {
			if isSized(c.Rune) {
				k := s.sizedKey(c.Rune)
				tall = tall || k.scale > 1
				below = below || c.Rune%sizedIndex >= sizedRow
				wide = wide || k.cols() > cols
			}
		}
		if !below {
			end(i)
		}
		if !tall {
			end(i)
			if wide {
				plan[i] = rowsPlain
			}
			continue
		}
		if from < 0 {
			from = i
		}
		fits = fits && !cutLoses(l, cols)
	}
	end(n)
	return plan
}

// keepRow lays out a row with tall blocks in its place, cut or longer.
func (w *reflower) keepRow(l []Cell, pts []*Pos) {
	if w.row != nil {
		w.endLine(blank(Style{}))
	}
	fill := blank(Style{})
	if last := l[len(l)-1]; isFill(last) {
		fill = last
	}
	out := w.alloc()
	n := copy(out, l)
	fillCells(out[n:], fill)
	out[n-1].Wrapped, out[w.cols-1].Wrapped = false, false
	for _, p := range pts {
		*p = Pos{w.next, min(p.Col, w.cols-1)}
	}
	w.next++
	w.emit(out)
	w.release(l)
}

// sizedBreak returns how many of the n cells of l from pos on go in a row
// when no block is to be cut at its end. All of them do when the block is as
// long as they are.
func sizedBreak(l []Cell, pos, n int) int {
	if pos+n >= len(l) {
		return n
	}
	k := n
	for k > 0 && isSized(l[pos+k].Rune) && l[pos+k].Rune%sizedRow > 0 && l[pos+k-1].Rune == l[pos+k].Rune-1 {
		k--
	}
	return k
}

// wholeSized reports whether all cells of the block that the cell at x, y is
// of are in lines, but for the rows above those.
func wholeSized(lines [][]Cell, x, y int, k *sizedKey) bool {
	id, col, row := sizedAt(lines[y][x].Rune)
	if y-row+int(k.scale) > len(lines) || x-col < 0 || x-col+k.cols() > len(lines[y]) {
		return false
	}
	for j := max(row-y, 0); j < int(k.scale); j++ {
		for i := range k.cols() {
			if lines[y-row+j][x-col+i].Rune != sizedRune(id, i, j) {
				return false
			}
		}
	}
	return true
}

// cutSized makes normal text of the blocks of b that do not fit on a screen
// of cols by rows cells whose first row is from, and of those with cells
// missing: rows that come back from the history can have been left there
// alone.
func (s *Screen) cutSized(b *buffer, from, cols, rows int) {
	for y, l := range b.lines {
		for x := range l {
			c := l[x]
			if !isSized(c.Rune) {
				continue
			}
			k := s.sizedKey(c.Rune)
			_, col, row := sizedAt(c.Rune)
			top, left := y-row, x-col
			if left+k.cols() <= cols && top >= from && top+int(k.scale) <= from+rows && wholeSized(b.lines, x, y, k) {
				continue
			}
			text := k.text
			eraseSizedIn(b.lines, x, y, s.sizedKey, nil)
			if col == 0 && row == 0 {
				p := s.plainCells(text, c)
				n := 0 // the block's cells, and what is empty after it
				for n < min(len(p), len(l)-x) && isFill(l[x+n]) {
					n++
				}
				if n > 0 && n < len(p) && p[n].Width == 0 {
					n--
				}
				copy(l[x:], p[:n])
			}
		}
	}
}
