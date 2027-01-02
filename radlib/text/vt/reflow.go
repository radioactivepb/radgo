package vt

import (
	"slices"
	"sort"
)

// Reflow: when the width changes, the primary screen and its history are
// wrapped again to the new width. Rows that were soft-wrapped (the Wrapped
// flag on their last cell) are joined into the logical line they came from
// and that line is laid out afresh, so narrowing no longer cuts long lines
// and widening joins them again. The alternate screen is not reflowed: the
// programs that use it redraw when told of the new size.
//
// The choices made here, which follow kitty, foot and ghostty where those
// agree:
//
//   - Trailing blanks. Where a logical line ends, the run of identical
//     plain blanks that reaches the right edge is not text: it is what
//     erasing left behind. It is dropped, and the last row of the line is
//     filled to the new right edge with the same blank. So a line erased
//     with a coloured background (a prompt bar, a diff line ending in
//     CSI K) stays one full-width bar at any width instead of wrapping.
//     Blanks with any other attribute (underline, reverse, a link) are
//     text and wrap like text.
//
//   - Wide characters are never split. One that does not fit at the end of
//     a row moves to the next, and the cell left over holds a spacer (see
//     spacer), as when it is printed. Spacers are dropped when lines are
//     joined, which is why narrowing and widening again gives back the
//     same text. Only a grid one column wide can't hold a wide character:
//     there it becomes a blank.
//
//   - The cursor stays on the same character. The cells before the cursor
//     on its line count as text even when blank (the space after a prompt,
//     spaces typed at it). When the text before the cursor exactly fills a
//     row, the cursor waits at the right edge to wrap, as after printing.
//
//   - Where the screen starts. While there are blank rows below the text,
//     the row holding what was the first cell of the screen stays the top
//     row, so widening does not pull history back (other than the rest of
//     a line that was wrapped across the top) and leaves blank rows at the
//     bottom. When the text reached the bottom row, it stays at the bottom
//     instead: lines come back from history to fill the top, so narrowing
//     and widening again gives back the same screen (not under a console
//     that repaints, see SetRepaintsOnResize: it keeps the top row, and
//     the rows are left blank). When narrowing leaves
//     more rows than fit, the top ones go into history until the last row
//     with text is on screen, but never so far that the cursor's row would
//     leave it: rows below the screen are lost then, as rows below the
//     cursor are when the height shrinks. Only what is left of the cursor's
//     own line and any marked input below it are kept: see cutLine.
//
//   - The prompt. A front end that can give the shell its new size
//     first uses ResizeAtRedraw, which resizes when the shell has gone
//     back over its prompt and nothing of it is left to rewrap. What
//     follows is for a Resize under a prompt the shell has yet to draw
//     again. While the shell is at its prompt (SetShellEditing, and
//     no OSC 133 C without its D), the rows it will draw again when told
//     of the new size are not rewrapped: each keeps its place and is cut
//     or padded to the new width. A shell redraws by going back up as
//     many rows as it counts between the cursor and where it started
//     drawing, at the width it last knew. Rewrapping those rows under it
//     would leave the top of the old copy above the new one (or, widening,
//     let the shell erase rows of output above it), a copy for every step
//     of a drag. What a row loses to narrowing is what the shell writes
//     again. Which rows those are (see promptDraw): from where the prompt
//     started to the last text, when that is known, so that a prompt of
//     several lines is kept whole; otherwise, and for a shell that only
//     redraws the last line of its prompt (bash), the cursor's logical
//     line when it is the last text. They are kept as the shell counts
//     them: if it drew them while the grid had another width than the pty
//     (the pty is told late, see PtySized), they are first laid out as
//     that width would have wrapped them.
//
//   - Tall lines. When the line being edited (that logical line, or bash's
//     from where it started to draw) starts in the history, the window has
//     no room for all of it, and the shell goes up from the cursor by more
//     rows than there are, or than are its own once the line takes fewer.
//     So nothing of the line is kept in place: it is laid out anew from its
//     start, which becomes the top row of the screen, and what is above
//     that stays in the history, out of the shell's reach. When a line
//     break that may not be the shell's has come since the prompt started
//     (promptDraw.moved), the same goes for the prompt's first row, if it is
//     no guess (promptDraw.guessed and drawn) and still where the shell draws
//     (promptDraw.lower), the line isn't known to be bash's, and all from
//     there on has room in the new window. Shells send such
//     breaks themselves. In a window too short for its line zsh draws a part
//     of it only, with one before that. One is between the rows of a prompt.
//     fish goes down to the cursor's row with them. The shell doesn't always
//     hear of the new size. So a later one starts from the rows at the width
//     the shell wrote them at again (editRows.cols), as for a line kept in
//     place (editStash).
//
//   - Line numbers. The oldest line in history keeps its number and the
//     lines after it are numbered from there, so the number of the first
//     screen row (history.total) moves by as many rows as the history
//     grew or shrank. Everything inside the Screen that holds a line
//     number is moved to the same text: prompt marks, image placements
//     (which stay with the cell they were put at) and the saved cursor.
//     Callers that hold a Pos pass it to Resize.
type reflower struct {
	cols    int
	same    bool   // that is the width the rows have
	row     []Cell // the row being filled, nil between logical lines
	x       int    // cells of row filled
	num     int64  // row's line number
	next    int64  // number of the next row to start
	hist    *history
	toHist  bool     // finished rows go to hist, otherwise to scr
	scr     [][]Cell // rows of the new screen (and what does not fit on it)
	free    [][]Cell // lines to reuse
	segs    []reflowSeg
	pending []*Pos // positions waiting for the next cell laid out
	saved   *Pos   // saved primary cursor, which can be beyond the right edge
}

// reflowSeg says where n cells of the old line, from column src, went.
type reflowSeg struct {
	src, n int
	num    int64
	x      int
}

// spacer is the cell left in the last column when a wide character did not
// fit there and went to the next row. It is drawn as a blank and is not
// part of the text.
func spacer(s Style) Cell { return Cell{Width: 1, Wrapped: true, Style: Style{BG: s.BG}} }

func isSpacer(c Cell) bool { return c.Rune == 0 && c.Width == 1 && c.Wrapped }

// isFill reports whether c is a blank as erasing leaves it: a space with
// nothing but a background colour.
func isFill(c Cell) bool { return c == Cell{Rune: ' ', Width: 1, Style: Style{BG: c.Style.BG}} }

func fillCells(l []Cell, c Cell) {
	if len(l) == 0 {
		return
	}
	l[0] = c
	for n := 1; n < len(l); n *= 2 {
		copy(l[n:], l[:n])
	}
}

func (w *reflower) alloc() []Cell {
	if n := len(w.free); n > 0 {
		l := w.free[n-1]
		w.free = w.free[:n-1]
		return l[:w.cols]
	}
	return make([]Cell, w.cols)
}

func (w *reflower) release(l []Cell) {
	if cap(l) >= w.cols {
		w.free = append(w.free, l)
	}
}

func (w *reflower) newRow() {
	w.row, w.x = w.alloc(), 0
	w.num = w.next
	w.next++
}

func (w *reflower) emit(l []Cell) {
	if !w.toHist {
		w.scr = append(w.scr, l)
	} else if old := w.hist.push(l); old != nil {
		w.release(old)
	}
}

// Only the saved cursor can keep its distance past the last cell.
// Its position is private and is clamped before it can be restored.
func (w *reflower) limitCol(p *Pos, x int) int {
	if p == w.saved {
		return x
	}
	return min(x, w.cols)
}

// line lays out one old row. wrapped says that its text goes on in the
// next row. The first need cells are text whatever they hold. pts are the
// positions on this row; they are changed to where they are now, with Col
// equal to cols for one just past a full row.
func (w *reflower) line(l []Cell, wrapped bool, need int, pts []*Pos) {
	if lineSize(l) != LineNormal {
		if w.wide(l, pts) {
			return
		}
		l, wrapped = plainLine(l), false
	}
	L, cols := len(l), w.cols
	fill := blank(Style{})
	end := L
	if wrapped {
		end = textEnd(l)
		if w.same && l[L-1].Rune == sizedPad && (w.row == nil || w.x == cols) {
			end = L // the row stays as it is
		}
	} else {
		if isFill(l[L-1]) {
			fill = l[L-1]
		}
		if w.row == nil && need <= cols {
			// The usual case, a line of its own that fits: no cell moves.
			if out, ok := w.fits(l, fill); ok {
				for _, p := range pts {
					*p = Pos{w.next, w.limitCol(p, p.Col)}
				}
				w.next++
				w.emit(out)
				return
			}
		}
		for end > need && l[end-1] == fill {
			end--
		}
		if end > 0 && end < L && l[end].Width == 0 && l[end-1].Width == 2 {
			end++ // need fell inside a wide character
		}
	}
	w.segs = w.segs[:0]
	for pos := 0; pos < end; {
		if w.row == nil {
			w.newRow()
		} else if w.x == cols {
			w.row[cols-1].Wrapped = true
			w.emit(w.row)
			w.newRow()
		}
		n := min(cols-w.x, end-pos)
		if pos+n < L && l[pos+n].Width == 0 && l[pos+n-1].Width == 2 {
			// The row would end between the halves of a wide character.
			switch {
			case n > 1:
				n--
			case w.x > 0:
				w.row[w.x] = spacer(l[pos].Style)
				w.emit(w.row)
				w.newRow()
				continue
			default: // one column: no room for it at all
				w.row[0] = blank(l[pos].Style)
				w.place(pos, 2)
				w.x, pos = 1, pos+2
				continue
			}
		}
		if k := sizedBreak(l, pos, n); k < n {
			if k == 0 && w.x > 0 {
				padSized(w.row[w.x:], l[pos].Style)
				w.row[cols-1].Wrapped = true
				w.emit(w.row)
				w.newRow()
				continue
			}
			if k > 0 {
				n = k
			}
		}
		copy(w.row[w.x:], l[pos:pos+n])
		if pos+n == L {
			w.row[w.x+n-1].Wrapped = false // it is set again if this row wraps
		}
		w.place(pos, n)
		w.x += n
		pos += n
	}
	for _, p := range pts {
		c, found := p.Col, false
		for _, sg := range w.segs {
			if c >= sg.src && c < sg.src+sg.n {
				*p = Pos{sg.num, min(sg.x+c-sg.src, cols-1)}
				found = true
				break
			}
		}
		if !found {
			// Past the text: on a spacer, where the next character
			// lands, or that far after the end of the line.
			p.Col = 0
			if !wrapped {
				p.Col = w.limitCol(p, max(c-end, 0))
			}
			w.pending = append(w.pending, p)
		}
	}
	if !wrapped {
		w.endLine(fill)
	}
	w.release(l)
}

// wide lays out a line of double width, which is never joined with others. It
// reports whether the line's text has room; if not, it has done nothing but
// end the line before.
func (w *reflower) wide(l []Cell, pts []*Pos) bool {
	if w.row != nil {
		w.endLine(blank(Style{}))
	}
	out, ok := resizeWide(l, w.cols)
	if !ok {
		return false
	}
	for _, p := range pts {
		// (Just past the text that fills it is where a cursor waits to wrap.)
		*p = Pos{w.next, min(p.Col, w.cols/2)}
	}
	w.next++
	w.emit(out)
	w.release(l)
	return true
}

// editStash is the line being edited as the shell last wrote it, kept
// while resizes cut it down so that it can come back whole: the shell
// isn't always told of a size it never settled on (see SetShellEditing),
// and then doesn't redraw.
type editStash struct {
	writes uint64   // Screen.writes when it was taken
	rows   [][]Cell // the rows, at the width they were written at
	cy, cx int      // the cursor, in rows; cx = len(row) past a full row
	at     int64    // the line the first of them is on now
}

// spills reports whether keep adds a row for the cursor, which waits at the
// right edge of its own to wrap. The shell counts it as on the next row.
func (st *editStash) spills() bool {
	l := st.rows[st.cy]
	return st.cx >= len(l) && !(st.cy < len(st.rows)-1 && wrappedLine(l))
}

// row returns the one of the rows that line n is now, or nil if it is none
// of them.
func (st *editStash) row(n int64) []Cell {
	i := n - st.at
	if i > int64(st.cy) && st.spills() {
		if i--; i == int64(st.cy) {
			return nil // the row that keep has added
		}
	}
	if i < 0 || i >= int64(len(st.rows)) {
		return nil
	}
	return st.rows[i]
}

// forgetCutFrom is for when the shell erases line n and all below it to draw
// there again: what a Resize cut on those rows is gone, and the new drawing,
// often the same text wrapped another way, is not to be made whole from it.
// The rows above stay.
func (s *Screen) forgetCutFrom(n int64) {
	st := s.editStash
	if st == nil {
		return
	}
	k := n - st.at
	if k > int64(st.cy)+1 && st.spills() {
		k-- // keep has added a row below the cursor's
	}
	switch {
	case k >= int64(len(st.rows)):
	case k <= 0:
		s.editStash = nil
	default:
		above := *st
		above.rows, above.writes = st.rows[:k], 0 // the cursor's place is no longer in them
		if above.cy >= int(k) {
			above.cy, above.cx = int(k)-1, 0
		}
		s.editStash = &above
	}
}

// uncut returns a copy of line n as the shell wrote it, when l, what is
// there now, is what is left of it after a Resize cut it. Otherwise it
// returns nil.
func (st *editStash) uncut(n int64, l []Cell) []Cell {
	if o := st.row(n); len(o) > len(l) && cutOf(l, o) {
		return append([]Cell(nil), o...)
	}
	return nil
}

// asWritten is uncut for a layout: with nothing written since st was taken
// (writes is Screen.writes), its rows are as the shell wrote them whatever
// a Resize has made of them.
func (st *editStash) asWritten(n int64, l []Cell, writes uint64) []Cell {
	if o := st.row(n); o != nil && st.writes == writes {
		row := append([]Cell(nil), o...)
		// keep added a row for a cursor past the right edge. If the
		// full row scrolled into history, keep its join to that extra
		// row when restoring the cells the shell wrote.
		if n == st.at+int64(st.cy) && st.spills() && wrappedLine(l) {
			row[len(row)-1].Wrapped = true
		}
		return row
	}
	return st.uncut(n, l)
}

// keep lays out the line being edited, rows as the shell wrote them, one
// new row for each, cut or padded to the new width: see the line being
// edited, above. pts are the positions on it; cur, one of them, is the
// cursor, which goes to (cy, cx) of rows.
func (w *reflower) keep(rows [][]Cell, cy, cx int, from int64, pts []*Pos, cur *Pos) {
	if w.row != nil {
		w.endLine(blank(Style{}))
	}
	cols := w.cols
	first := w.next
	for k, l := range rows {
		if lineSize(l) != LineNormal {
			if out, ok := resizeWide(l, cols); ok {
				l = out
			} else {
				l = plainLine(l)
			}
		}
		L, wrapped := len(l), k < len(rows)-1 && wrappedLine(l) && lineSize(rows[k+1]) == LineNormal
		out := w.alloc()
		fill := blank(Style{})
		if L > 0 && !wrapped && isFill(l[L-1]) {
			fill = l[L-1]
		}
		n := copy(out, l)
		if n > 0 {
			out[n-1].Wrapped = false
		}
		fillCells(out[n:], fill)
		if L > cols && out[cols-1].Width == 2 {
			out[cols-1] = blank(out[cols-1].Style) // half of it would be cut off
		}
		// A cursor waiting at the right edge to wrap: the shell counts it
		// as on the next row, so it goes there, to a row of its own.
		spill := !wrapped && k == cy && cx >= L
		out[cols-1].Wrapped = wrapped || spill
		w.next++
		w.emit(out)
		if spill {
			next := w.alloc()
			fillCells(next, blank(Style{}))
			w.next++
			w.emit(next)
		}
	}
	for _, p := range pts {
		if p == cur {
			continue
		}
		*p = Pos{min(first+p.Line-from, w.next-1), min(p.Col, cols-1)}
	}
	*cur = Pos{first + int64(cy), min(cx, cols)}
	if cx >= len(rows[cy]) && cy == len(rows)-1 {
		*cur = Pos{first + int64(cy) + 1, 0}
	}
}

// rewrap lays rows out again at cols, as the same text printed on a grid
// that wide would have wrapped. The cursor is at (cy, cx) of rows and the
// result, cx being the row's length when it is past a full row. The first
// row is line from, and pts are the positions on the rows, in order.
func rewrap(rows [][]Cell, cy, cx, cols int, from int64, pts []*Pos) ([][]Cell, int, int) {
	w := reflower{cols: cols, next: from}
	cur := Pos{from + int64(cy), cx}
	for i, l := range rows {
		var on []*Pos
		for len(pts) > 0 && pts[0].Line <= from+int64(i) {
			on, pts = append(on, pts[0]), pts[1:]
		}
		need := 0
		if i == cy {
			on, need = append(on, &cur), min(cx, len(l))
		}
		w.line(l, wrappedLine(l) && i < len(rows)-1, need, on)
	}
	return w.scr, clamp(int(cur.Line-from), 0, len(w.scr)-1), cur.Col
}

// place notes that n old cells from column pos are going to the row being
// filled.
func (w *reflower) place(pos, n int) {
	for _, p := range w.pending {
		*p = Pos{w.num, w.x}
	}
	w.pending = w.pending[:0]
	w.segs = append(w.segs, reflowSeg{pos, n, w.num, w.x})
}

// endLine ends the logical line, filling the rest of its last row.
func (w *reflower) endLine(fill Cell) {
	if w.row == nil {
		w.newRow()
	}
	for _, p := range w.pending {
		*p = Pos{w.num, w.limitCol(p, w.x+p.Col)}
	}
	w.pending = w.pending[:0]
	fillCells(w.row[w.x:], fill)
	// A cell that was once the wrapped end of a row can end up anywhere
	// (deleting characters moves it); only this one would be believed.
	w.row[w.cols-1].Wrapped = false
	w.emit(w.row)
	w.row = nil
}

// fits returns l at the new width if that takes no rewrapping: l is a
// whole logical line and what is cut off, if anything, is fill.
func (w *reflower) fits(l []Cell, fill Cell) ([]Cell, bool) {
	L, cols := len(l), w.cols
	if cols <= L {
		for _, c := range l[cols:] {
			if c != fill {
				return nil, false
			}
		}
		l = l[:cols]
		l[cols-1].Wrapped = false
		return l, true
	}
	if cap(l) >= cols {
		l = l[:cols]
	} else {
		nl := w.alloc()
		copy(nl, l)
		l = nl
	}
	l[L-1].Wrapped = false
	fillCells(l[L:], fill)
	return l, true
}

// rowsFit reports whether lines a to z take at most rows rows at cols
// columns. It looks no further than that, however many lines there are: a
// job can have printed thousands of them since the prompt. Lines that are
// gone from the history already don't fit. cur is the cursor, and cut has
// the text of rows that a Resize cut, or is nil.
func (s *Screen) rowsFit(a, z int64, cols, rows int, cur Pos, cut *editStash) bool {
	if a < s.FirstLine() {
		return false
	}
	w := reflower{cols: cols}
	for n := a; n <= z; n++ {
		// (A copy: line may change the row it is given.)
		var l []Cell
		if y := n - s.hist.total; y < 0 {
			l = append(l, s.AbsLine(n)...)
		} else {
			l = append(l, s.primary.lines[y]...) // there can be some below the screen: see cutBelow
		}
		if cut != nil {
			if o := cut.asWritten(n, l, s.writes); o != nil {
				l = o
			}
		}
		need := 0
		if n == cur.Line {
			need = min(cur.Col, len(l))
		}
		w.line(l, n < z && wrappedLine(l), need, nil)
		if len(w.scr) > rows {
			return false
		}
	}
	return true
}

func blankRow(l []Cell) bool {
	b := blank(Style{})
	for _, c := range l {
		if c != b {
			return false
		}
	}
	return true
}

// tailMax is how many rows of one logical line tailStart goes back over.
const tailMax = 1000

// tailStart is the history line where the logical line starts that goes
// on in the screen, or the number of lines when none does. A line with
// more than most rows in the history is taken to start on the screen:
// when the width stays, its rows there are full, so they keep their places.
func (h *history) tailStart(most int) int {
	i := h.n
	for i > 0 && h.line(i-1).flags&clineWrapped != 0 {
		if i--; h.n-i > most {
			return h.n
		}
	}
	return i
}

// reflowAll makes reflow lay out the whole history also when the width
// stays the same, and without reflowLater it does at another width. Tests
// compare the results.
var reflowAll, reflowLater = false, true

// reflowCol counts cells before the next character, including the one
// under a cursor waiting to wrap. A saved cursor can be off the grid.
func (c *cursor) reflowCol(cols int) int {
	x := clamp(c.x, 0, cols-1)
	if c.wrapNext {
		x++
	}
	return x
}

func (c *cursor) setReflowCol(x, cols int, autowrap bool) {
	c.x = min(x, cols-1)
	c.wrapNext = x >= cols && autowrap
}

// reflow rewraps the primary screen and the history to cols columns and
// makes the screen rows high. See reflower for the rules. With top the
// screen is instead left to be drawn: every row before that position is in
// the history, with the rows more after them, and the screen is blank.
//
// Only the newest logical line of the history is laid out here, as it can
// go on in the screen (see tailStart). At the width the screen has already,
// the rows above it would be laid out as they are, so they are left alone.
// At another width they are counted, and laid out when they are looked at:
// see cold. The result is always that of laying out all of them.
func (s *Screen) reflow(cols, rows int, user []*Pos, top *Pos, more [][]Cell) {
	h, b := &s.hist, s.primary
	onPrimary := s.buf == b
	// The cursor of the primary screen: while the alternate screen is
	// shown it is the one saved on the way there.
	cur := s.cursorOf(b)
	if cur == nil {
		// Modes 47 and 1047 share the one cursor between the screens.
		cur = &cursor{y: s.cur.y}
	}
	cy, cx := clamp(cur.y, 0, s.rows-1), cur.reflowCol(s.cols)
	// Rows that the last Resize cut and the shell has yet to draw again
	// are known whole. Those that are not kept in place now are laid out
	// from that, or what was cut off would be lost.
	var whole *editStash
	if onPrimary && s.edit.redraw && top == nil && !s.repaints {
		whole = s.editStash
	}
	if whole != nil && whole.writes == s.writes {
		// And so is the cursor's place on them.
		if y := whole.at + int64(whole.cy) - h.total; y >= 0 && y < int64(s.rows) {
			cy, cx = int(y), whole.cx
		}
	}
	// Blank rows below the cursor and the text are not lines yet, unless a
	// resize cut off what they had.
	screen := len(b.lines) // there can be more than s.rows: see joinCutLine
	last, cutTo := screen-1, cy
	if onPrimary && top == nil {
		b.lines, cutTo = s.cutBelow(cy)
		last = len(b.lines) - 1
	}
	for last > cutTo && blankRow(b.lines[last]) {
		last--
	}
	full := last >= s.rows-1 || s.pull
	hn := h.n
	n := hn + last + 1
	oldTotal := h.total
	first := oldTotal - int64(hn)
	start := 0 // the history line to start from
	lazy := false
	switch {
	case reflowAll:
	case cols == s.cols && top == nil:
		start = h.tailStart(tailMax)
	case s.sized.any && cols < minSizedCols:
	case cols > 1 && reflowLater: // a column holds no wide character: they are lost there
		start = h.tailStart(h.n)
		lazy = start > 0
	}
	oldLast := oldTotal + int64(screen) - 1

	// Everything that holds a position, in order.
	curPos := Pos{oldTotal + int64(cy), cx}
	savedY := clamp(b.saved.y, 0, s.rows-1)
	savedPos := Pos{oldTotal + int64(savedY), b.saved.reflowCol(s.cols) + s.savedExtra}
	marks := make([]Pos, len(s.marks))
	places := make([]Pos, len(s.gfx.placements))
	pts := make([]*Pos, 0, 2+len(marks)+len(places)+len(user))
	pts = append(pts, &curPos)
	// Mode 1049 already tracks the saved primary cursor as cur.
	// In modes 47 and 1047 the two positions are still independent.
	// Like a selection, a saved position follows the text but must
	// never make trailing blanks wrap onto an extra row.
	if cur != &b.saved {
		pts = append(pts, &savedPos)
	}
	for i, m := range s.marks {
		marks[i] = Pos{Line: m}
		pts = append(pts, &marks[i])
	}
	for i, p := range s.gfx.placements {
		if !p.alt {
			places[i] = Pos{p.line, p.Col}
			pts = append(pts, &places[i])
		}
	}
	if s.outputState != 0 {
		for i := range s.output {
			s.output[i].Line = min(s.output[i].Line, oldLast)
			pts = append(pts, &s.output[i])
		}
	}
	s.alignMarks()
	for i := range s.markInfo {
		if o := &s.markInfo[i].out; o.Line >= 0 {
			o.Line = min(o.Line, oldLast)
			pts = append(pts, o)
		}
	}
	if s.inputSet {
		s.input.Line = min(s.input.Line, oldLast)
		pts = append(pts, &s.input)
	}
	if s.backTo.set {
		s.backTo.at.Line = min(s.backTo.at.Line, oldLast)
		pts = append(pts, &s.backTo.at)
	}
	if s.prompt.set {
		s.prompt.at.Line = min(s.prompt.at.Line, oldLast)
		pts = append(pts, &s.prompt.at)
		if s.prompt.moved {
			s.prompt.after.Line = min(s.prompt.after.Line, oldLast)
			s.prompt.before.Line = min(s.prompt.before.Line, oldLast)
			pts = append(pts, &s.prompt.after, &s.prompt.before)
		}
	}
	if s.edit.set {
		s.edit.to.Line = min(s.edit.to.Line, oldLast)
		pts = append(pts, &s.edit.from, &s.edit.to)
	}
	if s.edit.rows > 0 {
		s.edit.line.Line = min(s.edit.line.Line, oldLast)
		pts = append(pts, &s.edit.line)
	}
	for i := range s.copies {
		c := &s.copies[i]
		c.to.Line = min(c.to.Line, oldLast)
		pts = append(pts, &c.from, &c.to)
	}
	if onPrimary {
		for _, p := range user {
			// A position below the screen has no text to follow.
			if p.Line >= oldTotal+int64(s.rows) {
				p.Line = oldLast
			}
			pts = append(pts, p)
		}
	}
	if top != nil {
		pts = append(pts, top)
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Less(*pts[j]) })

	// The cursor's logical line, if it is the last text: see keep.
	keepFrom, keepTo := int64(1), int64(0)
	// topAt is the first row to be on the screen, when that is one from the
	// history: see tall lines, above.
	topAt := oldTotal
	var stash *editStash
	multiline := false
	redo := 0 // lay the kept rows out at this width first
	if onPrimary && s.shellEditing && !s.commandRuns() {
		a, z := curPos.Line, curPos.Line
		for a > first && s.lineWrapped(a-1) {
			a--
		}
		if s.inEdit(a) && h.limit > 2*max(s.rows, rows) {
			// bash's own line breaks: all of these rows are one to it.
			// (With hardly any history restoreCut has no room to work in.)
			a, z = min(a, s.edit.from.Line), max(z, min(s.edit.to.Line, oldTotal+int64(last)))
			for a > first && s.lineWrapped(a-1) {
				a--
			}
		}
		for z < oldTotal+int64(last) && wrappedLine(b.lines[z-oldTotal]) {
			z++
		}
		// Where the shell started its prompt, when that is known: every
		// row from there to the last text is the shell's to redraw.
		// (Not where it is only a guess: see promptDraw.guessed and drawn.)
		known := false // the kept rows were drawn since the prompt started
		if p := &s.prompt; p.set && !p.partial && p.at.Line <= curPos.Line {
			m := p.at.Line
			for m > first && s.lineWrapped(m-1) {
				m--
			}
			// (A line break since then asks for more: see promptDraw.)
			guess := p.guessed && !p.drawn
			// A marked command can have hard line breaks below the
			// cursor. When its start is in history, lay it out as one
			// edit even if the new screen cannot show every line.
			multiline = p.marked && s.atReadline() && z < oldTotal+int64(last)
			tall := m < oldTotal && (!p.moved || multiline ||
				!guess && !p.lower && !s.inEdit(a) && s.rowsFit(m, oldTotal+int64(last), cols, rows, curPos, whole))
			switch {
			case tall:
				a, z = m, oldTotal+int64(last)
			case guess || p.guessed && (p.lower || s.inEdit(a)):
				known = a >= m
			case m >= oldTotal:
				a, z, known = m, oldTotal+int64(last), true
			}
		}
		if z == oldTotal+int64(last) && a >= oldTotal {
			keepFrom, keepTo = a, z
			stash = s.editStash
			if stash != nil {
				// keep may have added a row for a cursor that waited at
				// the right edge. k rows of the kept ones are no longer in
				// the range, or with k below 0 the range has more above.
				n, k := int(z-stash.at+1), int(a-stash.at)
				switch {
				case stash.writes != s.writes || k > stash.cy || n < len(stash.rows) || n > len(stash.rows)+1:
					stash = nil // written to since: the shell has drawn it again
				case k > 0:
					// The first of them have scrolled into the history.
					st := *stash
					st.rows, st.cy = st.rows[k:], st.cy-k
					stash = &st
				case k < 0:
					// The prompt's first rows have come back from the
					// history, say. A stash made anew would have the others
					// as they were cut.
					st := *stash
					// The returned rows wrap at the grid width. Join them
					// at the saved input width before keep pads each row,
					// or that padding becomes text inside the prompt.
					redo = len(st.rows[st.cy])
					st.rows, st.cy = append(copyLines(b.lines[a-oldTotal:stash.at-oldTotal]), st.rows...), st.cy-k
					stash = &st
				}
			}
			if stash == nil {
				stash = &editStash{writes: s.writes, cy: int(curPos.Line - a), cx: curPos.Col}
				for n := a; n <= z; n++ {
					row := b.lines[n-oldTotal]
					// Not drawn again since the last Resize, and other
					// output has come: the rows it cut are known whole.
					// (Not the cursor's, which cx is a column of.)
					if o := s.editStash; o != nil && s.edit.redraw && n != curPos.Line {
						if l := o.uncut(n, row); l != nil {
							row = l
						}
					}
					stash.rows = append(stash.rows, append([]Cell(nil), row...))
				}
				if e := &s.edit; e.cols != 0 && e.writes == s.writes {
					redo = e.cols // the shell wrote them at that one
				} else if p := &s.prompt; known && p.cols == s.cols && p.forCols != p.cols {
					// Drawn for a width this grid didn't have: the shell
					// counts the rows it would take at that one.
					redo = p.forCols
				}
			}
			s.prompt.forCols = s.prompt.cols
		} else if z == oldTotal+int64(last) && top == nil && !s.repaints {
			topAt = max(a, first)
			if e := &s.edit; e.cols == 0 || e.writes != s.writes {
				e.cols, e.writes = s.cols, s.writes
				if whole != nil && whole.writes == s.writes {
					e.cols = len(whole.rows[0])
				} else if p := &s.prompt; p.set && !p.partial && p.at.Line == a && p.cols == s.cols && p.forCols > 0 {
					// The prompt started above the screen. A late redraw
					// still counts its rows at the width given to the pty,
					// even when the grid was narrower as it arrived.
					e.cols = p.forCols
				}
			}
			start = min(start, int(topAt-first))
			if c := h.cold.len(); start < c {
				h.thaw(c - start) // the ring starts there
			}
		}
	}
	cursorLine := curPos.Line
	if whole != nil && whole.at >= first && whole.at < first+int64(start) {
		// From the start of its line: those before are laid out apart.
		start = int(whole.at - first)
		for start > 0 && h.line(start-1).flags&clineWrapped != 0 {
			start--
		}
		if c := h.cold.len(); start < c {
			h.thaw(c - start)
		}
	}
	if s.editStash = stash; stash != nil {
		s.cutLine = nil
	}
	// (Still so for the next size, when the shell has yet to draw for this.)
	s.edit.tall = topAt != oldTotal || s.edit.tall && s.edit.redraw && keepTo >= keepFrom
	s.edit.redraw = keepTo >= keepFrom || topAt != oldTotal

	var plan map[int]sizedRows
	if s.sized.any && cols != s.cols {
		row := func(i int) []Cell {
			var l []Cell
			if i < hn {
				l = h.get(i)
			} else {
				l = b.lines[i-hn]
			}
			if n := first + int64(i); whole != nil && (n < cursorLine || whole.writes == s.writes) {
				if o := whole.uncut(n, l); o != nil {
					return o
				}
			}
			return l
		}
		// A block is laid out with all of its rows.
		for start > 0 && start < n && sizedBelow(row(start)) {
			start--
			for start > 0 && h.line(start-1).flags&clineWrapped != 0 {
				start--
			}
		}
		if c := h.cold.len(); start < c {
			h.thaw(c - start)
		}
		lazy = lazy && start > 0
		plan = s.planSized(start, n, cols, row)
	}

	ti := 0
	for ti < len(pts) && pts[ti].Line < first {
		ti++ // gone from the history already
	}
	above := ti
	for ti < len(pts) && pts[ti].Line < first+int64(start) {
		ti++
	}
	var nh history
	var tail [][]Cell
	if start > 0 {
		for i := start; i < hn; i++ {
			tail = append(tail, h.at(i))
		}
		nh = *h // the rows go on in the same ring
		nh.n, nh.total, nh.cache = start, first+int64(start), nil
		if lazy {
			// A second lookup for a repaint starts from the old rows.
			sized := s
			if !s.sized.any {
				sized = nil
			}
			nh.relay(cols, pts[above:ti], top != nil, sized)
		}
	} else {
		nh = history{lines: make([]cline, len(h.lines)), limit: h.limit, total: first}
	}
	w := reflower{cols: cols, same: cols == s.cols, next: nh.total, hist: &nh, toHist: true, saved: &savedPos}
	for i := start; i < n; i++ {
		if first+int64(i) == topAt {
			// (A row being filled as the screen starts is its first row.)
			w.toHist = false
		}
		var l []Cell
		if i < hn && start > 0 {
			l = tail[i-start]
		} else if i < hn {
			l = h.at(i)
		} else {
			l = b.lines[i-hn]
		}
		abs := first + int64(i)
		tj := ti
		for tj < len(pts) && pts[tj].Line == abs {
			tj++
		}
		if abs >= keepFrom && abs <= keepTo {
			if abs == keepFrom {
				tk := ti
				for tk < len(pts) && pts[tk].Line <= keepTo {
					tk++
				}
				if s.answered {
					redo = cols
				}
				if redo != 0 && (redo != s.cols || s.answered) {
					if !s.unturned(stash, redo, keepFrom, pts[ti:tk]) {
						stash.rows, stash.cy, stash.cx = rewrap(stash.rows, stash.cy, stash.cx, redo, keepFrom, pts[ti:tk])
					}
				}
				stash.at = w.next // (keep ends a row being filled, which has its number)
				w.keep(stash.rows, stash.cy, stash.cx, keepFrom, pts[ti:tk], &curPos)
				tj = tk
			}
			w.release(l)
			ti = tj
			continue
		}
		// (From the cursor's row on only while nothing has been written.)
		if whole != nil && (abs < cursorLine || whole.writes == s.writes) {
			if o := whole.asWritten(abs, l, s.writes); o != nil {
				w.release(l)
				l = o
				if abs == cursorLine && abs == whole.at+int64(whole.cy) {
					cx = whole.cx // where it was before the row was cut
					curPos.Col = cx
				}
			}
		}
		need := 0
		if i == hn+cy {
			need = min(cx, len(l))
		}
		if plan != nil {
			how := plan[i]
			if how == rowsKeep && !cutLoses(l, cols) {
				w.keepRow(l, pts[ti:tj])
				ti = tj
				continue
			}
			if how != rowsWrap {
				p, to := s.plainRow(l)
				for _, pt := range pts[ti:tj] {
					pt.Col = plainCol(pt.Col, to, len(p))
				}
				if need > 0 {
					need = clamp(curPos.Col, 0, len(p))
				}
				w.release(l)
				l = p
			}
		}
		// The last row has nothing below it to go on to.
		w.line(l, wrappedLine(l) && i < n-1, need, pts[ti:tj])
		ti = tj
	}
	s.prompt.turn.set = false
	// Positions on the blank rows below stay as far below the text.
	for _, p := range pts[ti:] {
		p.Line += w.next - (first + int64(n))
	}

	// The screen: the rows from the old top on, less what has to scroll
	// into history for the text to fit, the cursor's row staying.
	scr := w.scr
	if top != nil {
		scr = w.cut(*top, more, pts)
	}
	shift := 0
	if len(scr) > rows {
		shift = min(len(scr)-rows, int(curPos.Line-nh.total))
	}
	w.toHist = true
	for _, l := range scr[:shift] {
		w.emit(l)
	}
	scr = scr[shift:]
	if full && len(scr) < rows && nh.n > 0 && !s.repaints && !s.edit.tall {
		// The text reached the bottom and now takes fewer rows: it stays
		// at the bottom and lines come back from the history above it,
		// as narrowing sent them there. Leaving the top where it was
		// instead would move the text up the screen a little more with
		// every narrower-and-back.
		k := min(rows-len(scr), nh.n)
		back := make([][]Cell, k, k+len(scr))
		for i := k - 1; i >= 0; i-- {
			back[i] = nh.pop()
		}
		scr = append(back, scr...)
	}
	if len(scr) > rows {
		if cut := s.cutCursorLine(scr, int(curPos.Line-nh.total), rows, multiline); cut < len(scr) {
			for _, l := range scr[cut:] {
				w.release(l)
			}
		}
		scr = scr[:rows]
		scr[rows-1][cols-1].Wrapped = false
	}
	if s.edit.set {
		s.edit.from = Pos{Line: min(s.edit.from.Line, nh.total+int64(rows)-1)}
		s.edit.to = Pos{Line: min(s.edit.to.Line, nh.total+int64(rows)-1)}
	}
	lines := make([][]Cell, rows)
	copy(lines, scr)
	for y := len(scr); y < rows; y++ {
		lines[y] = w.alloc()
		fillCells(lines[y], blank(Style{}))
	}
	b.lines = lines
	s.hist = nh
	s.histEdits++
	total := nh.total
	newLast := total + int64(rows) - 1

	cur.y = clamp(int(curPos.Line-total), 0, rows-1)
	cur.setReflowCol(curPos.Col, cols, s.autowrap)
	if cur != &b.saved {
		b.saved.y = clamp(int(savedPos.Line-total), 0, rows-1)
		b.saved.setReflowCol(savedPos.Col, cols, s.autowrap)
		s.savedExtra = savedPos.Col - b.saved.reflowCol(cols)
	}
	if onPrimary {
		s.lastAtEdge = cur.wrapNext
		for _, p := range user {
			p.Line, p.Col = min(p.Line, newLast), clamp(p.Col, 0, cols-1)
		}
	}
	// Two prompts can't share a row, and nothing is kept for rows that
	// fell off the bottom.
	out, info := s.marks[:0], s.markInfo[:0]
	for i, m := range marks {
		if m.Line <= newLast && (len(out) == 0 || out[len(out)-1] != m.Line) {
			out, info = append(out, m.Line), append(info, s.markInfo[i])
		}
	}
	s.marks, s.markInfo = out, info
	s.gfx.empty = emptyRows{}
	for i, p := range s.gfx.placements {
		if !p.alt {
			p.line, p.Col = places[i].Line, min(places[i].Col, cols-1)
		}
	}
	s.deletePlacements(func(p *Placement) bool { return !p.alt && p.line > newLast })
}

// cutLine is the rest of the cursor's logical line, the rows of it that a Resize
// has pushed off the bottom of a primary screen too low for all of them. It is
// text that is printed already, and the cursor can be on the line only because
// the line break has yet to come. The next Resize lays it out again, and a line
// break puts it into the history with the rows above it. It counts only while
// the last row of the screen is what it was: a program that has written over
// the line does not get the end of the old one. For multiline shell input
// it also holds hard lines below the cursor until the next write.
type cutLine struct {
	last      []Cell   // the last row of the screen, which rows go on from
	rows      [][]Cell // as wide as that
	wrapped   bool     // the original break after last
	multiline bool
	writes    uint64 // when the multiline input was cut
}

// cutCursorLine is called with the rows of the new primary screen, of which it
// has room for the first n, and with the cursor's row among them. It keeps those
// of the cursor's line that have none, and returns the first row it has not kept.
// The last row on the screen does not go on in another one then.
func (s *Screen) cutCursorLine(lines [][]Cell, cy, n int, multiline bool) int {
	s.cutLine = nil
	if s.repaints || s.editStash != nil { // the program draws them again, or they are kept there
		return n
	}
	end := cy
	for end < len(lines) && end >= 0 && wrappedLine(lines[end]) {
		end++
	}
	end = min(end+1, len(lines))
	if multiline {
		end = len(lines)
	}
	if end <= n || cy < 0 {
		return n
	}
	last := lines[n-1]
	wrapped := wrappedLine(last)
	last[len(last)-1].Wrapped = false
	s.cutLine = &cutLine{
		last: slices.Clone(last), rows: slices.Clone(lines[n:end]),
		wrapped: wrapped, multiline: multiline, writes: s.writes,
	}
	return end
}

// takeCutLine returns the rows of the cut line, with the last row of the
// screen going on in them again, or nil when there is none that counts.
func (s *Screen) takeCutLine() [][]Cell {
	c := s.cutLine
	s.cutLine = nil
	if c == nil || s.repaints || c.multiline && c.writes != s.writes {
		return nil
	}
	last := s.primary.lines[len(s.primary.lines)-1]
	if !slices.Equal(last, c.last) {
		return nil
	}
	last[len(last)-1].Wrapped = c.wrapped
	return c.rows
}

// joinCutLine puts the rows of the cut line below the screen again, for a
// Resize to lay them out with it.
func (s *Screen) joinCutLine() {
	if rows := s.takeCutLine(); rows != nil {
		s.primary.lines = append(slices.Clip(s.primary.lines), rows...)
	}
}

// toLineEnd is called before a line break that comes after a CR, with a Resize
// between the two. The cursor went back on a line that was printed, and that
// line can take more rows now: the line break is after the last of them, and
// what comes next must not be written over the others, or start further right.
// (A line editor moves by the rows it counts itself.)
func (s *Screen) toLineEnd() {
	if s.buf != s.primary || s.repaints || s.editStash != nil || s.atReadline() {
		return
	}
	for s.cur.y < s.bot && wrappedLine(s.primary.lines[s.cur.y]) {
		s.cur.y++
	}
	s.carriageReturn() // a wider window has the character it was on further right
}

// endCutLine is called before a line break. When that scrolls the line that has
// been cut, its rest goes along. (Not for a line editor, which goes down over
// its own line that way before it draws it again.)
func (s *Screen) endCutLine() {
	if s.atReadline() || s.buf != s.primary || s.cur.y != s.rows-1 || s.top > 0 || s.bot != s.rows-1 || s.margined() {
		return
	}
	for _, l := range s.takeCutLine() {
		s.scrollUp(0, s.rows-1, 1)
		s.primary.lines[s.rows-1] = l
	}
}

// cutBelow returns the rows of the screen, and after them those of the line
// being edited that a resize has pushed off the bottom, if the shell has not
// written since. last is the row of the last text among them, where a row
// counts that was cut to blanks. It is at least cy, the cursor's row.
func (s *Screen) cutBelow(cy int) (lines [][]Cell, last int) {
	lines, last = s.primary.lines, cy
	st := s.editStash
	if st == nil || !s.edit.redraw || st.writes != s.writes || s.repaints {
		return lines, last
	}
	top := int(st.at - s.hist.total)
	if st.spills() {
		top++ // of the rows below the cursor
	}
	for i := st.cy + 1; i < len(st.rows); i++ {
		if y := top + i; !blankRow(st.rows[i]) && y >= cy {
			last = y
		}
	}
	// The bottom row lost its wrap flag when the screen was cut.
	// Restore the join along with the rows below it, or a second resize
	// can take them for a different line and forget the shell's width.
	if last >= len(lines) && wrappedLine(st.row(s.hist.total+int64(len(lines)-1))) {
		lines[len(lines)-1][s.cols-1].Wrapped = true
	}
	for y := len(lines); y <= last; y++ {
		// As much of it as a row holds: see uncut.
		o, l := st.row(s.hist.total+int64(y)), make([]Cell, s.cols)
		n := copy(l, o)
		fillCells(l[n:], blank(Style{}))
		if n < len(o) && l[n-1].Width == 2 {
			l[n-1] = blank(l[n-1].Style)
		}
		if n > 0 { // (keep's row for the cursor has none)
			l[n-1].Wrapped = false
			l[s.cols-1].Wrapped = y < top+len(st.rows)-1 && wrappedLine(o)
		}
		lines = append(slices.Clip(lines), l)
	}
	return lines, last
}

// cutLoses reports whether cutting l to k cells loses something of it: all
// counts but the blanks reflower.line drops at the end of a line, and plain
// ones where it goes on in the next row. Those can be what reflower.keep
// padded the row with, and would end up inside a word.
func cutLoses(l []Cell, k int) bool {
	end := len(l)
	if end == 0 {
		return false
	}
	if lineSize(l) != LineNormal {
		n, _ := wideText(l)
		return k < minWideCols || n > k/2
	}
	last := l[end-1]
	if last.Rune == sizedPad && last.Wrapped {
		return textEnd(l) > k
	}
	if isSpacer(last) {
		return end-1 > k
	}
	wrapped := last.Wrapped
	last.Wrapped = false
	fill := blank(Style{})
	if !wrapped && isFill(last) {
		fill = last
	}
	if last == fill {
		for end--; end > k && l[end-1] == fill; {
			end--
		}
	}
	return end > k
}

// cutOf reports whether row is l as reflower.keep puts it into a row of
// another width, and not written over since.
func cutOf(row, l []Cell) bool {
	k := min(len(row), len(l))
	if k > 0 && l[k-1].Width == 2 {
		k-- // half of it was cut off
	}
	return slices.EqualFunc(row[:k], l[:k], func(a, b Cell) bool {
		a.Wrapped, b.Wrapped = false, false
		return a == b
	})
}
