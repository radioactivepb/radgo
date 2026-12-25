package vt

import (
	"strings"
	"testing"
)

func TestWordSeparators(t *testing.T) {
	s := NewScreen(40, 3, nil)
	s.Write([]byte("cat a/b.txt:12 x=y"))
	line := s.ViewToPos(0, 0, 0).Line
	a, b := s.WordAt(Pos{Line: line, Col: 5})
	if a.Col != 4 || b.Col != 13 {
		t.Errorf("default: %d-%d", a.Col, b.Col)
	}
	s.SetWordSeparators("/:=")
	a, b = s.WordAt(Pos{Line: line, Col: 7})
	if a.Col != 6 || b.Col != 10 {
		t.Errorf("custom: %d-%d", a.Col, b.Col)
	}
	if s.IsWordAt(Pos{Line: line, Col: 5}) {
		t.Error("/ is a separator now")
	}
}

func TestRectText(t *testing.T) {
	s := NewScreen(20, 4, nil)
	s.Write([]byte("abcdef\r\n12\r\nwxyz世界"))
	top := s.ViewToPos(0, 0, 0).Line
	got := s.RectText(Pos{Line: top + 2, Col: 4}, Pos{Line: top, Col: 1})
	if want := "bcde\n2\nxyz世"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// wordIs checks WordAt and IsWordAt on every cell from a to b: all give
// the word a..b.
func wordIs(t *testing.T, s *Screen, a, b Pos) {
	t.Helper()
	for p := a; !b.Less(p); {
		if x, y := s.WordAt(p); x != a || y != b {
			t.Errorf("WordAt(%v) = %v %v, want %v %v", p, x, y, a, b)
		}
		if !s.IsWordAt(p) {
			t.Errorf("IsWordAt(%v) = false", p)
		}
		if p.Col++; p.Col >= len(s.AbsLine(p.Line)) {
			p = Pos{Line: p.Line + 1}
		}
	}
}

func TestWordAtWrapped(t *testing.T) {
	s := NewScreen(10, 4, nil)
	s.Write([]byte("aaa abcdefghijkl bbb"))
	top := s.FirstLine()
	a, b := Pos{top, 4}, Pos{top + 1, 5}
	wordIs(t, s, a, b)
	if got := s.Text(a, b); got != "abcdefghijkl" {
		t.Errorf("text %q", got)
	}
	for _, p := range []Pos{{top, 3}, {top + 1, 6}} { // the spaces around it
		if x, y := s.WordAt(p); x != p || y != p {
			t.Errorf("WordAt(%v) on a blank = %v %v", p, x, y)
		}
	}
	wordIs(t, s, Pos{top + 1, 7}, Pos{top + 1, 9})

	// A separator at the end of a row or the start of the next one stops
	// it, and so does a row that did not wrap.
	s = NewScreen(4, 4, nil)
	s.Write([]byte("abc|def\r\nghij\r\nk"))
	top = s.FirstLine()
	wordIs(t, s, Pos{top, 0}, Pos{top, 2})
	wordIs(t, s, Pos{top + 1, 0}, Pos{top + 1, 2})
	wordIs(t, s, Pos{top + 2, 0}, Pos{top + 2, 3})
	wordIs(t, s, Pos{top + 3, 0}, Pos{top + 3, 0})
	s = NewScreen(4, 4, nil)
	s.Write([]byte("abcd|efg"))
	top = s.FirstLine()
	wordIs(t, s, Pos{top, 0}, Pos{top, 3})
	wordIs(t, s, Pos{top + 1, 1}, Pos{top + 1, 3})

	// A word that fills whole rows.
	s = NewScreen(4, 5, nil)
	s.Write([]byte("abcdefghijkl mn"))
	top = s.FirstLine()
	wordIs(t, s, Pos{top, 0}, Pos{top + 2, 3})
}

func TestWordAtWrappedWide(t *testing.T) {
	// 界 does not fit at the end of the first row and leaves a blank there,
	// which the word goes over.
	s := NewScreen(6, 4, nil)
	s.Write([]byte("x abc界de"))
	top := s.FirstLine()
	wordIs(t, s, Pos{top, 2}, Pos{top + 1, 3})
	if got := s.Text(s.WordAt(Pos{top, 5})); got != "abc界de" {
		t.Errorf("text %q", got)
	}
	// A wide character that ends a row, and one that starts the next.
	s = NewScreen(4, 4, nil)
	s.Write([]byte("ab界世c d"))
	top = s.FirstLine()
	wordIs(t, s, Pos{top, 0}, Pos{top + 1, 2})

	// The blank is not part of a word that does not go on over it.
	for _, in := range []string{"ab 界", "abc界"} {
		s = NewScreen(4, 4, nil)
		if in == "abc界" {
			s.SetWordSeparators("界")
		}
		s.Write([]byte(in))
		p := Pos{s.FirstLine(), 3}
		if a, b := s.WordAt(p); a != p || b != p || s.IsWordAt(p) {
			t.Errorf("%q: the blank is in word %v %v", in, a, b)
		}
	}

	// Neither half of a wide separator is part of a word.
	s = NewScreen(5, 4, nil)
	s.SetWordSeparators("、")
	s.Write([]byte("ab、cdef、g"))
	top = s.FirstLine()
	wordIs(t, s, Pos{top, 0}, Pos{top, 1})
	wordIs(t, s, Pos{top, 4}, Pos{top + 1, 2})
	for _, p := range []Pos{{top, 2}, {top, 3}, {top + 1, 3}, {top + 1, 4}} {
		if a, b := s.WordAt(p); a != p || b != p || s.IsWordAt(p) {
			t.Errorf("separator half %v: %v %v", p, a, b)
		}
	}
}

func TestWordAtWrappedScrollback(t *testing.T) {
	s := NewScreen(4, 2, &Options{Scrollback: 100})
	s.Write([]byte("z abcdefghijklmnop q"))
	check := func(what string) {
		t.Helper()
		first, last := s.FirstLine(), s.LastLine()
		a, b := s.WordAt(Pos{first + 1, 0})
		if got := s.Text(a, b); got != "abcdefghijklmnop" {
			t.Errorf("%s: %q", what, got)
		}
		wordIs(t, s, a, b)
		if a.Line < first || b.Line > last {
			t.Errorf("%s: %v %v outside %d..%d", what, a, b, first, last)
		}
	}
	check("written")
	s.Resize(3, 2)
	check("narrower")
	s.Resize(7, 2)
	check("wider")

	// The oldest rows of the word are gone.
	s = NewScreen(4, 2, &Options{Scrollback: 2})
	s.Write([]byte("abcdefghijklmnopqrs"))
	first := s.FirstLine()
	wordIs(t, s, Pos{first, 0}, Pos{s.LastLine(), 2})

	// The alternate screen does not go on from the history.
	s = NewScreen(4, 2, &Options{Scrollback: 10})
	s.Write([]byte("abcdefghij\x1b[?1049h\x1b[Hklmnop"))
	first = s.FirstLine()
	wordIs(t, s, Pos{first, 0}, Pos{first + 1, 1})
}

func TestWordAtRowLimit(t *testing.T) {
	s := NewScreen(2, 2, &Options{Scrollback: 3 * wordRows})
	s.Write([]byte(strings.Repeat("ab", 3*wordRows)))
	first, last := s.FirstLine(), s.LastLine()
	for _, c := range []struct{ at, from, to int64 }{
		{first, first, first + wordRows},
		{first + wordRows + 7, first + 7, first + 2*wordRows + 7},
		{last, last - wordRows, last},
	} {
		a, b := s.WordAt(Pos{c.at, 1})
		if want := (Pos{c.from, 0}); a != want {
			t.Errorf("row %d: start %v, want %v", c.at, a, want)
		}
		if want := (Pos{c.to, 1}); b != want {
			t.Errorf("row %d: end %v, want %v", c.at, b, want)
		}
	}
}
