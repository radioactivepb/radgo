package vt

import (
	"strings"
	"testing"
)

// The text of OSC 66 (kitty's text sizing) is shown at the normal size.
func TestTextSizingShowsText(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"scale", "a\x1b]66;s=2;Title\ab", "aTitleb"},
		{"ST", "a\x1b]66;s=2;Title\x1b\\b", "aTitleb"},
		{"no metadata", "\x1b]66;;x;y\a", "x;y"},
		{"fraction", "x\x1b]66;n=1:d=2:w=1;10\a", "x10"},
		{"wide", "\x1b]66;w=2;日\ab", "日b"},
		{"controls", "\x1b]66;s=2;a\x7f\tb\u0085c\a", "abc"},
		{"bad UTF-8", "\x1b]66;s=2;a\xffb\a", "a\uFFFDb"},
		{"cut-off UTF-8", "\x1b]66;s=2;\xe6\x97b\xf0\x9f\a", "\uFFFDb\uFFFD"},
		{"mark", "e\x1b]66;s=2;\u0301x\a", "\u00e9x"},
		{"parts of nothing", "\x1b]66;x=0:y=0:c=0:r=0;ab\a", "ab"},
		{"w=1 with text", "\x1b]66;w=1;ab\a\x1b]66;w=1;  \a|", "ab  |"},
		{"line drawing", "\x1b(0q\x1b]66;s=2;q\aq", "─q─"},
		{"no text", "a\x1b]66;s=2\ab", "ab"},
		{"part", "a\x1b]66;s=2:w=1:y=1:r=1;A\ab", "ab"},
	} {
		s := NewScreen(20, 2, nil)
		s.Write([]byte(tt.in))
		var got strings.Builder
		for _, c := range s.Line(0) {
			if c.Width > 0 {
				got.WriteString(s.CellText(c))
			}
		}
		if g := strings.TrimRight(got.String(), " "); g != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, g, tt.want)
		}
	}
}

// The text wraps and takes the colours like any other.
func TestTextSizingPrints(t *testing.T) {
	s := NewScreen(4, 2, nil)
	s.Write([]byte("\x1b[31m\x1b]66;s=2;abcdef\a"))
	if c := s.Cell(1, 1); c.Rune != 'f' || c.Style.FG != Indexed(1) || !s.Cell(3, 0).Wrapped {
		t.Errorf("cell %+v, end of the first row %+v", c, s.Cell(3, 0))
	}
}

// Text in the sequence joins neither the character before nor the one after
// it: two halves of a flag stay two characters.
func TestTextSizingApart(t *testing.T) {
	const d, e = "\U0001F1E9", "\U0001F1EA"
	size := func(text string) string { return "\x1b]66;s=2;" + text + "\a" }
	for _, in := range []string{d + size(e), size(d) + e, size(d) + size(e)} {
		s := NewScreen(20, 2, nil)
		s.Write([]byte("\x1b[?2027h" + in))
		n := 0
		for _, c := range s.Line(0) {
			if t := s.CellText(c); c.Width > 0 && t != " " {
				n++
			}
		}
		if n != 2 {
			t.Errorf("%q: %d characters, want 2", in, n)
		}
	}
}

// A program that asks as the protocol says must not take sizes, or parts of
// characters, for supported: two cells mean yes for the first two, and one
// cell for the third. The last one is how libvaxis and OpenTUI ask.
func TestTextSizingDetection(t *testing.T) {
	for _, tt := range []struct {
		in  string
		yes int
	}{{"\x1b]66;w=2; \a", 2}, {"\x1b]66;s=2; \a", 2}, {"\x1b]66;w=2:c=1; \a", 1}, {"\x1b]66;w=1; \x1b\\", 1}} {
		for _, grapheme := range []bool{false, true} {
			s := NewScreen(20, 2, nil)
			s.SetGraphemeDefault(grapheme)
			s.Write([]byte("\r" + tt.in))
			if x, _ := s.Cursor(); x == tt.yes {
				t.Errorf("%q moved the cursor by %d: that says it is supported", tt.in, x)
			}
		}
	}
}
