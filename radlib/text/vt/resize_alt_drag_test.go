package vt

import "testing"

func TestAltDragWrappedEdge(t *testing.T) {
	s, _ := newTest(4, 3)
	feed(s, "\x1b[?1049habcde")
	if !wrappedLine(s.Line(0)) {
		t.Fatal("fixture did not wrap")
	}
	for _, size := range [][2]int{{7, 5}, {4, 3}, {6, 4}, {4, 3}} {
		s.Resize(size[0], size[1])
		checkGrid(t, s)
		if wrappedLine(s.Line(0)) {
			t.Fatal("old wrap returned after shrinking")
		}
	}
	expect(t, s, "abcd\ne\n")
}

func TestAltDragTrack(t *testing.T) {
	for _, cols := range []int{6, 8, 10} {
		s, _ := newTest(8, 5)
		s.SetScrollback(20)
		feed(s, "abcdefghIJKL\r\nB\r\nC")
		feed(s, "\x1b[?1049h\x1b[HA\r\nB\r\nC\r\nD\r\nE")
		d := s.ViewToPos(0, 3, 0)
		e := s.ViewToPos(0, 4, 0)
		s.Resize(cols, 3, &d, &e)
		checkGrid(t, s)
		expect(t, s, "C\nD\nE")
		if y, z := s.PosToView(d, 0), s.PosToView(e, 0); y != 1 || z != 2 {
			t.Errorf("width %d: D and E tracked to %d and %d, want 1 and 2", cols, y, z)
		}
	}
}
