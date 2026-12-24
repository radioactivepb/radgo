package docsync

import (
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// Position is an LSP position: a line and a UTF-16 offset in it. Lines
// end at "\n", "\r\n" or a lone "\r", as LSP counts them.
type Position struct {
	Line      uint32 `json:"line"`
	Character uint32 `json:"character"`
}

// Range is an LSP range.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Text converts between byte offsets and positions in one snapshot. Its
// zero value is not usable; make one with NewText.
type Text struct {
	s     buffer.Snapshot
	lines []int // line starts as LSP counts lines, only when the text has a lone CR
}

// NewText returns the converter for s. loneCR says whether s holds a
// "\r" that is not followed by "\n"; if so, lines are found by scanning
// the text once.
func NewText(s buffer.Snapshot, loneCR bool) *Text {
	t := &Text{s: s}
	if loneCR {
		t.lines = []int{0}
		r := s.NewReader(0)
		var buf [32 << 10]byte
		off := 0
		prevCR := false
		for {
			n, err := r.Read(buf[:])
			for i := range n {
				c := buf[i]
				if prevCR && c != '\n' {
					t.lines = append(t.lines, off+i) // a lone CR ended the line
				}
				if c == '\n' {
					t.lines = append(t.lines, off+i+1)
				}
				prevCR = c == '\r'
			}
			off += n
			if err != nil {
				break
			}
		}
		if prevCR {
			t.lines = append(t.lines, off)
		}
	}
	return t
}

// Snapshot returns the text's snapshot.
func (t *Text) Snapshot() buffer.Snapshot { return t.s }

// lineBounds returns the start of line l and the end of its content
// (before the line break), as LSP counts lines.
func (t *Text) lineBounds(l int) (start, end int) {
	if t.lines == nil {
		start, end = t.s.LineStart(l), t.s.LineEnd(l)
		if end > start && t.s.ByteAt(end-1) == '\r' && end < t.s.Len() {
			end-- // the CR of a CRLF
		}
		return start, end
	}
	start = t.lines[l]
	if l+1 < len(t.lines) {
		end = t.lines[l+1] - 1
		if end > start && t.s.ByteAt(end) == '\n' && t.s.ByteAt(end-1) == '\r' {
			end--
		}
	} else {
		end = t.s.Len()
	}
	return start, end
}

func (t *Text) lineCount() int {
	if t.lines == nil {
		return t.s.LineCount()
	}
	return len(t.lines)
}

// lineOf returns the LSP line holding off.
func (t *Text) lineOf(off int) int {
	if t.lines == nil {
		return t.s.LineOf(off)
	}
	lo, hi := 0, len(t.lines)-1
	for lo < hi {
		m := (lo + hi + 1) / 2
		if t.lines[m] <= off {
			lo = m
		} else {
			hi = m - 1
		}
	}
	return lo
}

// Pos returns the position of byte offset off (clamped to the text). An
// offset inside a line break counts as the end of its line.
func (t *Text) Pos(off int) Position {
	off = max(0, min(off, t.s.Len()))
	l := t.lineOf(off)
	st, end := t.lineBounds(l)
	off = min(off, end)
	return Position{Line: uint32(l), Character: uint32(utf16Len(t.s.Slice(st, off)))}
}

// Offset returns the byte offset of p. A line past the end means the end
// of the text, and a character past the line's content the end of the
// content, as LSP says; a character inside a surrogate pair rounds down
// to the start of the character.
func (t *Text) Offset(p Position) int {
	if int64(p.Line) >= int64(t.lineCount()) {
		return t.s.Len()
	}
	st, end := t.lineBounds(int(p.Line))
	// A UTF-16 unit takes at most 3 bytes of UTF-8: read only as much of
	// the line as p.Character can reach.
	if reach := 3*int64(p.Character) + 4; reach < int64(end-st) {
		end = st + int(reach)
	}
	line := t.s.Slice(st, end)
	col, i := uint32(0), 0
	for i < len(line) && col < p.Character {
		r, n := utf8.DecodeRune(line[i:])
		w := uint32(1)
		if utf16.RuneLen(r) == 2 {
			w = 2
		}
		if col+w > p.Character {
			break
		}
		col += w
		i += n
	}
	return st + i
}

// Walker converts positions that come in text order to byte offsets. It
// reads each line once, so a long list of positions costs no more than
// the text, also when they are all on one long line (where Text.Offset
// would read the line from its start for each).
type Walker struct {
	t    *Text
	line int64 // the line in text, or -1
	at   int   // the line's start
	text []byte
	i    int    // bytes of text passed
	col  uint64 // the UTF-16 units they are
}

// Walk returns a Walker at the start of t.
func (t *Text) Walk() *Walker { return &Walker{t: t, line: -1} }

// Line moves to line l, which must not be before the line it is at, and
// reports whether the text has that line.
func (w *Walker) Line(l int64) bool {
	if l >= int64(w.t.lineCount()) {
		return false
	}
	if l != w.line {
		st, end := w.t.lineBounds(int(l))
		w.line, w.at, w.text, w.i, w.col = l, st, w.t.s.Slice(st, end), 0, 0
	}
	return true
}

// Offset returns the byte offset of UTF-16 offset c in the line, which
// must not be less than the one asked before on the same line. As in
// Text.Offset, past the line's content means its end, and inside a
// surrogate pair the start of the character.
func (w *Walker) Offset(c uint64) int {
	for w.i < len(w.text) && w.col < c {
		if w.text[w.i] < utf8.RuneSelf {
			w.i++
			w.col++
			continue
		}
		r, n := utf8.DecodeRune(w.text[w.i:])
		u := uint64(1)
		if utf16.RuneLen(r) == 2 {
			u = 2
		}
		if w.col+u > c {
			break
		}
		w.i += n
		w.col += u
	}
	return w.at + w.i
}

// Pos returns the position of byte offset off (clamped to the text), which
// must not be less than one asked before. As in Text.Pos, inside a line
// break means the end of the line; inside a character means its end.
func (w *Walker) Pos(off int) Position {
	off = max(0, min(off, w.t.s.Len()))
	l := w.t.lineOf(off)
	w.Line(int64(l))
	for w.i < len(w.text) && w.at+w.i < off {
		r, n := utf8.DecodeRune(w.text[w.i:])
		w.i += n
		w.col++
		if utf16.RuneLen(r) == 2 {
			w.col++
		}
	}
	return Position{Line: uint32(l), Character: uint32(w.col)}
}

// Range returns the positions of [start, end).
func (t *Text) Range(start, end int) Range { return Range{t.Pos(start), t.Pos(end)} }

// utf16Len counts b in UTF-16 units; each invalid UTF-8 byte counts as
// one (it is sent as U+FFFD).
func utf16Len(b []byte) int {
	n := 0
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if utf16.RuneLen(r) == 2 {
			n += 2
		} else {
			n++
		}
		b = b[size:]
	}
	return n
}

// extent returns how far text moves a position: the line breaks it holds
// and the UTF-16 length of its last line. The caller makes sure no CRLF
// pair is split at text's edges.
func extent(text []byte) (lines, lastLen int) {
	last := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\n':
			lines++
			last = i + 1
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			lines++
			last = i + 1
		}
	}
	return lines, utf16Len(text[last:])
}

// countLoneCR counts the CR bytes in [start, end) of s not followed by LF
// (the byte after end is looked at too).
func countLoneCR(s buffer.Snapshot, start, end int) int {
	start, end = max(start, 0), min(end, s.Len())
	if start >= end {
		return 0
	}
	stop := min(end+1, s.Len())
	b := s.Slice(start, stop)
	n := 0
	for i := 0; i < end-start; i++ {
		if b[i] == '\r' && (i+1 >= len(b) || b[i+1] != '\n') {
			n++
		}
	}
	return n
}

// TextOf returns the converter for s, finding out itself whether s holds
// a lone CR.
func TextOf(s buffer.Snapshot) *Text {
	return NewText(s, countLoneCR(s, 0, s.Len()) > 0)
}
