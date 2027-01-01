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

// Image anchors and tracked text must follow the same alternate row.
// Shrinking can also scroll the hidden primary, changing the line base.
func TestAltDragImages(t *testing.T) {
	for _, cols := range []int{6, 8, 10} {
		for _, primary := range []string{"", "a\r\nb\r\nc\r\nd\r\ne"} {
			s, _ := newGfxScreen(8, 5)
			s.SetScrollback(20)
			feed(s, primary+"\x1b[?1049h\x1b[HA\r\nB\r\nC\r\nD")
			feed(s, "\x1b_Ga=T,C=1,i=1,f=32,s=1,v=1;/////w==\x1b\\\r\nE")
			d := s.ViewToPos(1, 3, 0)
			s.Resize(cols, 3, &d)
			if v := s.Images(0); len(v) != 1 || v[0].Row != 1 || v[0].Row != s.PosToView(d, 0) {
				t.Errorf("width %d, primary %q: images %v, want image beside D on row 1", cols, primary, v)
			}
		}
	}
}

func TestAltDragClipsImages(t *testing.T) {
	s, _ := newGfxScreen(8, 5)
	feed(s, "\x1b[?1049h\x1b[H\x1b_Ga=T,C=1,i=1,f=32,s=1,v=1,r=3;/////w==\x1b\\\x1b[5;1H")
	s.Resize(8, 3)
	if v := s.Images(0); len(v) != 1 || v[0].Row != -2 {
		t.Fatalf("partially visible image: got %v, want row -2", v)
	}
	s.Resize(8, 2)
	s.Resize(8, 5)
	if len(s.gfx.placements) != 0 {
		t.Fatal("a discarded image returned after growth")
	}
}
