package vt

import (
	"strings"
	"testing"
)

// Tests of wide characters and grapheme clusters meeting the line edge,
// cursor movement, erasing, inserting and deleting, in both counting
// modes ("unicode": mode 2027 on; "legacy": mode 2027 off).

const (
	keycap1  = "1" + vs16 + "⃣"
	sunVS15  = "☀" + vs15
	sunVS16  = "☀" + vs16
	cjk      = "世"
	wave     = "👋🏿"
	astro    = "🧑" + zwj + "🚀"
	polar    = "🐻" + zwj + "❄" + vs16
	scotland = "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"
)

// checkWideHalves fails when a wide cell lost one of its halves anywhere
// on the screen.
func checkWideHalves(t *testing.T, name string, s *Screen) {
	t.Helper()
	for y := 0; y < s.rows; y++ {
		line := s.Line(y)
		for x, c := range line {
			switch {
			case c.Width > 2,
				c.Width == 2 && (x+1 >= len(line) || line[x+1].Width != 0),
				c.Width == 0 && (x == 0 || line[x-1].Width != 2):
				t.Errorf("%s: line %d cell %d has width %d: %+q", name, y, x, c.Width, row(s, y))
				return
			}
		}
	}
}

// screenText is everything on the screen, as copying it would give.
func screenText(s *Screen) string {
	return strings.TrimRight(s.Text(Pos{s.FirstLine(), 0}, Pos{s.LastLine(), s.cols - 1}), "\n")
}

// Every kind of emoji sequence, CJK and marks: the cells each mode gives,
// where the cursor ends, and that copying gives the text back.
func TestClusterWidthsBothModes(t *testing.T) {
	tests := []struct {
		name, in        string
		unicode, legacy int    // cursor column after the text
		copied          string // what copying gives, when it is not in
	}{
		{"plain emoji", "😀", 2, 2, ""},
		{"VS16 on a text default", heart, 2, 1, ""},
		{"VS16 on an emoji default changes nothing", "😀" + vs16, 2, 2, ""},
		{"VS15 on an emoji default", "☔" + vs15, 1, 2, ""},
		{"VS15 on a text default", sunVS15, 1, 1, ""},
		{"VS16 sun", sunVS16, 2, 1, ""},
		{"keycap 1", keycap1, 2, 1, ""},
		{"keycap without VS16", "1⃣", 1, 1, ""},
		{"keycap #", "#" + vs16 + "⃣", 2, 1, ""},
		{"skin tone 1", "👍🏻", 2, 4, ""},
		{"skin tone 5", wave, 2, 4, ""},
		{"lone skin tone", "🏽", 2, 2, ""},
		{"family of four", "👨" + zwj + "👩" + zwj + "👧" + zwj + "👦", 2, 8, ""},
		{"astronaut", astro, 2, 4, ""},
		{"polar bear", polar, 2, 3, ""},
		{"flag", flagDE, 2, 2, ""},
		{"subdivision flag", scotland, 2, 2, ""},
		{"lone regional indicator", "🇯", 1, 1, ""},
		{"three regional indicators", "🇯🇵🇺", 3, 3, ""},
		{"CJK", cjk + "界", 4, 4, ""},
		{"fullwidth", "Ａ", 2, 2, ""},
		{"Hangul syllable from jamo", "\u1112\u1161\u11ab", 2, 2, "\ud55c"},
		{"combining acute", "e\u0301", 1, 1, "\u00e9"},
		{"two combining marks", "a\u0323\u0302", 1, 1, "\u1ead"},
		{"mark on CJK", cjk + "́", 2, 2, ""},
		{"Devanagari conjunct", "क्ष", 1, 2, ""},
		{"Thai with marks", "กำ", 1, 2, ""},
	}
	for _, tt := range tests {
		for _, mode := range []struct {
			on   bool
			want int
		}{{true, tt.unicode}, {false, tt.legacy}} {
			s, _ := newTest(20, 2)
			s.SetGraphemeDefault(mode.on)
			feed(s, tt.in+"|")
			name := tt.name + map[bool]string{true: " (unicode)", false: " (legacy)"}[mode.on]
			if x, _ := s.Cursor(); x != mode.want+1 {
				t.Errorf("%s: cursor at %d, want %d", name, x, mode.want+1)
			}
			if got := s.CellText(s.Cell(mode.want, 0)); got != "|" {
				t.Errorf("%s: %q where | should be, row %+q", name, got, row(s, 0))
			}
			if !mode.on && mode.want != wcswidth(tt.in) {
				t.Errorf("%s: legacy width %d is not wcswidth %d", name, mode.want, wcswidth(tt.in))
			}
			copied := tt.copied
			if copied == "" {
				copied = tt.in
			}
			if got := screenText(s); got != copied+"|" {
				t.Errorf("%s: copy gives %+q", name, got)
			}
			checkWideHalves(t, name, s)
		}
	}
}

// A wide character or cluster that does not fit before the edge goes to
// the next line whole, and the line it left is marked wrapped.
func TestWideClustersAtTheEdge(t *testing.T) {
	tests := []struct {
		name, in string
		on       bool
		first    []string // cells of line 0
		second   []string // cells of line 1
		cursor   int      // on line 1
	}{
		{"CJK", "abc" + cjk, false, []string{"a", "b", "c"}, []string{cjk, ""}, 2},
		{"CJK with 2027", "abc" + cjk, true, []string{"a", "b", "c"}, []string{cjk, ""}, 2},
		{"emoji", "abc😀", false, []string{"a", "b", "c"}, []string{"😀", ""}, 2},
		{"family with 2027", "abc" + family, true, []string{"a", "b", "c"}, []string{family, ""}, 2},
		{"family split by wcwidth", "ab" + family, false, []string{"a", "b", "👨" + zwj, ""}, []string{"👩" + zwj, "", "👧", ""}, 3},
		{"flag grows at the edge", "abc" + flagDE, true, []string{"a", "b", "c"}, []string{flagDE, ""}, 2},
		{"flag in legacy fits in two", "ab" + flagDE, false, []string{"a", "b", "🇩", "🇪"}, nil, 0},
		{"skin tone grows at the edge", "abc" + thumb, true, []string{"a", "b", "c"}, []string{thumb, ""}, 2},
		{"keycap grows at the edge", "abc" + keycap1, true, []string{"a", "b", "c"}, []string{keycap1, ""}, 2},
		{"VS16 fits at the edge", "ab" + heart, true, []string{"a", "b", heart, ""}, nil, 0},
		{"VS15 narrows at the edge", "ab☔" + vs15 + "x", true, []string{"a", "b", "☔" + vs15, "x"}, nil, 0},
	}
	for _, tt := range tests {
		s, _ := newTest(4, 3)
		s.SetGraphemeDefault(tt.on)
		feed(s, tt.in)
		if got := row(s, 0); strings.Join(got, "|") != strings.Join(tt.first, "|") {
			t.Errorf("%s: line 0 %+q, want %+q", tt.name, got, tt.first)
		}
		if tt.second != nil {
			checkRow(t, tt.name, s, 1, tt.second, tt.cursor)
			if !s.Cell(3, 0).Wrapped {
				t.Errorf("%s: line 0 not marked wrapped", tt.name)
			}
		}
		checkWideHalves(t, tt.name, s)
		if got := screenText(s); got != tt.in {
			t.Errorf("%s: copy gives %+q", tt.name, got)
		}
	}
}

// With autowrap off a wide character at the last column cannot move on:
// what is there stays whole, and a cluster that would grow stays narrow.
func TestWideAtTheEdgeWithoutAutowrap(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, _ := newTest(4, 2)
		s.SetGraphemeDefault(on)
		feed(s, "\x1b[?7labc"+cjk+cjk)
		checkWideHalves(t, "CJK", s)
		if _, y := s.Cursor(); y != 0 {
			t.Errorf("2027 %v: moved to line %d with autowrap off", on, y)
		}
		s, _ = newTest(4, 2)
		s.SetGraphemeDefault(on)
		feed(s, "\x1b[?7labc"+heart)
		checkWideHalves(t, "heart", s)
		if got := s.Cell(3, 0); s.CellText(got) != heart || got.Width != 1 {
			t.Errorf("2027 %v: last cell %q width %d, want a narrow heart", on, s.CellText(got), got.Width)
		}
	}
}

// Printing over either half of a wide cell blanks the other half, in
// either mode, and leaves no half-cell behind.
func TestOverwriteHalfOfWide(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, wide := range []string{cjk, "😀", family, flagDE, thumb, keycap1, heart} {
			if !on && (wide == family || wide == thumb || wide == flagDE || wide == keycap1 || wide == heart) {
				continue // not one cell group in legacy mode
			}
			for _, tt := range []struct {
				name  string
				seq   string
				cells []string
			}{
				{"first half", "\x1b[3D" + "x", []string{"x", " ", "|"}},
				{"second half", "\x1b[2D" + "x", []string{" ", "x", "|"}},
			} {
				s, _ := newTest(10, 1)
				s.SetGraphemeDefault(on)
				feed(s, wide+"|"+tt.seq)
				name := tt.name + " of " + wide
				if got := row(s, 0); strings.Join(got, "|") != strings.Join(tt.cells, "|") {
					t.Errorf("%s (2027 %v): %+q, want %+q", name, on, got, tt.cells)
				}
				checkWideHalves(t, name, s)
			}
		}
	}
}

// Erasing, inserting and deleting starting at the second half of a wide
// cell takes the whole wide cell with it.
func TestEditInsideWide(t *testing.T) {
	tests := []struct {
		name, seq string
		cells     []string
	}{
		{"ECH from the second half", "\x1b[4G\x1b[1X", []string{"a", "b", " ", " ", "c"}},
		{"ECH from the first half", "\x1b[3G\x1b[1X", []string{"a", "b", " ", " ", "c"}},
		{"EL from the second half", "\x1b[4G\x1b[K", []string{"a", "b", " "}},
		{"EL to the cursor at the first half", "\x1b[3G\x1b[1K", []string{" ", " ", " ", " ", "c"}},
		{"DCH from the second half", "\x1b[4G\x1b[P", []string{"a", "b", " ", "c"}},
		{"DCH from the first half", "\x1b[3G\x1b[P", []string{"a", "b", " ", "c"}},
		{"ICH at the second half", "\x1b[4G\x1b[@", []string{"a", "b", " ", " ", " ", "c"}},
		{"ICH at the first half", "\x1b[3G\x1b[@", []string{"a", "b", " ", "W", "", "c"}},
		{"insert mode at the second half", "\x1b[4G\x1b[4hx", []string{"a", "b", " ", "x", " ", "c"}},
	}
	for _, on := range []bool{false, true} {
		for _, wide := range []string{cjk, "😀", family, thumb} {
			if !on && (wide == family || wide == thumb) {
				continue
			}
			for _, tt := range tests {
				s, _ := newTest(10, 1)
				s.SetGraphemeDefault(on)
				feed(s, "ab"+wide+"c"+tt.seq)
				want := make([]string, len(tt.cells))
				for i, c := range tt.cells {
					if c == "W" {
						c = wide
					}
					want[i] = c
				}
				for len(want) > 0 && want[len(want)-1] == " " {
					want = want[:len(want)-1]
				}
				name := tt.name + " of " + wide
				if got := row(s, 0); strings.Join(got, "|") != strings.Join(want, "|") {
					t.Errorf("%s (2027 %v): %+q, want %+q", name, on, got, want)
				}
				checkWideHalves(t, name, s)
			}
		}
	}
}

// Cursor movement steps over cells, not clusters: CUB 1 from after a wide
// cluster lands on its second half, and backspacing over it the way a
// line editor does (cursor back by the width, erase to the end) clears it.
func TestBackspaceOverClusters(t *testing.T) {
	for _, tt := range []struct {
		in    string
		on    bool
		width int
	}{
		{family, true, 2}, {family, false, 6},
		{thumb, true, 2}, {thumb, false, 4},
		{heart, true, 2}, {heart, false, 1},
		{flagDE, true, 2}, {flagDE, false, 2},
		{cjk, true, 2}, {cjk, false, 2},
		{"é", true, 1}, {"é", false, 1},
	} {
		s, _ := newTest(20, 1)
		s.SetGraphemeDefault(tt.on)
		feed(s, "$ "+tt.in)
		if x, _ := s.Cursor(); x != 2+tt.width {
			t.Errorf("%+q (2027 %v): cursor at %d, want %d", tt.in, tt.on, x, 2+tt.width)
		}
		feed(s, strings.Repeat("\b", tt.width)+"\x1b[K")
		if got := row(s, 0); strings.Join(got, "") != "$" {
			t.Errorf("%+q (2027 %v): left %+q", tt.in, tt.on, got)
		}
		if x, _ := s.Cursor(); x != 2 {
			t.Errorf("%+q (2027 %v): cursor at %d after backspace, want 2", tt.in, tt.on, x)
		}
	}
}

// A program that prints a cluster in two writes gets the same cells as
// one that prints it whole: the parser's state crosses Write calls.
func TestClusterAcrossWrites(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, in := range []string{family, thumb, heart, flagDE, keycap1, polar, scotland} {
			whole, _ := newTest(10, 1)
			whole.SetGraphemeDefault(on)
			feed(whole, in+"x")
			split, _ := newTest(10, 1)
			split.SetGraphemeDefault(on)
			b := []byte(in + "x")
			for i := range b {
				split.Write(b[i : i+1])
			}
			if a, b := strings.Join(row(whole, 0), "|"), strings.Join(row(split, 0), "|"); a != b {
				t.Errorf("%+q (2027 %v): byte by byte %+q, whole %+q", in, on, b, a)
			}
		}
	}
}

// Wide clusters are rewrapped whole when the window narrows and widens.
func TestReflowKeepsClustersWhole(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, _ := newTest(10, 12)
		s.SetGraphemeDefault(on)
		text := "ab" + family + cjk + thumb + "c"
		feed(s, text)
		for _, cols := range []int{5, 3, 2, 7, 10} {
			s.Resize(cols, 12)
			checkWideHalves(t, "reflow", s)
			if got := screenText(s); got != text {
				t.Errorf("2027 %v at %d columns: copy gives %+q, want %+q", on, cols, got, text)
			}
		}
	}
}

// DECRQM 2027 tells a program what it will get in each configuration,
// and DECSET / DECRST work the same way whatever the default is.
func TestMode2027Report(t *testing.T) {
	for _, def := range []bool{false, true} {
		s, replies := newTest(20, 2)
		s.SetGraphemeDefault(def)
		state := map[bool]string{true: "1", false: "2"}
		query := func(want bool, what string) {
			t.Helper()
			*replies = (*replies)[:0]
			feed(s, "\x1b[?2027$p")
			if got, w := string(*replies), "\x1b[?2027;"+state[want]+"$y"; got != w {
				t.Errorf("default %v, %s: %q, want %q", def, what, got, w)
			}
		}
		query(def, "at start")
		feed(s, "\x1b[?2027h")
		query(true, "after DECSET")
		feed(s, "\x1b[?2027l")
		query(false, "after DECRST")
		feed(s, "\x1b[?2027h\x1b[!p")
		query(true, "DECSTR leaves it")
		feed(s, "\x1bc")
		query(def, "after RIS")
		// The shell integration at the prompt, then the command.
		feed(s, "\x1b[?2027r\x1b[?2027s\x1b[?2027l")
		query(false, "at the prompt")
		feed(s, "\x1b[?2027r")
		query(def, "for the command")
		// A program that turns 2027 on and exits without turning it off
		// does not leave the next prompt counting the wrong way.
		feed(s, "\x1b[?2027h")
		feed(s, "\x1b[?2027r\x1b[?2027s\x1b[?2027l")
		query(false, "prompt after a program left 2027 on")
		feed(s, "\x1b[?2027r")
		query(def, "next command after a program left 2027 on")
		// The alternate screen shares the mode.
		feed(s, "\x1b[?1049h\x1b[?2027h\x1b[?1049l")
		query(true, "set on the alternate screen")
	}
}

// XTSAVE and XTRESTORE of 2027 inside a program, as a full-screen editor
// may do, nest inside the shell integration's own save.
func TestMode2027SaveRestore(t *testing.T) {
	s, _ := newTest(20, 2)
	s.SetGraphemeDefault(true)
	feed(s, "\x1b[?2027s\x1b[?2027l") // a program saves and changes it
	if s.Modes().GraphemeCluster {
		t.Fatal("not off")
	}
	feed(s, "\x1b[?2027r")
	if !s.Modes().GraphemeCluster {
		t.Error("XTRESTORE did not bring 2027 back")
	}
	// XTRESTORE with nothing saved changes nothing.
	s2, _ := newTest(20, 2)
	s2.SetGraphemeDefault(true)
	feed(s2, "\x1b[?2027r")
	if !s2.Modes().GraphemeCluster {
		t.Error("XTRESTORE with nothing saved turned 2027 off")
	}
}

// Changing the mode in the middle of a line only changes what is printed
// after it: what is on the screen stays as it was laid out.
func TestModeSwitchMidLine(t *testing.T) {
	s, _ := newTest(20, 1)
	feed(s, thumb+"\x1b[?2027h"+thumb+"\x1b[?2027l"+thumb+"|")
	want := []string{"👍", "", "🏽", "", thumb, "", "👍", "", "🏽", "", "|"}
	checkRow(t, "switch", s, 0, want, 11)
	checkWideHalves(t, "switch", s)
}

// The cell a wide character left empty at the end of a line when it
// wrapped is a spacer, not text: copying skips it.
func TestWrapSpacer(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, _ := newTest(4, 2)
		s.SetGraphemeDefault(on)
		feed(s, "abc"+cjk)
		if c := s.Cell(3, 0); !c.Spacer() {
			t.Errorf("2027 %v: last cell %+v is not a spacer", on, c)
		}
		if s.Cell(0, 1).Spacer() || s.Cell(2, 0).Spacer() {
			t.Errorf("2027 %v: text cell reported as a spacer", on)
		}
	}
}
