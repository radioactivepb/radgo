package vt

import uw "git.radon.win/radon/radgo/radlib/unicode/width"

// Left and right margins: DECSLRM (CSI Pl ; Pr s) while mode 69 (DECLRMM)
// is on, and what moves columns: DECIC, DECDC, DECBI, DECFI, SL and SR.
// Screen.left and right are the margins, inclusive, and the edges of the
// screen when none are set.

// margined reports whether the margins leave out some columns.
func (s *Screen) margined() bool { return s.left > 0 || s.right < s.cols-1 }

// inColumns reports whether the cursor is between the margins.
func (s *Screen) inColumns() bool { return s.cur.x >= s.left && s.cur.x <= s.right }

// edge is the column at which text printed at the cursor wraps: the right
// margin, or the last one when the cursor is past it already.
func (s *Screen) edge() int {
	if s.cur.x <= s.right {
		return s.right
	}
	return s.cols - 1
}

func (s *Screen) resetColumns() { s.left, s.right = 0, s.cols-1 }

// setLeftRight is DECSLRM. It sends the cursor home.
func (s *Screen) setLeftRight(p *params) {
	left := p.get(0, 1) - 1
	right := min(p.get(1, s.cols), s.cols) - 1
	if left < right {
		s.left, s.right = left, right
		s.moveTo(0, 0)
	}
}

// originX is the column that addresses count from.
func (s *Screen) originX() int {
	if s.cur.origin {
		return s.left
	}
	return 0
}

// moveToColumn moves the cursor within its row, honouring origin mode.
func (s *Screen) moveToColumn(x int) {
	lo, hi := 0, s.cols-1
	if s.cur.origin {
		x += s.left
		lo, hi = s.left, s.right
	}
	s.cur.x = clamp(x, lo, hi)
	s.cur.wrapNext = false
}

// carriageReturn goes to the left margin, but from outside of the margins to
// the first column, as in xterm. In origin mode there is no outside.
func (s *Screen) carriageReturn() {
	if s.cur.origin || s.inColumns() {
		s.cur.x = s.left
	} else {
		s.cur.x = 0
	}
	s.cur.wrapNext = false
}

// nextLine goes on with the text that has reached the edge in the next row.
func (s *Screen) nextLine() {
	s.index()
	s.cur.x, s.cur.wrapNext = s.left, false
}

// scrollUpColumns and scrollDownColumns scroll rows top to bot between the
// margins. Nothing goes into the history unless that is all of the columns.
func (s *Screen) scrollUpColumns(top, bot, n int) {
	if s.margined() {
		s.moveRows(top, bot, n)
		return
	}
	s.scrollUp(top, bot, n)
}

func (s *Screen) scrollDownColumns(top, bot, n int) {
	if s.margined() {
		s.moveRows(top, bot, -n)
		return
	}
	s.scrollDown(top, bot, n)
}

// moveRows moves the cells between the margins up by n rows (n < 0 is down).
func (s *Screen) moveRows(top, bot, n int) {
	s.shiftPlacements(top, bot, -n)
	s.cutColumns(top, bot)
	size := bot - top + 1
	n = clamp(n, -size, size)
	if s.sized.any {
		for y := top; y <= bot; y++ {
			s.cutSizedAt(y, s.left)
			s.cutSizedAt(y, s.right+1)
		}
		s.splitSized(top, s.left, s.right)
		if n > 0 {
			s.splitSized(top+n, s.left, s.right)
		} else if bot < s.rows-1 {
			s.splitSized(bot+1+n, s.left, s.right)
		}
		s.splitSized(bot+1, s.left, s.right)
	}
	part := func(y int) []Cell { return s.buf.lines[y][s.left : s.right+1] }
	clear := func(y int) { reuseLine(part(y), s.right-s.left+1, s.cur.style) }
	if n >= 0 {
		for y := top; y+n <= bot; y++ {
			copy(part(y), part(y+n))
		}
		for y := bot - n + 1; y <= bot; y++ {
			clear(y)
		}
	} else {
		for y := bot; y+n >= top; y-- {
			copy(part(y), part(y+n))
		}
		for y := top; y < top-n; y++ {
			clear(y)
		}
	}
	for y := top; y <= bot; y++ {
		// What a row holds now no longer goes on in the next.
		s.buf.lines[y][s.cols-1].Wrapped = false
		s.dirty[y] = true
	}
}

// repeats is how often to print lastRune for a program that wants it n
// times (REP). Between margins that are close together almost every one of
// them would scroll the region. Once the rows are full and the images that
// scroll with them are gone that changes nothing, so whole rows are taken
// off.
func (s *Screen) repeats(n int) int {
	if !s.margined() {
		return n
	}
	row := s.right - s.left + 1
	switch {
	case s.modes.GraphemeCluster && s.lastRune >= 0x1f1e6 && s.lastRune <= 0x1f1ff:
		row = row / 2 * 2 // two make a flag, which is two cells wide
	case uw.Rune(s.lastRune) == 2:
		row /= 2
	}
	// From outside of the margins the cursor comes to them within a row.
	full := s.cols + row*(s.rows+1)
	if n > full {
		full += row * s.imageRows()
	}
	if n > full {
		n -= (n - full) / row * row
	}
	return n
}

// imageRows is how many rows the region has to scroll up until no image that
// moves with it is left. Images can hang far below the screen.
func (s *Screen) imageRows() int {
	n := 0
	for _, p := range s.gfx.placements {
		if row := p.line - s.hist.total; p.alt == s.modes.AltScreen && row <= int64(s.bot) && s.moves(p) {
			n = max(n, int(row)+p.Rows-s.top)
		}
	}
	return n
}

// moves reports whether p is between the left and right margins, and so
// moves with the text there.
func (s *Screen) moves(p *Placement) bool {
	return !s.margined() || p.Col >= s.left && min(p.Col+p.Cols, s.cols)-1 <= s.right
}

// cutColumns blanks the wide characters that a margin goes through.
func (s *Screen) cutColumns(top, bot int) {
	for y := top; y <= bot; y++ {
		s.splitWide(s.buf.lines[y], s.left)
		s.splitWide(s.buf.lines[y], s.right+1)
	}
}

// scrollSideways moves the cells from column x to the right margin, in the
// rows between the top and bottom margins: n to the right, or for n < 0 to
// the left. It does nothing when the cursor is outside of the margins.
func (s *Screen) scrollSideways(x, n int) {
	if !s.inColumns() || s.cur.y < s.top || s.cur.y > s.bot || n == 0 {
		return
	}
	for y := s.top; y <= s.bot; y++ {
		if n > 0 {
			s.insertCells(y, x, n)
		} else {
			s.deleteCells(y, x, -n)
		}
	}
	s.cur.wrapNext = false
	base, alt := s.hist.total, s.modes.AltScreen
	s.gfx.empty = emptyRows{}
	s.deletePlacements(func(p *Placement) bool {
		row := p.line - base
		if p.alt != alt || row < int64(s.top) || row+int64(p.Rows)-1 > int64(s.bot) || p.Col < x || p.Col > s.right {
			return false
		}
		if end := min(p.Col+p.Cols-1, s.cols-1); end > s.right {
			return false
		}
		if p.Col+n < x || p.Col+n+p.Cols-1 > s.right {
			return true // it would be cut
		}
		p.Col += n
		return false
	})
}

// insertCells puts n blanks at column x of row y. The cells from there to
// the right margin, or to the edge for x past it, move to the right.
func (s *Screen) insertCells(y, x, n int) {
	line := s.columnsTo(y, x)
	n = min(n, len(line)-x)
	if s.sized.any {
		s.moveSized(y, x, n, len(line))
	}
	copy(line[x+n:], line[x:])
	for i := x; i < x+n; i++ {
		line[i] = blank(s.cur.style)
	}
	s.fixWideEdge(line)
	s.dirty[y] = true
}

// deleteCells takes out n cells at column x of row y; those from there to
// the margin or edge move to the left.
func (s *Screen) deleteCells(y, x, n int) {
	line := s.columnsTo(y, x)
	n = min(n, len(line)-x)
	if s.sized.any {
		s.moveSized(y, x, -n, len(line))
	}
	copy(line[x:], line[x+n:])
	for i := len(line) - n; i < len(line); i++ {
		line[i] = blank(s.cur.style)
	}
	if line[x].Width == 0 {
		line[x] = blank(s.cur.style)
	}
	s.fixWideEdge(line)
	s.dirty[y] = true
}

// columnsTo returns row y as far as cells moved at column x go. Wide
// characters that x or the end goes through are blanked.
func (s *Screen) columnsTo(y, x int) []Cell {
	line, end := s.buf.lines[y], s.cols
	if x <= s.right {
		end = s.right + 1
	}
	s.splitWide(line, x)
	s.splitWide(line, end)
	return line[:end]
}

// backIndex is DECBI: the cursor goes left, and at the left margin the
// columns go right instead.
func (s *Screen) backIndex() {
	if s.cur.x == s.left {
		s.scrollSideways(s.left, 1)
	} else if s.cur.x > 0 {
		s.cur.x--
	}
	s.cur.wrapNext = false
}

// forwardIndex is DECFI, the same to the right.
func (s *Screen) forwardIndex() {
	if s.cur.x == s.right {
		s.scrollSideways(s.left, -1)
	} else if s.cur.x < s.cols-1 {
		s.cur.x++
	}
	s.cur.wrapNext = false
}
