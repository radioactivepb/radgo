package vt

import "testing"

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
