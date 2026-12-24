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

// A program that asks as the protocol says must not take sizes, or parts of
// characters, for supported: two cells mean yes for the first two, and one
// cell for the last.
func TestTextSizingDetection(t *testing.T) {
	for _, tt := range []struct {
		in  string
		yes int
	}{{"\x1b]66;w=2; \a", 2}, {"\x1b]66;s=2; \a", 2}, {"\x1b]66;w=2:c=1; \a", 1}} {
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
