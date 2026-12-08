package buffer

import "testing"

func TestGraphemes(t *testing.T) {
	// "e" + combining acute, a family emoji, CRLF, a flag.
	text := "é👨‍👩‍👧\r\n🇩🇪x"
	s := NewString(text).Snapshot()
	var stops []int
	for off := 0; off < s.Len(); {
		off = s.NextGrapheme(off)
		stops = append(stops, off)
	}
	want := []int{3, 3 + 18, 3 + 18 + 2, 3 + 18 + 2 + 8, len(text)}
	if len(stops) != len(want) {
		t.Fatalf("stops %v, want %v", stops, want)
	}
	for i := range want {
		if stops[i] != want[i] {
			t.Fatalf("stops %v, want %v", stops, want)
		}
	}
	var back []int
	for off := s.Len(); off > 0; {
		off = s.PrevGrapheme(off)
		back = append(back, off)
	}
	wantBack := []int{3 + 18 + 2 + 8, 3 + 18 + 2, 3 + 18, 3, 0}
	for i := range wantBack {
		if back[i] != wantBack[i] {
			t.Fatalf("back %v, want %v", back, wantBack)
		}
	}
	// Between CR and LF.
	if got := s.PrevGrapheme(22); got != 21 {
		t.Fatal(got)
	}
	if got := s.NextGrapheme(22); got != 23 {
		t.Fatal(got)
	}
}

func TestWords(t *testing.T) {
	s := NewString("foo(bar)  baz\n  qux").Snapshot()
	var fwd []int
	for off := 0; off < s.Len(); {
		off = s.NextWord(off)
		fwd = append(fwd, off)
	}
	want := []int{3, 7, 13, 14, 19}
	if len(fwd) != len(want) {
		t.Fatalf("%v", fwd)
	}
	for i := range want {
		if fwd[i] != want[i] {
			t.Fatalf("%v, want %v", fwd, want)
		}
	}
	var back []int
	for off := s.Len(); off > 0; {
		off = s.PrevWord(off)
		back = append(back, off)
	}
	wantBack := []int{16, 14, 13, 10, 4, 0}
	for i := range wantBack {
		if i >= len(back) || back[i] != wantBack[i] {
			t.Fatalf("%v, want %v", back, wantBack)
		}
	}
	for _, c := range []struct{ off, a, b int }{
		{0, 0, 3}, {1, 0, 3}, {3, 0, 3}, {4, 4, 7}, {8, 8, 8}, {10, 10, 13}, {13, 10, 13}, {14, 14, 14},
	} {
		a, b := s.WordAt(c.off)
		if a != c.a || b != c.b {
			t.Errorf("WordAt(%d) = %d, %d, want %d, %d", c.off, a, b, c.a, c.b)
		}
	}
}

func TestColumn(t *testing.T) {
	s := NewString("a\tb漢字😀x\n\tz").Snapshot()
	cases := []struct{ off, col int }{
		{0, 0}, {1, 1}, {2, 4}, {3, 5}, {6, 7}, {9, 9}, {13, 11},
	}
	for _, c := range cases {
		if got := s.Column(c.off, 4); got != c.col {
			t.Errorf("Column(%d) = %d, want %d", c.off, got, c.col)
		}
		if got := s.OffsetAtColumn(0, c.col, 4); got != c.off {
			t.Errorf("OffsetAtColumn(%d) = %d, want %d", c.col, got, c.off)
		}
	}
	// Inside the tab: columns 1..3 round to the nearer edge.
	if s.OffsetAtColumn(0, 2, 4) != 1 || s.OffsetAtColumn(0, 3, 4) != 2 {
		t.Error("tab rounding")
	}
	if got := s.OffsetAtColumn(0, 99, 4); got != 14 {
		t.Error(got)
	}
	if got := s.Column(16, 0); got != 8 {
		t.Error(got)
	}
}
