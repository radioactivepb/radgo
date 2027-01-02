package vt

import "slices"

// Lines of double width and height: DECDWL (ESC # 6), DECDHL (ESC # 3 for the
// upper half, ESC # 4 for the lower) and DECSWL (ESC # 5), which takes it
// back. What xterm does decides where DEC's manual leaves room.
//
// Such a line has its text in the first half of its cells. The size is a mark
// in the last one, which is never shown, so it goes along wherever rows are
// moved and stored. The mark's Rune is in the range of sized text, whose code
// looks after rows that can't be rewrapped (see planSized), and Screen.sized.any
// is set once there is one. So nothing is looked at while there is none.

// LineSize is the size of a line's text. See Screen.LineSize.
//
// Experimental: new in 1.6.
type LineSize uint8

// The sizes of lines.
//
// Experimental: new in 1.6.
const (
	LineNormal     LineSize = iota
	LineWide                // twice as wide (DECDWL)
	LineTallTop             // the upper half of text twice as wide and high (DECDHL)
	LineTallBottom          // the lower half of it
)

// lineMark is the Rune of the mark for LineNormal, which no cell has: the
// size is added to it.
const lineMark = sizedFlag | (maxSizedIDs-2)*sizedIndex

// isPad reports whether r is that of a cell at the end of a row that is not
// part of the text: a sizedPad, or the mark of a line's size.
func isPad(r rune) bool { return r >= lineMark }

// minWideCols is the least width of a screen that can have wide lines: half
// of it has room for a wide character.
const minWideCols = 4

// LineSize returns the size of line, a whole row as Line, ViewLine and AbsLine
// return it. Unless it is LineNormal, the first half of the row's cells hold
// the text, each to be drawn over two columns, and the others are blank. The
// size is kept in the row's last cell, so a slice without it gives LineNormal.
//
// Lines have other sizes only with Options.LineSizes.
//
// Experimental: new in 1.6.
func (s *Screen) LineSize(line []Cell) LineSize { return lineSize(line) }

func lineSize(l []Cell) LineSize {
	if n := len(l); n > 0 && l[n-1].Rune > lineMark && l[n-1].Rune <= lineMark+rune(LineTallBottom) {
		return LineSize(l[n-1].Rune - lineMark)
	}
	return LineNormal
}

// rowCols is how many of row y's columns can have text.
func (s *Screen) rowCols(y int) int {
	if s.sized.any && lineSize(s.buf.lines[y]) != LineNormal {
		return s.cols / 2
	}
	return s.cols
}

// setLineSize is what the sequences do to the cursor's line.
func (s *Screen) setLineSize(size LineSize) {
	if !s.lineSizes {
		s.unknown()
		return
	}
	if s.pend.armed && s.buf == s.primary {
		s.redrawResize() // as before text; the screen can be another size then
	}
	if s.leftRight || s.cols < minWideCols {
		return
	}
	if s.sizeLine(s.cur.y, size) {
		s.cur.x = min(s.cur.x, s.edge())
		s.cur.wrapNext, s.lastAtEdge = false, false
	}
}

// sizeLine gives row y another size, and reports whether it had another. Text
// that has no room in a wide line is dropped.
func (s *Screen) sizeLine(y int, size LineSize) bool {
	line := s.buf.lines[y]
	was := lineSize(line)
	if was == size {
		return false
	}
	last := &line[s.cols-1]
	if was == LineNormal {
		s.sized.any = true
		for x := range line {
			if r := line[x].Rune; isSized(r) && !isPad(r) && s.sizedKey(r).scale > 1 {
				s.eraseSized(x, y) // text that is on other lines too
			}
		}
		half := s.cols / 2
		s.cutSizedAt(y, half)
		s.splitWide(line, half)
		fillCells(line[half:], blank(s.cur.style))
		s.unjoin(y)
	}
	if *last = blank(last.Style); size != LineNormal {
		last.Rune = lineMark + rune(size)
	}
	s.dirty[y] = true
	return true
}

// unjoin ends the line above row y, which does not go on in it.
func (s *Screen) unjoin(y int) {
	if y > 0 {
		s.buf.lines[y-1][s.cols-1].Wrapped = false
	} else if s.buf == s.primary {
		s.endHistoryLine()
	}
}

// unjoinWide is unjoin for a row that has come to be below another one, if
// it is a wide line.
func (s *Screen) unjoinWide(y int) {
	if y > 0 && y < s.rows && lineSize(s.buf.lines[y]) != LineNormal {
		s.unjoin(y)
	}
}

// normalLines gives all lines of both screens the normal size.
func (s *Screen) normalLines() {
	if !s.sized.any {
		return
	}
	for _, b := range []*buffer{s.primary, s.alt} {
		if b == nil {
			continue
		}
		for y, l := range b.lines {
			if lineSize(l) != LineNormal {
				b.lines[y] = plainLine(l)
				if b == s.buf {
					s.dirty[y] = true
				}
			}
		}
	}
}

// settle brings the cursor back to where text can be, when the sequence before
// has taken it to a wide line from further right. All that the parser calls
// starts with it, and Write ends with it. That way it is inlined, and costs next
// to nothing while there is no such line.
func (s *Screen) settle() {
	if s.sized.any {
		s.settleX()
	}
}

func (s *Screen) settleX() {
	if edge := s.edge(); s.cur.x > edge {
		s.cur.x = edge
		s.cur.wrapNext, s.lastAtEdge = false, false
	}
}

// plainLine returns a copy of a wide line with the normal size.
func plainLine(l []Cell) []Cell {
	l = slices.Clone(l)
	l[len(l)-1] = blank(l[len(l)-1].Style)
	return l
}

// wideText is how many cells of a wide line are text, and what fills the rest
// of its half.
func wideText(l []Cell) (int, Cell) {
	end := len(l) / 2
	fill := blank(Style{})
	if end > 0 && isFill(l[end-1]) {
		fill = l[end-1]
		for end > 0 && l[end-1] == fill {
			end--
		}
	}
	return end, fill
}

// resizeWide returns a wide line for a screen of cols columns, as a copy. ok
// is false when its text has no room there.
func resizeWide(l []Cell, cols int) (out []Cell, ok bool) {
	end, fill := wideText(l)
	if cols < minWideCols || end > cols/2 {
		return nil, false
	}
	mark := l[len(l)-1]
	out = make([]Cell, cols)
	copy(out, l[:end])
	fillCells(out[end:cols/2], fill)
	fillCells(out[cols/2:], blank(mark.Style))
	out[cols-1] = mark
	return out, true
}
