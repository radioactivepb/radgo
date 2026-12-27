package vt

import "slices"

// Output that does not end in a line break has the shell's prompt behind it on
// the same row. zsh and fish prevent that: before a prompt they print a mark
// (zsh "%", fish "⏎") and as many spaces as make the row full together with
// it. If the cursor was at the start of a row, it still is on that one, and the
// mark is erased. If not, the spaces went on in the next row, and the prompt
// comes there:
//
//	zsh:  mark, spaces, CR, as many spaces as the mark is wide, CR
//	fish: mark, spaces, CR, the mark again, a space, CR
//
// While a window is dragged the grid can be wider than the shell knows. The
// spaces then end on the row of the output, whose start the shell erases,
// and with what it does next, all of it. unended finds this, and has the cursor
// go to the next row as the shell means it to.

const (
	// maxUnendedMark is how many cells wide such a mark can be. It can also be
	// empty (zsh's PROMPT_EOL_MARK).
	maxUnendedMark = 8
	// minUnendedCols is how wide the shell's window must have been: a prompt
	// that ends in a space could be taken for a mark and the space of a window two
	// columns wide.
	minUnendedCols = 10
)

// unendedRow is a row with what can be such a mark and its spaces, at the first
// CR.
type unendedRow struct {
	set   bool
	line  int64
	last  int // the column of the mark's last cell
	end   int // the column after the spaces
	first [maxUnendedMark + 2]Cell
}

// toldCols are the widths that programs were told of last, the latest at n-1.
type toldCols struct {
	cols     [32]int
	n        int
	narrower bool // one of them is narrower than the grid
}

// tellCols is called for each new size of the grid or the pty. The widths are
// those of the pty, if the front end says what they are (PtySized).
func (s *Screen) tellCols(cols int, pty bool) {
	t := &s.told
	if pty || s.ptyCols == 0 {
		if t.n == 0 || t.cols[(t.n-1)%len(t.cols)] != cols {
			t.cols[t.n%len(t.cols)] = cols
			t.n++
		}
	}
	t.narrower = slices.ContainsFunc(t.cols[:min(t.n, len(t.cols))], func(c int) bool { return c < s.cols })
}

func (t *toldCols) has(cols int) bool {
	return slices.Contains(t.cols[:min(t.n, len(t.cols))], cols)
}

// unended is called before each CR. Shells print the mark before they turn on
// bracketed paste, and their line editors use CR in many ways.
func (s *Screen) unended() {
	if !s.told.narrower && !s.unendedAt.set || s.modes.BracketedPaste || s.buf != s.primary || s.repaints || s.margined() {
		s.unendedAt.set = false
		return
	}
	u := &s.unendedAt
	was := *u
	u.set = false
	row, line := s.buf.lines[s.cur.y], s.hist.total+int64(s.cur.y)
	if was.set && was.line == line && s.shellAfterMark(row, &was) {
		copy(row, was.first[:])
		s.dirty[s.cur.y] = true
		s.cur.x = 0
		s.index()
		return
	}
	end := s.cur.x
	if s.cur.wrapNext {
		end = len(row)
	}
	if end < 2 || row[end-1].Rune != ' ' || row[end-1].Width == 0 {
		return
	}
	last := end - 2
	for last >= 0 && row[last].Rune == ' ' {
		last--
	}
	if last >= 0 {
		*u = unendedRow{set: true, line: line, last: last, end: end}
		copy(u.first[:], row)
	}
}

// shellAfterMark reports whether what was written on row since the first CR is
// what zsh or fish write there, and the spaces before were of a width they were
// told of.
func (s *Screen) shellAfterMark(row []Cell, u *unendedRow) bool {
	n := s.cur.x
	if s.cur.wrapNext || n > maxUnendedMark+1 || n > u.last || u.end > len(row) {
		return false
	}
	mark := 0 // how wide it is
	switch {
	case !slices.ContainsFunc(row[:n], func(c Cell) bool { return c.Rune != ' ' }):
		mark = n
	case n >= 2 && row[n-1].Rune == ' ' && slices.EqualFunc(row[:n-1], row[u.last+2-n:u.last+1], func(a, b Cell) bool { return a.Rune == b.Rune }):
		mark = n - 1
	default:
		return false
	}
	start := u.last + 1 - mark // where the output ended
	cols := u.end - start
	return start > 0 && cols >= minUnendedCols && s.told.has(cols)
}
