package buffer

import (
	"bytes"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

// The cursor-movement helpers work within a line and step over a line
// terminator ("\n" or "\r\n") as one unit, so a cursor never lands
// between "\r" and "\n".

// lineBounds returns the line holding off, its start, and its content end.
func (s Snapshot) lineBounds(off int) (line, start, end int) {
	line = s.LineOf(off)
	return line, s.LineStart(line), s.LineEnd(line)
}

// navLine is the line length, in bytes, up to which the cursor-movement
// helpers segment the whole line. In a longer line (minified code, a
// data URL) they segment a window around the offset, from navReach
// bytes either side, widened until the answer is sure, so a key press
// costs the same at any place in a line of megabytes. A var for tests.
var navLine = 1024

// navReach is the first reach of the window either side of the offset,
// in bytes.
var navReach = 256

// restart reports whether grapheme (or, with word, word) segmentation
// of w may start afresh at w[i], giving the same boundaries from i on
// as segmenting from further back. Between two printable ASCII
// characters there is always a grapheme cluster boundary, and no
// grapheme rule looks back past a printable ASCII character. After
// white space or a bracket or operator character, and before a
// printable ASCII character that is not a space, there is always a
// word boundary (UAX #29 WB999; WB3d joins only spaces), and no word
// rule looks back past such a character. TestNavWindow checks both
// against segmenting the whole line.
func restart(w []byte, i int, word bool) bool {
	a, b := w[i-1], w[i]
	if a < 0x20 || a >= 0x7f || b < 0x20 || b >= 0x7f {
		return false
	}
	return !word || b != ' ' && bytes.IndexByte(navPunct, a) >= 0
}

var navPunct = []byte(" (){}[]=+*/<>!&|?~^%")

// nav runs f on the text of line [st, end) around off, with st <= off
// <= end: f gets the text and off relative to it, and returns two
// offsets relative to it. In a short line f gets the whole line. In a
// long one it gets a window that starts and ends at restart points
// (or the line's ends), so it segments the window as it would the
// line; when an answer lands on the window's edge, which may only be
// where the window ended, the window is widened and f run again.
func (s Snapshot) nav(off, st, end int, word bool, f func(w []byte, off int) (int, int)) (int, int) {
	for reach := navReach; ; reach *= 2 {
		a, b := st, end
		if end-st > navLine {
			a, b = max(st, off-reach), min(end, off+reach)
		}
		w := s.Slice(a, b)
		if a == st && b == end {
			r0, r1 := f(w, off-st)
			return st + r0, st + r1
		}
		q, e := 0, len(w) // the window as restart points, or the line's ends
		if a > st {
			q = -1
			for i := 1; i < off-a; i++ {
				if restart(w, i, word) {
					q = i
					break
				}
			}
		}
		if b < end {
			e = -1
			for i := len(w) - 1; i > off-a; i-- {
				if restart(w, i, word) {
					e = i
					break
				}
			}
		}
		if q < 0 || e < 0 {
			continue
		}
		r0, r1 := f(w[q:e], off-a-q)
		if (min(r0, r1) <= 0 && a+q > st) || (max(r0, r1) >= e-q && a+e < end) {
			continue
		}
		return a + q + r0, a + q + r1
	}
}

// nav1 is nav for an f with one answer.
func (s Snapshot) nav1(off, st, end int, word bool, f func(w []byte, off int) int) int {
	r, _ := s.nav(off, st, end, word, func(w []byte, off int) (int, int) {
		r := f(w, off)
		return r, r
	})
	return r
}

// NextGrapheme returns the offset after the grapheme cluster (user-
// perceived character, UAX #29) that starts at off, or the end of the text.
func (s Snapshot) NextGrapheme(off int) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off >= end {
		return s.LineEndFull(line)
	}
	return s.nav1(off, st, end, false, func(w []byte, off int) int {
		pos := 0
		for g := range segment.Graphemes(w) {
			pos += len(g)
			if pos > off {
				return pos
			}
		}
		return len(w)
	})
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
	return s.nav1(off, st, end, false, func(w []byte, off int) int {
		pos, last := 0, 0
		for g := range segment.Graphemes(w[:off]) {
			last = pos
			pos += len(g)
		}
		return last
	})
}

// NextWord returns the offset at the end of the next word at or after off,
// the way Ctrl+Right moves in most editors. At the end of a line it
// returns the start of the next line. Words follow UAX #29.
func (s Snapshot) NextWord(off int) int { return s.NextWordOptions(off, nil) }

// NextWordOptions is [Snapshot.NextWord] with options for finding words,
// such as a dictionary for Thai. A nil o is the same as NextWord.
//
// Experimental: new in 0.4.
func (s Snapshot) NextWordOptions(off int, o *segment.Options) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off >= end {
		return s.LineEndFull(line)
	}
	return s.nav1(off, st, end, true, func(w []byte, off int) int {
		pos := 0
		for g := range segment.WordsOptions(w, o) {
			pos += len(g)
			if pos > off && segment.IsWordLike(g) {
				return pos
			}
		}
		return len(w)
	})
}

// PrevWord returns the offset of the start of the word before off, the
// way Ctrl+Left moves in most editors. At the start of a line it returns
// the end of the previous line's content.
func (s Snapshot) PrevWord(off int) int { return s.PrevWordOptions(off, nil) }

// PrevWordOptions is [Snapshot.PrevWord] with options for finding words. A
// nil o is the same as PrevWord.
//
// Experimental: new in 0.4.
func (s Snapshot) PrevWordOptions(off int, o *segment.Options) int {
	off = s.clamp(off)
	line, st, end := s.lineBounds(off)
	if off == st {
		if line == 0 {
			return 0
		}
		return s.LineEnd(line - 1)
	}
	return s.nav1(min(off, end), st, end, true, func(w []byte, off int) int {
		pos, found := 0, 0
		if o == nil || o.Dictionary == nil {
			w = w[:off] // a dictionary needs to see the whole word around off
		}
		for g := range segment.WordsOptions(w, o) {
			if pos >= off {
				break
			}
			if segment.IsWordLike(g) {
				found = pos
			}
			pos += len(g)
		}
		return found
	})
}

// WordAt returns the bounds of the word that contains off, or that ends at
// off, for double-click selection. If there is none it returns (off, off).
func (s Snapshot) WordAt(off int) (start, end int) { return s.WordAtOptions(off, nil) }

// WordAtOptions is [Snapshot.WordAt] with options for finding words. A nil
// o is the same as WordAt.
//
// Experimental: new in 0.4.
func (s Snapshot) WordAtOptions(off int, o *segment.Options) (start, end int) {
	off = s.clamp(off)
	_, st, e := s.lineBounds(off)
	if off > e { // between "\r" and "\n"
		return off, off
	}
	return s.nav(off, st, e, true, func(w []byte, off int) (int, int) {
		pos := 0
		start, end := off, off
		for g := range segment.WordsOptions(w, o) {
			a, b := pos, pos+len(g)
			pos = b
			if a > off {
				break
			}
			if !segment.IsWordLike(g) {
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
	})
}

// clusters calls f with the grapheme clusters of bytes [start, end) of
// the text, which must start at a cluster boundary, in order, until f
// returns false: one cluster at a time, or, with run set, a run of
// printable ASCII characters, each a cluster of its own and one cell
// wide. It reads the text where the buffer keeps it, without copying
// it, and does not segment ASCII. f must not keep g.
func (s Snapshot) clusters(start, end int, f func(g []byte, run bool) bool) {
	var carry []byte // the start of a cluster that may go on in the next chunk
	need := 0        // carry is segmented again once it is this long
	feed := func(ch []byte, last bool) bool {
		buf := ch
		if len(carry) > 0 {
			carry = append(carry, ch...)
			if len(carry) < need && !last {
				// A cluster longer than a chunk (thousands of combining
				// marks): wait for twice the text before looking again,
				// so a hostile cluster costs linear time, not quadratic.
				return true
			}
			buf, need = carry, 0
		}
		// A cluster boundary depends on the rune after it, so a
		// cluster that reaches a rune cut short by the chunk's end
		// may go on in the next chunk.
		k := len(buf)
		if !last {
			k -= partialTail(buf)
		}
		i := 0
		for i < len(buf) {
			// Between two ASCII bytes there is a boundary, but for CR LF.
			j := i
			for j < len(buf)-1 && buf[j] >= 0x20 && buf[j] < 0x7f && buf[j+1] < 0x80 {
				j++
			}
			if j > i {
				if !f(buf[i:j], true) {
					return false
				}
				i = j
				continue
			}
			if c := buf[i]; c < 0x80 && c != '\r' && i+1 < len(buf) && buf[i+1] < 0x80 {
				if !f(buf[i:i+1], false) {
					return false
				}
				i++
				continue
			}
			n := segment.FirstGrapheme(buf[i:])
			if i+n >= k && !last {
				need = 2 * n
				break // the cluster may go on in the next chunk
			}
			if !f(buf[i:i+n], false) {
				return false
			}
			i += n
		}
		if len(carry) > 0 {
			carry = append(carry[:0], buf[i:]...)
		} else {
			carry = append(carry, buf[i:]...)
		}
		return true
	}
	for ch := range s.Chunks(start, end) {
		if !feed(ch, false) {
			return
		}
	}
	if len(carry) > 0 {
		feed(nil, true)
	}
}

// partialTail returns the length of the UTF-8 sequence cut short at
// the end of b, or 0.
func partialTail(b []byte) int {
	for k := 1; k < utf8.UTFMax && k <= len(b); k++ {
		if utf8.RuneStart(b[len(b)-k]) {
			if utf8.FullRune(b[len(b)-k:]) {
				return 0
			}
			return k
		}
	}
	return 0
}

// cellWidth is the display width of cluster g at column col, as Column
// counts it.
func cellWidth(g []byte, col, tabWidth int) int {
	if len(g) == 1 {
		switch c := g[0]; {
		case c == '\t':
			return tabWidth - col%tabWidth
		case c >= 0x20 && c < 0x7f:
			return 1
		}
	}
	return width.Cluster(g)
}

// Column returns the display column of off within its line, in monospace
// cells: grapheme clusters count by their width (East Asian wide
// characters and emoji take two cells) and a tab advances to the next
// multiple of tabWidth (8 if tabWidth <= 0). It reads the line from its
// start to off, quickly where that is ASCII.
func (s Snapshot) Column(off, tabWidth int) int {
	if tabWidth <= 0 {
		tabWidth = 8
	}
	off = s.clamp(off)
	_, st, end := s.lineBounds(off)
	col := 0
	s.clusters(st, min(off, end), func(g []byte, run bool) bool {
		if run {
			col += len(g)
		} else {
			col += cellWidth(g, col, tabWidth)
		}
		return true
	})
	return col
}

// OffsetAtColumn returns the offset in line closest to display column col
// (as Column counts it), never splitting a grapheme cluster: a column in
// the middle of a wide character or tab rounds to the nearer edge, ties
// going left. It reads the line only up to that column.
func (s Snapshot) OffsetAtColumn(line, col, tabWidth int) int {
	if tabWidth <= 0 {
		tabWidth = 8
	}
	if line >= s.LineCount() {
		return s.Len()
	}
	line = max(line, 0)
	st, end := s.LineStart(line), s.LineEnd(line)
	c, pos := 0, 0
	s.clusters(st, end, func(g []byte, run bool) bool {
		if c >= col {
			return false
		}
		if run {
			n := min(len(g), col-c)
			c += n
			pos += n
			return n == len(g)
		}
		w := cellWidth(g, c, tabWidth)
		if c+w > col {
			if col-c > c+w-col {
				pos += len(g)
			}
			return false
		}
		c += w
		pos += len(g)
		return true
	})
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
