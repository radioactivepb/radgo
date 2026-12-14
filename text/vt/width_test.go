package vt

import "testing"

// Characters of no width either join the cell before them or are dropped
// on purpose; none may vanish by accident.
func TestZeroWidthCharacters(t *testing.T) {
	tests := []struct {
		name, in string
		cells    []string // text of each cell from column 0, "" for the second half of a wide one
		cursor   int
	}{
		{"Hangul jamo compose a syllable", "\u1112\u1161\u11ab\u1100\u1173\u11af", []string{"한", "", "글", ""}, 4},
		{"trailing jamo joins a syllable", "\ud558\u11ab", []string{"한", ""}, 2},
		{"old jamo with no syllable stay a cluster", "\u1100\u119e", []string{"\u1100\u119e", ""}, 2},
		{"extended-B jamo join", "\u1100\u119e\ud7cb", []string{"\u1100\u119e\ud7cb", ""}, 2},
		{"zero width non-joiner is kept", "\u0645\u06cc\u200c\u062e", []string{"\u0645", "\u06cc\u200c", "\u062e"}, 3},
		{"zero width joiner is kept", "a\u200db", []string{"a\u200d", "b"}, 2},
		{"variation selector is kept", "\u2764\ufe0f", []string{"\u2764\ufe0f"}, 1},
		{"tag characters join the flag", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F",
			[]string{"\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", ""}, 2},
		{"zero width space is dropped", "a\u200bb", []string{"a", "b"}, 2},
		{"direction marks are dropped", "a\u200e\u200f\u202a\u202c\u2066\u2069b", []string{"a", "b"}, 2},
		{"byte order mark and word joiner are dropped", "\ufeff" + "a\u2060b", []string{"a", "b"}, 2},
		{"line separator is dropped", "a\u2028b", []string{"a", "b"}, 2},
		{"soft hyphen takes a cell", "a\u00adb", []string{"a", "\u00ad", "b"}, 3},
		{"Arabic number sign takes a cell", "\u0600\u0661", []string{"\u0600", "\u0661"}, 2},
		{"regional indicators take a cell each", "\U0001F1EF\U0001F1F5", []string{"\U0001F1EF", "\U0001F1F5"}, 2},
		{"spacing mark takes a cell", "\u0915\u093e", []string{"\u0915", "\u093e"}, 2},
		{"ambiguous width is narrow", "\u00a1\u2500\u25cf", []string{"\u00a1", "\u2500", "\u25cf"}, 3},
		{"wide", "\uff21\u4e16\U0001F600", []string{"\uff21", "", "\u4e16", "", "\U0001F600", ""}, 6},
	}
	for _, tt := range tests {
		s, _ := newTest(20, 2)
		feed(s, tt.in)
		for x, want := range tt.cells {
			c := s.Cell(x, 0)
			got := s.CellText(c)
			if c.Width == 0 {
				got = ""
			}
			if got != want {
				t.Errorf("%s: cell %d = %+q, want %+q", tt.name, x, got, want)
			}
		}
		if x, _ := s.Cursor(); x != tt.cursor {
			t.Errorf("%s: cursor at %d, want %d", tt.name, x, tt.cursor)
		}
	}
}

// Marks compose with the cell's character only in the order they arrive.
func TestCombineOrder(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "e\u0323\u0302"+"e\u0302\u0323"+"\u00ea\u0301"+"\u00ea\u0323")
	for x, want := range []string{"\u1ec7", "\u00ea\u0323", "\u1ebf", "\u00ea\u0323"} {
		if got := s.CellText(s.Cell(x, 0)); got != want {
			t.Errorf("cell %d = %+q, want %+q", x, got, want)
		}
	}
	if a, b := s.Cell(1, 0).Rune, s.Cell(3, 0).Rune; a != b || !IsCluster(a) {
		t.Errorf("the same cluster got ids %#x and %#x", a, b)
	}
}

// A cluster holds at most maxRunes runes; further marks are dropped.
func TestCombineLimit(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "q")
	for i := 1; i < maxRunes; i++ {
		feed(s, string(rune(0x0300+i)))
	}
	want := s.CellText(s.Cell(0, 0))
	if n := len([]rune(want)); n != maxRunes {
		t.Fatalf("cluster of %d runes, want %d", n, maxRunes)
	}
	feed(s, "\u0330\u0331")
	if got := s.CellText(s.Cell(0, 0)); got != want {
		t.Errorf("cluster grew to %+q", got)
	}
	expectCursor(t, s, 1, 0)
}

// Adding a mark allocates only when it makes a cluster not seen before.
func TestCombineDoesNotAllocate(t *testing.T) {
	s := NewScreen(10, 1, nil)
	q := s.combine('q', 0x0301)
	s.combine(q, 0x0323)
	allocs := testing.AllocsPerRun(100, func() {
		s.combine('e', 0x0301)
		s.combine(0x1100, 0x1161)
		s.combine(s.combine('q', 0x0301), 0x0323)
	})
	if allocs != 0 {
		t.Errorf("%v allocations", allocs)
	}
}
