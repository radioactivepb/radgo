package buffer

import (
	"git.radon.win/radon/radlib-go/v2/unicode/segment"
	"git.radon.win/radon/radlib-go/v2/unicode/width"
)

// The cursor-movement helpers work within a line and step over a line
// terminator ("\n" or "\r\n") as one unit, so a cursor never lands
// between "\r" and "\n".

// lineBounds returns the line holding off, its start, and its content end.
func (s Snapshot) lineBounds(off int) (line, start, end int) {
	line = s.LineOf(off)
	return line, s.LineStart(line), s.LineEnd(line)
}

// NextGrapheme returns the offset after the grapheme cluster (user-
// perceived character, UAX #29) that starts at off, or the end of the text.
func (s Snapshot) NextGrapheme(off int) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off >= end {
		return s.LineEndFull(line)
	}
	text := s.Slice(st, end)
	pos := 0
	for g := range segment.Graphemes(text) {
		pos += len(g)
		if st+pos > off {
			return st + pos
		}
	}
	return end
}

// PrevGrapheme returns the offset of the start of the grapheme cluster
// that ends at or contains off-1, or 0.
func (s Snapshot) PrevGrapheme(off int) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off == st {
		if line == 0 {
			return 0
		}
		return s.LineEnd(line - 1)
	}
	if off > end { // between "\r" and "\n"
		return end
	}
	text := s.Slice(st, off)
	pos, last := 0, 0
	for g := range segment.Graphemes(text) {
		last = pos
		pos += len(g)
	}
	return st + last
}

// NextWord returns the offset at the end of the next word at or after off,
// the way Ctrl+Right moves in most editors. At the end of a line it
// returns the start of the next line. Words follow UAX #29.
func (s Snapshot) NextWord(off int) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off >= end {
		return s.LineEndFull(line)
	}
	text := s.Slice(st, end)
	pos := 0
	for w := range segment.Words(text) {
		pos += len(w)
		if st+pos > off && segment.IsWordLike(w) {
			return st + pos
		}
	}
	return end
}

// PrevWord returns the offset of the start of the word before off, the
// way Ctrl+Left moves in most editors. At the start of a line it returns
// the end of the previous line's content.
func (s Snapshot) PrevWord(off int) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off == st {
		if line == 0 {
			return 0
		}
		return s.LineEnd(line - 1)
	}
	off = min(off, end)
	text := s.Slice(st, off)
	pos, found := 0, 0
	for w := range segment.Words(text) {
		if segment.IsWordLike(w) {
			found = pos
		}
		pos += len(w)
	}
	return st + found
}

// WordAt returns the bounds of the word that contains off, or that ends at
// off, for double-click selection. If there is none it returns (off, off).
func (s Snapshot) WordAt(off int) (start, end int) {
	off = s.clamp(off)
	_, st, e := s.lineBounds(off)
	text := s.Slice(st, e)
	pos := 0
	start, end = off, off
	for w := range segment.Words(text) {
		a, b := st+pos, st+pos+len(w)
		pos += len(w)
		if a > off {
			break
		}
		if !segment.IsWordLike(w) {
			continue
		}
		if off < b {
			return a, b
		}
		if off == b {
			start, end = a, b // keep looking for a word starting at off
		}
	}
	return start, end
}

// Column returns the display column of off within its line, in monospace
// cells: grapheme clusters count by their width (East Asian wide
// characters and emoji take two cells) and a tab advances to the next
// multiple of tabWidth (8 if tabWidth <= 0).
func (s Snapshot) Column(off, tabWidth int) int {
	if tabWidth <= 0 {
		tabWidth = 8
	}
	off = s.clamp(off)
	_, st, end := s.lineBounds(off)
	text := s.Slice(st, min(off, end))
	col := 0
	for g := range segment.Graphemes(text) {
		if len(g) == 1 && g[0] == '\t' {
			col += tabWidth - col%tabWidth
			continue
		}
		col += width.Cluster(g)
	}
	return col
}

// OffsetAtColumn returns the offset in line closest to display column col
// (as Column counts it), never splitting a grapheme cluster: a column in
// the middle of a wide character or tab rounds to the nearer edge, ties
// going left.
func (s Snapshot) OffsetAtColumn(line, col, tabWidth int) int {
	if tabWidth <= 0 {
		tabWidth = 8
	}
	if line >= s.LineCount() {
		return s.Len()
	}
	line = max(line, 0)
	st, end := s.LineStart(line), s.LineEnd(line)
	text := s.Slice(st, end)
	c, pos := 0, 0
	for g := range segment.Graphemes(text) {
		if c >= col {
			break
		}
		var w int
		if len(g) == 1 && g[0] == '\t' {
			w = tabWidth - c%tabWidth
		} else {
			w = width.Cluster(g)
		}
		if c+w > col {
			if col-c > c+w-col {
				pos += len(g)
			}
			break
		}
		c += w
		pos += len(g)
	}
	return st + pos
}

// Buffer shorthands for the cursor-movement helpers.

// NextGrapheme is b.Snapshot().NextGrapheme(off).
func (b *Buffer) NextGrapheme(off int) int { return b.cur.NextGrapheme(off) }

// PrevGrapheme is b.Snapshot().PrevGrapheme(off).
func (b *Buffer) PrevGrapheme(off int) int { return b.cur.PrevGrapheme(off) }

// NextWord is b.Snapshot().NextWord(off).
func (b *Buffer) NextWord(off int) int { return b.cur.NextWord(off) }

// PrevWord is b.Snapshot().PrevWord(off).
func (b *Buffer) PrevWord(off int) int { return b.cur.PrevWord(off) }
