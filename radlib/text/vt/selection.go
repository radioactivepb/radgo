package vt

import "strings"

// DefaultWordSeparators end a word for double-click selection and copy
// mode's word motions, besides spaces. Paths, URLs and option names
// (--foo=bar, a.b/c:1) stay whole.
const DefaultWordSeparators = "\t\"'`()[]{}<>|;,"

// SetWordSeparators sets the characters, besides space, that end a word
// for WordAt and IsWordAt; "" restores DefaultWordSeparators.
func (s *Screen) SetWordSeparators(sep string) { s.wordSep = sep }

func (s *Screen) isWordRune(r rune) bool {
	sep := s.wordSep
	if sep == "" {
		sep = DefaultWordSeparators
	}
	if isSized(r) {
		r = s.Base(r)
	}
	return r != ' ' && r != 0 && !strings.ContainsRune(sep, r)
}

// IsWordAt reports whether the cell at p belongs to a word (the right
// half of a wide character does when its left half does). So does the blank
// that a wide character left at the end of a row, when a word goes on over
// it.
func (s *Screen) IsWordAt(p Pos) bool {
	line := s.AbsLine(p.Line)
	if p.Col < 0 || p.Col >= len(line) {
		return false
	}
	if p.Col > 0 && p.Col == len(line)-1 && isSpacer(line[p.Col]) {
		return s.wordCell(line, p.Col-1) && p.Line < s.LastLine() && s.wordCell(s.AbsLine(p.Line+1), 0)
	}
	return s.wordCell(line, p.Col)
}

// wordCell is IsWordAt for column x of line, but for a spacer.
func (s *Screen) wordCell(line []Cell, x int) bool {
	c := line[x]
	if c.Width == 0 && x > 0 {
		c = line[x-1]
	}
	return s.isWordRune(c.Rune)
}

// RectText returns the text of the block between columns a.Col and b.Col
// on lines a.Line to b.Line (either corner first), one line per row with
// trailing spaces cut: a rectangular selection.
func (s *Screen) RectText(a, b Pos) string {
	if b.Line < a.Line {
		a.Line, b.Line = b.Line, a.Line
	}
	c0, c1 := min(a.Col, b.Col), max(a.Col, b.Col)
	var out strings.Builder
	for n := a.Line; n <= b.Line; n++ {
		line := s.AbsLine(n)
		var l strings.Builder
		for x := max(c0, 0); x <= c1 && x < len(line); x++ {
			c := line[x]
			switch {
			case c.Width == 0 && x == c0 && x > 0:
				l.WriteByte(' ') // the right half of a wide character cut off
			case c.Width == 0 || c.Rune == 0:
				if c.Rune == 0 && c.Width != 0 {
					l.WriteByte(' ')
				}
			case IsCluster(c.Rune):
				l.WriteString(s.ClusterText(c.Rune))
			default:
				l.WriteRune(c.Rune)
			}
		}
		out.WriteString(strings.TrimRight(l.String(), " "))
		if n != b.Line {
			out.WriteByte('\n')
		}
	}
	return out.String()
}
