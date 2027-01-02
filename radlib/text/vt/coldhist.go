package vt

import (
	"sort"
)

// The part of the history a change of width has not laid out yet.
//
// Laying out every line of a long history for each step of a drag takes
// 20 ms for 10,000 lines and 200 ms for 100,000, though nobody sees more
// than a window of them. So a change of width lays out only the line that
// goes on in the screen. All lines above it become (or stay) cold: their
// rows are kept as they were last written, and relay only counts how many
// rows each line takes at the new width, which needs the lengths of the
// rows and not their text. A row is laid out when something asks for it
// (see cold.line), and all of them once something goes through the whole
// history (see coldShare).
//
// The rows, their numbers and the positions on them are at every moment
// those that laying out everything at each step gives. That is not only
// the text wrapped at the last width: a few lines depend on the widths in
// between, and relay rewrites them as it passes (see restate).

// cold is that part: whole logical lines, all older than those in the
// ring.
type cold struct {
	// src are rows as they were at some earlier width, each wrapped one
	// followed by the next of its line. They can have different widths.
	src []cline
	// marks[i] is where src[i*coldStep] goes.
	marks []coldMark
	cols  int // the width the rows are counted for
	rows  int // rows that src takes at that width
	first int // of these, how many the history's limit has dropped
	freed int // blocks of coldStep in src that hold only dropped rows

	laid int         // how many rows line has laid out, those done again included
	memo [4]coldRows // the last of them
	turn int         // the one to replace next
	enc  history     // encodes them
	w    reflower    // its free lines are used again
}

// coldMark is where a source row's text goes: from column x of a row on
// that has text of the same line before it (x can be cols: the row is
// full), or, with x 0, to a row of its own that starts a line.
type coldMark struct {
	row, x int
	mid    bool
}

// coldRows are the rows from number from on.
type coldRows struct {
	from int
	rows []cline
}

const (
	coldStep  = 64  // source rows between marks
	coldChunk = 64  // rows laid out at a time
	coldFree  = 8   // buffers for rows that are kept
	coldThaw  = 256 // least rows that go back to the ring at a time
	// Once a coldShare-th of the rows have been laid out to be looked at,
	// something goes through all of the history, as a search does, and is
	// likely to do so again: then they are all laid out for good.
	coldShare = 4
)

func (c *cold) len() int {
	if c == nil {
		return 0
	}
	return c.rows - c.first
}

// textLen is how many cells the line has before the blanks it ends in.
func (cl *cline) textLen() int {
	switch {
	case cl.flags&clineASCII != 0:
		return len(cl.data) - int(cl.off)
	case cl.flags&clineLong == 0:
		return int(cl.off)
	}
	n, d := 0, cl.data
	for i := cl.cellsAt(); i < len(d); n++ {
		_, i = cellAt(d, i)
	}
	return n
}

// content is textLen without a spacer or pads at the end: the cells that go on
// when the line is laid out again.
func (cl *cline) content() int {
	if cl.flags&clineSpacer != 0 {
		return cl.textLen() - 1
	}
	return cl.textLen() - cl.pads()
}

// cells returns the line's cells.
func (cl *cline) cells() []Cell {
	l := make([]Cell, cl.n)
	k, tail := cl.decode(l)
	fillTail(l[k:], tail)
	return l
}

// cellsAt is where the cells start in data.
func (cl *cline) cellsAt() int {
	d := cl.data
	_, i := uvarintString(d)
	runs, n := uvarintString(d[i:])
	i += n
	for range 6 * runs {
		for d[i] >= 0x80 {
			i++
		}
		i++
	}
	return i
}

// cellAt returns the width of the cell at d[i] and where the next starts.
func cellAt(d string, i int) (width, next int) {
	switch d[i] {
	case cellHalf:
		return 0, i + 1
	case cellOther:
		width = int(d[i+1] & 0x7f)
		for i += 2; d[i] >= 0x80; i++ {
		}
		return width, i + 1
	}
	return 1, i + 1
}

// flow counts where the line's text goes in rows of cols cells, the way
// reflower.line lays it out, starting at column x of row. It returns the
// row and column after it and, in at, the first cell that goes to row
// target, or -1 when none does or target has text already.
func (cl *cline) flow(row, x, cols, target int) (_, _, at int) {
	k := cl.content()
	if k == 0 {
		return row, x, -1
	}
	if cl.flags&clineWide == 0 {
		at = -1
		if n := (target-row)*cols - x; n >= 0 && n < k {
			at = n
		}
		if x += k; x > cols {
			row += (x - 1) / cols
			x = (x-1)%cols + 1
		}
		return row, x, at
	}
	if x+k <= cols && row != target {
		return row, x + k, -1 // all of it fits
	}
	at = -1
	d, i := cl.data, cl.cellsAt()
	for n := 0; n < k; {
		width, next := cellAt(d, i)
		cells := 1
		if width == 2 && next < len(d) {
			if w, after := cellAt(d, next); w == 0 {
				cells, next = 2, after
			}
		} else if width == 1 {
			if n, after := sizedRun(d, i); n > 1 {
				cells, next = n, after
			}
		}
		if x+cells > cols {
			row, x = row+1, 0
		}
		if x == 0 && row == target {
			at = n
		}
		x += cells
		n += cells
		i = next
	}
	return row, x, at
}

// mark returns the last source row with a mark from which row r can be
// laid out whole.
func (c *cold) mark(r int) (int, coldMark) {
	i := sort.Search(len(c.marks), func(i int) bool {
		m := &c.marks[i]
		return m.row > r || m.row == r && m.mid
	}) - 1
	return i * coldStep, c.marks[i]
}

// step returns the mark for the source row after src[i], when m is that
// for src[i].
func (c *cold) step(i int, m coldMark) coldMark {
	row, x, _ := c.src[i].flow(m.row, m.x, c.cols, -1)
	if c.src[i].flags&clineWrapped == 0 {
		return coldMark{row: row + 1}
	}
	return coldMark{row, x, true}
}

// each lays out rows from to to and calls f with each. The row is only
// valid during the call.
func (c *cold) each(from, to int, f func([]Cell)) {
	if from >= to {
		return
	}
	i, m := c.mark(from)
	for {
		next := c.step(i, m)
		if next.row > from || next.row == from && next.mid {
			break // src[i] has the start of from
		}
		i, m = i+1, next
	}
	w := &c.w
	w.cols, w.row, w.x, w.next = c.cols, nil, 0, int64(m.row)
	if m.mid {
		w.newRow() // its start is not there, and nobody asks for it
		w.x = m.x
	}
	row := m.row
	for ; row < to; i++ {
		cl := &c.src[i]
		l := w.cells(int(cl.n))
		k, tail := cl.decode(l)
		fillTail(l[k:], tail)
		w.line(l, cl.flags&clineWrapped != 0, k, nil)
		for _, l := range w.scr {
			if row >= from && row < to {
				f(l)
			}
			row++
			w.release(l)
		}
		w.scr = w.scr[:0]
	}
	w.row = nil
	// Every source row brought a buffer along. A few are enough for the
	// next time.
	if len(w.free) > coldFree {
		clear(w.free[coldFree:])
		w.free = w.free[:coldFree]
	}
}

// cells is alloc for a line of n cells.
func (w *reflower) cells(n int) []Cell {
	if k := len(w.free); k > 0 && cap(w.free[k-1]) >= n {
		l := w.free[k-1]
		w.free = w.free[:k-1]
		return l[:n]
	}
	return make([]Cell, n, max(n, w.cols))
}

// line returns row i, 0 being the oldest there is. It is valid until
// another row is asked for.
func (c *cold) line(i int) *cline {
	r := c.first + i
	from := r &^ (coldChunk - 1)
	for j := range c.memo {
		if m := &c.memo[j]; m.from == from && r-from < len(m.rows) {
			return &m.rows[r-from]
		}
	}
	m := &c.memo[c.turn]
	c.turn = (c.turn + 1) % len(c.memo)
	m.from, m.rows = from, m.rows[:0]
	start := max(from, c.first)
	for range start - from {
		m.rows = append(m.rows, cline{}) // dropped, so not asked for
	}
	c.each(start, min(from+coldChunk, c.rows), func(l []Cell) {
		m.rows = append(m.rows, c.enc.encode(l))
	})
	c.laid += len(m.rows)
	return &m.rows[r-from]
}

// drop takes the k oldest rows out.
func (c *cold) drop(k int) {
	c.first += k
	for c.freed+1 < len(c.marks) {
		if m := &c.marks[c.freed+1]; m.row > c.first || m.row == c.first && m.mid {
			break
		}
		clear(c.src[c.freed*coldStep : (c.freed+1)*coldStep])
		c.freed++
	}
}

// live returns the source rows from the oldest row there is on. When that
// row starts within a source row, so does the first one returned.
func (c *cold) live() []cline {
	i, m := c.mark(c.first)
	for m.row != c.first || m.mid {
		if _, _, at := c.src[i].flow(m.row, m.x, c.cols, c.first); at >= 0 {
			if at > 0 {
				cl := c.src[i]
				l := make([]Cell, cl.n)
				k, tail := cl.decode(l)
				fillTail(l[k:], tail)
				c.src[i] = c.enc.encodeCells(l[at:], k-at, tail)
			}
			break
		}
		i, m = i+1, c.step(i, m)
	}
	return c.src[i:]
}

// relay changes the width of the history to cols, which is 2 or more, by
// making all of it cold. Its last row must be the end of a line. pts are
// positions on it, in order; they are moved with their text. With share,
// what h's rows were in stays as it is, for a copy of h. sized is the screen
// when there can be sized text, and otherwise nil.
func (h *history) relay(cols int, pts []*Pos, share bool, sized *Screen) {
	c := &cold{cols: cols}
	first, ring := h.total-int64(h.n), h.ringLen()
	laid, was := 0, 0 // src[:laid] are rows of a cold part counted at was
	if old := h.cold; old != nil {
		if share {
			o := cold{src: append(make([]cline, 0, len(old.src)+ring), old.src...),
				marks: old.marks, cols: old.cols, rows: old.rows, first: old.first}
			old = &o
		}
		c.src = old.live()
		laid, was = len(c.src), old.cols
		if !share {
			c.marks, c.enc = old.marks[:0], old.enc
		}
	}
	if share {
		h.slab = nil // both would write on in it
	}
	if laid == 0 && h.start == 0 && !share {
		c.src = h.lines[:ring]
	} else {
		k := min(ring, len(h.lines)-h.start)
		c.src = append(c.src, h.lines[h.start:h.start+k]...)
		c.src = append(c.src, h.lines[:ring-k]...)
	}
	h.lines, h.start, h.cache = nil, 0, nil

	// Lines that may have to be written again: see changed.
	const odd = clineStray | clineBlankEnd | clineTail
	src, to, row := c.src, 0, 0
	old := first // the number the next line's first row had
	put := func(cl cline, m coldMark) {
		if to%coldStep == 0 {
			c.marks = append(c.marks, m)
		}
		src[to] = cl
		to++
	}
	var plan map[int]sizedRows
	if sized != nil {
		plan = sized.planSized(0, len(src), cols, func(i int) []Cell {
			if !src[i].sized() {
				return nil
			}
			if i < laid && src[i].flags&clineWrapped == 0 {
				k := oldLine{line: src[i : i+1]}
				if k.count(was); k.rows == 1 {
					return k.cells()[0]
				}
			}
			return src[i].cells()
		})
	}
	for i := 0; i < len(src); {
		if cl := &src[i]; len(pts) == 0 && cl.flags&(clineWrapped|odd) == 0 && plan[i] == rowsWrap {
			// Nearly every line: one row, and nobody asks where it was.
			m := coldMark{row: row}
			if cl.flags&clineWide == 0 {
				if k := cl.textLen(); k > cols {
					row += (k - 1) / cols
				}
			} else {
				row, _, _ = cl.flow(row, 0, cols, -1)
			}
			row++
			if to == i && to%coldStep != 0 {
				to++
			} else {
				put(*cl, m)
			}
			i++
			continue
		}
		end, flags := i+1, src[i].flags
		for end < len(src) && src[end-1].flags&clineWrapped != 0 {
			flags |= src[end].flags
			end++
		}
		line := src[i:end]
		k := oldLine{line: line, rows: len(line), first: old}
		planned := false
		for j := i; j < end && len(plan) > 0; j++ {
			planned = planned || plan[j] != rowsWrap
		}
		switch {
		case i >= laid:
			k.cols = int(line[0].n)
		case len(pts) > 0 || flags&odd != 0 || planned:
			k.count(was)
		}
		n := 0
		for n < len(pts) && pts[n].Line < old+int64(k.rows) {
			n++
		}
		if planned {
			for _, l := range k.unwrapSized(sized, &c.enc, plan, i, cols, pts[:n]) {
				p := 0
				for p < n && pts[p].Line < l.first+int64(l.rows) {
					p++
				}
				l.move(pts[:p], first+int64(row), cols, true)
				pts, n = pts[p:], n-p
				m := coldMark{row: row}
				for _, cl := range l.line {
					put(cl, m)
					m.row, m.x, _ = cl.flow(m.row, m.x, cols, -1)
					m.mid = true
				}
				row = m.row + 1
			}
			pts = pts[n:]
			old += int64(k.rows)
			i = end
			continue
		}
		changed := k.laid && k.changed()
		if n > 0 {
			k.move(pts[:n], first+int64(row), cols, changed)
			pts = pts[n:]
		}
		old += int64(k.rows)
		if changed {
			line = c.enc.restate(k.cells(), len(line))
		}
		m := coldMark{row: row}
		for _, cl := range line {
			put(cl, m)
			m.row, m.x, _ = cl.flow(m.row, m.x, cols, -1)
			m.mid = true
		}
		row = m.row + 1
		i = end
	}
	clear(src[to:])
	c.src, c.rows = src[:to], row
	h.total = first + int64(row)
	h.n = min(row, h.limit)
	h.cold = nil
	if h.n > 0 {
		c.drop(row - h.n)
		h.cold = c
	}
}

// oldLine is a logical line in the rows it had before relay.
type oldLine struct {
	line  []cline
	first int64 // the number of its first row
	rows  int
	cols  int  // their width
	x     int  // cells of text in the last row, when laid
	laid  bool // the rows are not those of line: they are counted
}

func (k *oldLine) count(cols int) {
	row, x := 0, 0
	for i := range k.line {
		row, x, _ = k.line[i].flow(row, x, cols, -1)
	}
	k.rows, k.cols, k.x, k.laid = row+1, cols, x, true
}

// unwrapSized returns the logical lines that this one becomes when its rows
// with blocks are laid out as plan says, which counts them from number at:
// those that stay in their place are lines of their own. pts are positions
// on it.
func (k *oldLine) unwrapSized(s *Screen, enc *history, plan map[int]sizedRows, at, cols int, pts []*Pos) []oldLine {
	rows := k.cells()
	if len(rows) != len(k.line) { // not laid out one to one: it has no such rows
		rows = rows[:0]
		for i := range k.line {
			rows = append(rows, k.line[i].cells())
		}
	}
	var lines []oldLine
	from := 0
	add := func(lines []oldLine, end int) []oldLine {
		l := oldLine{line: k.line[from : end+1], rows: end + 1 - from, first: k.first + int64(from)}
		from = end + 1
		return append(lines, l)
	}
	for i, l := range rows {
		how := plan[at+i]
		if how == rowsPlain {
			p, to := s.plainRow(l)
			for _, pt := range pts {
				if pt.Line == k.first+int64(i) {
					pt.Col = plainCol(pt.Col, to, len(p))
				}
			}
			l = p
		}
		if how == rowsKeep && lineSize(l) != LineNormal {
			if out, ok := resizeWide(l, cols); ok {
				l = out
			}
		}
		ends := i == len(rows)-1 || how == rowsKeep || plan[at+i+1] == rowsKeep
		if ends && wrappedLine(l) {
			if l = l[:textEnd(l)]; len(l) > 0 {
				l[len(l)-1].Wrapped = false
			}
			for _, pt := range pts {
				if how != rowsKeep && pt.Line == k.first+int64(i) {
					pt.Col = min(pt.Col, len(l))
				}
			}
			if how != rowsKeep || len(l) < cols {
				l = append(l, blank(Style{})) // what the rest of the row is filled with
			}
			if how != rowsKeep { // blanks at the end are text
				k.line[i] = enc.encodeCells(l, len(l)-1, 0)
				lines = add(lines, i)
				continue
			}
		}
		if how == rowsKeep && len(l) > cols {
			l = l[:cols]              // there are only blanks after that
			l[cols-1].Wrapped = false // a wrapped row's end that has moved there
		}
		k.line[i] = enc.encode(l)
		if ends {
			lines = add(lines, i)
		}
	}
	return lines
}

// changed reports whether the line, laid out again from the rows it had,
// is another than laid out from line: whether having had that width has
// left something. Three things do. When the text fills its last row, the
// colour of the blanks after it is gone. Blanks that end the text of the
// last row are not text when what fills the row after them is the same
// blank, or when they reach the edge. And a cell in the middle of a row
// that was the end of a wrapped one or a spacer (deleting characters moves
// it there) is taken for that where it gets to the edge.
func (k *oldLine) changed() bool {
	blank := -1
	for i := range k.line {
		cl := &k.line[i]
		if cl.flags&clineStray != 0 {
			return true
		}
		if cl.content() > 0 {
			blank = -1
			if cl.flags&clineBlankEnd != 0 {
				blank = i
			}
		}
	}
	last := &k.line[len(k.line)-1]
	if k.x == k.cols {
		return blank >= 0 || last.flags&clineTail != 0
	}
	if blank < 0 {
		return false
	}
	tail, _ := uvarintString(last.data)
	return k.line[blank].endColour() == Color(tail)
}

// endColour is the background of the last cell of text.
func (cl *cline) endColour() Color {
	if cl.flags&clineSpacer != 0 { // which can have another style
		l := make([]Cell, cl.n)
		cl.decode(l)
		return l[cl.content()-1].Style.BG
	}
	d := cl.data
	uv := func() uint64 {
		v, n := uvarintString(d)
		d = d[n:]
		return v
	}
	uv() // tail
	var bg Color
	for range uv() {
		uv() // n
		uv() // link
		uv() // FG
		bg = Color(uv())
		uv() // Attr
		uv() // UL
	}
	return bg
}

// cells returns the rows the line had.
func (k *oldLine) cells() [][]Cell {
	w := reflower{cols: k.cols}
	var rows [][]Cell
	for i := range k.line {
		cl := &k.line[i]
		l := make([]Cell, cl.n)
		n, tail := cl.decode(l)
		fillTail(l[n:], tail)
		if k.laid {
			w.line(l, i < len(k.line)-1, n, nil)
		} else {
			rows = append(rows, l)
		}
	}
	if k.laid {
		return w.scr
	}
	return rows
}

// move changes positions on the line to where their text is when it is
// laid out at cols, its first row being number to. changed is k.changed.
func (k *oldLine) move(pts []*Pos, to int64, cols int, changed bool) {
	simple, starts, text := !changed, true, 0
	for i := range k.line {
		simple = simple && k.line[i].flags&(clineWide|clineSpacer) == 0
		text += k.line[i].content()
	}
	for _, p := range pts {
		starts = starts && p.Line == k.first && p.Col == 0
		simple = simple && p.Col >= 0
	}
	switch {
	case starts: // as prompt marks are
		for _, p := range pts {
			p.Line = to
		}
		return
	case !simple:
		w := reflower{cols: cols, next: to}
		rows := k.cells()
		for i, l := range rows {
			n := 0
			for n < len(pts) && pts[n].Line == k.first+int64(i) {
				n++
			}
			w.line(l, i < len(rows)-1, 0, pts[:n])
			pts = pts[n:]
		}
		return
	}
	// Every row but the last is full, so where text is and goes is
	// counting. The rules are those at the end of reflower.line.
	last, x := 0, text
	if text > cols {
		last, x = (text-1)/cols, (text-1)%cols+1
	}
	for _, p := range pts {
		row := int(p.Line - k.first)
		at, past := row*k.cols+p.Col, 0
		if row < k.rows-1 {
			at = row*k.cols + min(p.Col, k.cols)
		} else if at >= text {
			past = min(at-text, cols)
		}
		if at < text {
			*p = Pos{to + int64(at/cols), at % cols}
		} else {
			*p = Pos{to + int64(last), min(x+past, cols)}
		}
	}
}

// restate returns the text that laying out rows again starts from, which
// is what reflower.line takes from each, in at most most rows of widths of
// their own.
func (h *history) restate(rows [][]Cell, most int) []cline {
	var text []Cell
	fill := blank(Style{})
	for i, l := range rows {
		n := len(l)
		if i < len(rows)-1 {
			n = textEnd(l)
		} else if isFill(l[n-1]) {
			fill = l[n-1]
			for n > 0 && l[n-1] == fill {
				n--
			}
		}
		text = append(text, l[:n]...)
		if n == len(l) {
			text[len(text)-1].Wrapped = false
		}
	}
	// One long row would be decoded whole for each look at a part of it.
	size := max((len(text)+most-1)/most, restateCells)
	var out []cline
	for len(text) > size {
		// The last cell of a wrapped row is marked so and loses that mark
		// again. That must not touch one that has it already, make a blank
		// without a character a spacer, or part a wide character.
		n := size
		for n < len(text) && (text[n-1].Wrapped || text[n-1].Rune == 0 && text[n-1].Width == 1 || text[n].Width == 0 ||
			isSized(text[n].Rune) && text[n].Rune%sizedRow > 0) {
			n++
		}
		if n == len(text) {
			break
		}
		text[n-1].Wrapped = true
		out = append(out, h.encodeCells(text[:n], n, 0))
		text = text[n:]
	}
	return append(out, h.encodeCells(append(text, fill), len(text), fill.Style.BG))
}

// restateCells is how many cells restate puts in a row at least.
const restateCells = 256

// settle lays out all of the history.
func (h *history) settle() {
	if h.cold != nil {
		h.slab = nil // h can be a copy, and the other writes on in it too
		h.thaw(h.cold.len())
	}
}

// thaw lays out the last lines that are cold, n rows or more, and puts
// them in the ring before those that are there.
func (h *history) thaw(n int) {
	c := h.cold
	from, at := c.first, 0
	if n < c.len() {
		// Whole lines, from the one that row is in.
		i, m := c.mark(c.rows - n)
		for m.row <= c.rows-n {
			if !m.mid {
				from, at = m.row, i
			}
			i, m = i+1, c.step(i, m)
		}
		if at == 0 { // it starts before the mark
			for at = i - 1; at > 0 && c.src[at-1].flags&clineWrapped != 0; at-- {
			}
			from = c.first
			if at > c.freed*coldStep {
				i, m = at/coldStep*coldStep, c.marks[at/coldStep]
				for ; i < at; i++ {
					m = c.step(i, m)
				}
				from = m.row
			}
		}
	}
	ring := h.ringLen()
	k := c.rows - max(from, c.first)
	nl := make([]cline, k, min(max(k+ring, historyChunk), h.limit))
	i := 0
	c.each(c.rows-k, c.rows, func(l []Cell) {
		nl[i] = h.encode(l)
		i++
	})
	for i := range ring {
		nl = append(nl, *h.ringLine(i))
	}
	h.lines, h.start = nl[:cap(nl)], 0
	if from <= c.first {
		h.cold = nil
		return
	}
	c.rows = from
	clear(c.src[at:])
	c.src = c.src[:at]
	c.marks = c.marks[:(at+coldStep-1)/coldStep]
}
