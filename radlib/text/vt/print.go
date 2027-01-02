package vt

import (
	"slices"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

// Printing: characters into cells, wide characters, combining marks and
// grapheme clusters.

// textBegins is called before a character is drawn.
func (s *Screen) textBegins(r rune) {
	if s.pend.armed && s.buf == s.primary {
		s.redrawResize()
	}
	if s.edit.step != 0 || s.edit.start || s.edit.due || s.edit.answers || s.edit.erased || s.edit.rows != 0 {
		s.editDraws()
	}
	s.backTo.set = false
	if s.prompt.turn.set {
		s.turnDraws()
	}
	if s.prompt.first {
		s.drawingBegins(r)
	}
}

// aloneWidth returns the width of r if it is in one of the common blocks
// whose every character is one of its own, whatever ordinary character is
// before it (it leaves the cluster state at GraphemePlain), and 0 for
// everything else. It is what the tables say, without looking.
func aloneWidth(r rune) int {
	switch {
	case r >= 0xc0 && r <= 0x2ff, // Latin, IPA
		r >= 0x400 && r <= 0x482,   // Cyrillic
		r >= 0x2500 && r <= 0x259f, // box drawing, blocks
		r >= 0x2800 && r <= 0x28ff, // Braille patterns
		r >= 0xe0a0 && r <= 0xe0d7: // private use: Powerline
		return 1
	case r >= 0x3041 && r <= 0x3096, // Hiragana
		r >= 0x30a0 && r <= 0x30ff, // Katakana
		r >= 0x4e00 && r <= 0x9fff: // CJK ideographs
		return 2
	}
	return 0
}

// printAlone is print for the usual case: a character aloneWidth knows, in
// a row that has room for it, with no mode on that changes how it goes in.
// It returns false, with nothing done, for any other.
func (s *Screen) printAlone(r rune) bool {
	if s.gb != segment.GraphemePlain || s.insert || s.cur.wrapNext || s.cur.ss != 0 || s.sized.any || s.editorWidth != nil && s.atEditor {
		return false
	}
	w := aloneWidth(r)
	if s.ambiguousWide && w == 1 && uw.Ambiguous(r) {
		if s.repeating && s.lastDrawn {
			return false
		}
		w, s.lastDrawn = 2, false
	}
	x, edge := s.cur.x, s.edge()
	if w == 0 || x+w-1 > edge {
		return false
	}
	line := s.buf.lines[s.cur.y]
	// Wide characters that lose a half to this one.
	if line[x].Width == 0 && x > 0 && line[x-1].Width == 2 {
		line[x-1] = blank(line[x-1].Style)
	}
	if e := x + w - 1; line[e].Width == 2 && e+1 < s.cols {
		line[e+1] = blank(line[e].Style)
	}
	c := &line[x]
	c.Rune, c.Width, c.Wrapped, c.Link, c.Style = r, uint8(w), false, s.cur.link, s.cur.style
	if w == 2 {
		c = &line[x+1]
		c.Rune, c.Width, c.Wrapped, c.Link, c.Style = 0, 0, false, s.cur.link, s.cur.style
	}
	s.dirty[s.cur.y] = true
	s.lastRune, s.lastCell = r, r
	if x+w > edge {
		s.cur.x = edge
		s.cur.wrapNext = s.autowrap
		s.lastAtEdge = true
	} else {
		s.cur.x = x + w
		s.lastAtEdge = false
	}
	return true
}

func (s *Screen) print(r rune) {
	s.textBegins(r)
	if fastPath && s.printAlone(r) {
		return
	}
	if s.sized.any {
		s.settleX()
	}
	cs := s.cur.charset[s.cur.gl]
	if s.cur.ss != 0 {
		cs, s.cur.ss = s.cur.charset[s.cur.ss], 0
	}
	drawn := s.repeating && s.lastDrawn
	if r >= 0x5f && r <= 0x7e && cs == charsetDECGraphics {
		r, drawn = decGraphics[r-0x5f], true
	}
	s.lastDrawn = drawn
	w := 1
	// Printable ASCII after an ordinary character is a cell of its own
	// without asking; everything else may belong to the cell before it.
	if r >= 0x7f || s.gb != segment.GraphemePlain {
		if r >= 0x7f {
			if mayBeRTL(r) {
				s.bidi.any = true
			}
			w = s.width(r)
			if drawn && s.ambiguousWide {
				w = min(w, uw.Rune(r)) // the program has sent an ASCII character
			}
		}
		if s.cluster(r, w) {
			return
		}
	}
	if s.cur.wrapNext && s.autowrap {
		// The margins can have gone since the cursor reached theirs.
		if !s.margined() && s.cur.x == s.cols-1 {
			s.buf.lines[s.cur.y][s.cols-1].Wrapped = true
		}
		s.nextLine()
	}
	s.cur.wrapNext = false
	if s.sized.any {
		s.skipSized(w)
	}
	edge := s.edge()
	if w == 2 && s.cur.x == edge {
		if s.cols < 2 {
			return
		}
		if !s.autowrap {
			// As xterm does: the character goes in the last two columns,
			// over the one before.
			s.cur.x--
			s.splitWide(s.buf.lines[s.cur.y], s.cur.x)
			goto put
		}
		s.setCell(s.cur.x, s.cur.y, s.edgeSpacer())
		s.nextLine()
		if s.sized.any {
			s.skipSized(w)
		}
		edge = s.edge()
	}
put:
	if s.insert {
		s.openGap(s.cur.x, w)
	}
	s.setCell(s.cur.x, s.cur.y, Cell{Rune: r, Width: uint8(w), Style: s.cur.style, Link: s.cur.link})
	if w == 2 {
		s.setCell(s.cur.x+1, s.cur.y, Cell{Rune: 0, Width: 0, Style: s.cur.style, Link: s.cur.link})
	}
	s.lastRune, s.lastCell = r, r
	if s.cur.x+w > edge {
		s.cur.x = edge
		s.cur.wrapNext = s.autowrap
		s.lastAtEdge = true
	} else {
		s.cur.x += w
		s.lastAtEdge = false
	}
}

// width is how many cells r takes, as the program that prints it counts.
func (s *Screen) width(r rune) int {
	if s.editorWidth != nil && s.atEditor && !s.modes.GraphemeCluster && s.buf == s.primary {
		if w := s.editorWidth(r); w >= 0 && w <= 2 {
			return w
		}
	}
	w := uw.Rune(r)
	if s.ambiguousWide && w == 1 && uw.Ambiguous(r) {
		w = 2
	}
	return w
}

// clusterWidth is uw.Cluster with the setting for ambiguous characters.
func (s *Screen) clusterWidth(text string) int {
	w := uw.Cluster(text)
	if s.ambiguousWide && w == 1 {
		if r, _ := utf8.DecodeRuneInString(text); uw.Ambiguous(r) {
			w = 2
		}
	}
	return w
}

// SetAmbiguousWide sets whether characters of ambiguous width (see
// width.Ambiguous) take two cells, as some programs have it in Chinese,
// Japanese and Korean setups: Vim with ambiwidth=double, for one. They take
// one cell unless set. It changes what is printed from now on; what is on the
// screen and in the history stays as it is.
//
// The line drawing characters of ESC ( 0 always take one cell, as the program
// sends an ASCII character for each. SetLineEditorWidth goes first where it
// has an answer. It is a setting of the front end: no program can change it,
// and a reset leaves it alone.
//
// Experimental: new in 1.5.
func (s *Screen) SetAmbiguousWide(on bool) { s.ambiguousWide = on }

// printASCII prints a run of printable ASCII. Cells are written a row at a
// time, without print's per-character work: an ASCII character after an
// ordinary one never joins it, is one cell wide, and of the wide
// characters it overwrites only those at the ends of the row's span can
// lose their other half. Anything unusual (insert mode, the line drawing
// character set, a pending wrap, a cluster in progress) goes through
// print.
func (s *Screen) printASCII(run []byte) {
	if s.pend.armed && s.buf == s.primary {
		s.redrawResize()
	}
	if s.edit.step != 0 || s.edit.start || s.edit.due || s.edit.answers || s.edit.erased || s.edit.rows != 0 {
		s.editDraws()
	}
	s.backTo.set = false
	if s.prompt.turn.set && len(run) > 0 {
		s.turnDraws()
	}
	if s.prompt.first && len(run) > 0 {
		s.drawingBegins(rune(run[0]))
	}
	if s.sized.any {
		s.settleX()
	}
	graphics := s.cur.charset[s.cur.gl] == charsetDECGraphics || s.cur.ss != 0
	for len(run) > 0 {
		edge := s.edge()
		if s.gb != segment.GraphemePlain || s.insert || graphics || s.cur.wrapNext ||
			!s.autowrap && s.cur.x == edge {
			s.print(rune(run[0]))
			run = run[1:]
			continue
		}
		y, x := s.cur.y, s.cur.x
		line := s.buf.lines[y]
		n := min(len(run), edge+1-x)
		if s.sized.any && slices.ContainsFunc(line[x:x+n], func(c Cell) bool { return isSized(c.Rune) }) {
			s.print(rune(run[0]))
			run = run[1:]
			continue
		}
		if x > 0 && line[x].Width == 0 && line[x-1].Width == 2 {
			line[x-1] = blank(line[x-1].Style)
		}
		if e := x + n - 1; line[e].Width == 2 && e+1 < s.cols {
			line[e+1] = blank(line[e].Style)
		}
		// Fill the span with the style by doubling copies, then set the
		// characters: much faster than storing whole cells one by one.
		span := line[x : x+n]
		span[0] = Cell{Width: 1, Style: s.cur.style, Link: s.cur.link}
		for k := 1; k < n; k *= 2 {
			copy(span[k:], span[:k])
		}
		for i, b := range run[:n] {
			span[i].Rune = rune(b)
		}
		s.dirty[y] = true
		last := rune(run[n-1])
		s.lastRune, s.lastCell = last, last
		if x+n > edge {
			s.cur.x = edge
			s.cur.wrapNext = s.autowrap
			s.lastAtEdge = true
		} else {
			s.cur.x = x + n
			s.lastAtEdge = false
		}
		run = run[n:]
	}
}

// cluster decides whether r, w cells wide, belongs to the character before
// it, and if so adds it to that character's cell and returns true. It also
// returns true for a character that is not shown at all.
//
// What belongs together is decided by the grapheme cluster rules of UAX
// #29: marks, the Hangul jamo of a syllable, the consonants of an Indic
// conjunct, the emoji of a zero width joiner sequence, an emoji and its
// skin tone, the two regional indicators of a flag. Where the cluster goes
// depends on mode 2027.
//
// With mode 2027 off, the cursor has
// to end where a program that adds up wcwidth for every character believes
// it is, because that is how such a program lays out its screen. So only characters of no width
// join the cell before them, and every other character gets cells of its
// own even inside a cluster: a family emoji is three emoji, each with its
// joiner, in six cells, and a flag is two regional indicators in two.
// Nothing is lost by this. The grid is exactly what the program thinks it
// is, so erasing or overwriting part of a sequence does what the program
// expects, copying gives back the original text, and the renderer draws
// neighbouring cells that make up one emoji as that emoji (see
// render.joinEmoji).
//
// With mode 2027 on, the default in Ghostty, text is
// measured in grapheme clusters. The whole cluster goes into one cell, as
// wide as its first character, or 2 cells when the cluster is an emoji: a
// pair of regional indicators, an emoji with a skin tone, a zero width
// joiner sequence, or a character with VS16 (U+FE0F) after it that has an
// emoji form, keycaps included. VS15 (U+FE0E) after such a character makes
// it 1 cell.
func (s *Screen) cluster(r rune, w int) bool {
	st, boundary := s.gb.Next(r)
	if boundary && w != 0 {
		s.gb = st
		return false // the usual case: a character of its own
	}
	x := s.prevCell()
	line := s.buf.lines[s.cur.y]
	if !boundary && (x < 0 || line[x].Rune != s.lastCell) {
		st, boundary = segment.GraphemeState(0).Next(r)
	}
	s.gb = st
	if boundary || w != 0 && !s.modes.GraphemeCluster {
		if w != 0 {
			return false
		}
		// Nothing of no width may start a cell. A mark still goes to the
		// cell before the cursor, whatever is there; the rest is dropped.
		// Width 0 and Other is a mark new in a Unicode version newer than
		// the grapheme tables; Cf, Cc, Zl and Zp are Control.
		if isMark(r) || isOtherBreak(r) {
			s.attachMark(r)
		}
		return true
	}
	old := line[x].Rune
	joined := s.combine(old, r)
	if joined == old {
		return true // the cluster is full
	}
	line[x].Rune = joined
	s.lastCell = joined
	s.dirty[s.cur.y] = true
	if !s.modes.GraphemeCluster {
		return true
	}
	switch {
	case r == uw.EmojiSelector && uw.EmojiVariation(old),
		uw.EmojiModifier(r) && segment.IsExtendedPictographic(s.Base(old)),
		w != 0 && segment.IsExtendedPictographic(r),
		w != 0 && isRegionalIndicator(r):
		if line[x].Width == 1 {
			s.widen(x)
		}
	case r == uw.TextSelector && uw.EmojiVariation(old):
		if line[x].Width == 2 && !(s.ambiguousWide && uw.Ambiguous(s.Base(old))) {
			s.narrow(x)
		}
	}
	return true
}

// prevCell returns the column of the character just printed: the cell
// before the cursor, or under it when the cursor waits to wrap or, with
// autowrap off, has stayed on the last column. It is -1 when there is none.
func (s *Screen) prevCell() int {
	x := s.cur.x - 1
	if s.cur.wrapNext || s.lastAtEdge && s.cur.x == s.edge() {
		x = s.cur.x
	}
	line := s.buf.lines[s.cur.y]
	if x > 0 && line[x].Width == 0 && line[x-1].Width == 2 {
		x-- // the second half of a wide character
	}
	if x < 0 || line[x].Width == 0 {
		return -1
	}
	return x
}

// widen makes the narrow character at column x, the one just printed, two
// cells wide, as if it had been printed so. At the right edge it moves to
// the next line like any wide character that does not fit, or stays narrow
// when lines do not wrap.
func (s *Screen) widen(x int) {
	y := s.cur.y
	line := s.buf.lines[y]
	c := line[x]
	edge := s.edge()
	if x+1 > edge {
		if !s.autowrap || !s.cur.wrapNext || s.cols < 2 {
			return
		}
		s.setCell(x, y, s.edgeSpacer())
		s.nextLine()
		x, y, edge = s.cur.x, s.cur.y, s.edge()
		line = s.buf.lines[y]
		if s.insert {
			s.openGap(x, 1)
		}
		s.setCell(x, y, c)
		s.cur.x = x + 1
	}
	if s.insert {
		s.openGap(x+1, 1)
	}
	s.setCell(x+1, y, Cell{Style: c.Style, Link: c.Link})
	line[x].Width = 2
	if x+2 > edge {
		s.cur.x = edge
		s.cur.wrapNext = s.autowrap
		s.lastAtEdge = true
	} else {
		s.cur.x = x + 2
		s.lastAtEdge = false
	}
}

// narrow makes the wide character at column x, the one just printed, one
// cell wide.
func (s *Screen) narrow(x int) {
	line := s.buf.lines[s.cur.y]
	line[x].Width = 1
	line[x+1] = blank(line[x].Style)
	if s.cur.wrapNext || s.cur.x == x+2 {
		s.cur.x, s.cur.wrapNext = x+1, false
	}
	s.lastAtEdge = false
}

// attachMark adds a combining mark to the character just printed: the
// cell before the cursor, or under it when the cursor waits to wrap.
func (s *Screen) attachMark(r rune) {
	x := s.prevCell()
	if x < 0 {
		return
	}
	line := s.buf.lines[s.cur.y]
	if isPad(line[x].Rune) {
		return
	}
	if isSized(line[x].Rune) {
		s.markSized(x, s.cur.y, r)
		return
	}
	if line[x].Rune == ' ' && s.lastRune != ' ' {
		return
	}
	line[x].Rune = s.combine(line[x].Rune, r)
	s.lastCell = line[x].Rune
	s.dirty[s.cur.y] = true
}

// edgeSpacer is what a wide character that does not fit at the edge leaves
// there. At a margin and in a wide line that is an ordinary blank, as no line
// goes on from it.
func (s *Screen) edgeSpacer() Cell {
	if s.margined() || s.rowCols(s.cur.y) < s.cols {
		return blank(s.cur.style)
	}
	return spacer(s.cur.style)
}

// openGap moves the cells of the cursor's row from column x on n to the
// right, for a character printed in insert mode, and leaves blanks at x.
// Left and right of the margins that is not done, as in xterm.
func (s *Screen) openGap(x, n int) {
	if x >= s.left && x <= s.right {
		s.insertCells(s.cur.y, x, n)
	}
}

// setCell writes c at (x, y), clearing the other half of any wide character
// it overwrites.
func (s *Screen) setCell(x, y int, c Cell) {
	line := s.buf.lines[y]
	if isSized(line[x].Rune) && line[x].Rune != c.Rune {
		s.eraseSized(x, y)
	}
	old := line[x]
	if old.Width == 2 && x+1 < s.cols && c.Width != 2 {
		line[x+1] = blank(old.Style)
	}
	// c.Width is 0 for the second half of a wide character being written:
	// the cell before it is its own first half, not one to clear.
	if old.Width == 0 && c.Width != 0 && x > 0 && line[x-1].Width == 2 {
		line[x-1] = blank(line[x-1].Style)
	}
	line[x] = c
	s.dirty[y] = true
}
