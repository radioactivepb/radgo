package vt

import (
	"strings"
	"testing"
)

// Escape-sequence conformance cases in the spirit of vttest and esctest:
// each feeds bytes to a fresh screen and checks the whole text grid and
// the cursor. Expectations follow xterm.

// grid is the screen's text, rows joined by "|", trailing spaces trimmed.
func grid(s *Screen) string { return strings.ReplaceAll(text(s), "\n", "|") }

// checkWide fails if a wide character's two halves don't belong together:
// every Width 2 cell must be followed by a Width 0 spacer and every spacer
// preceded by a Width 2 cell.
func checkWide(t *testing.T, s *Screen) {
	t.Helper()
	for y := 0; y < s.rows; y++ {
		l := s.Line(y)
		for x, c := range l {
			switch c.Width {
			case 2:
				if x+1 >= len(l) || l[x+1].Width != 0 {
					t.Errorf("row %d col %d: wide %q without its spacer", y, x, c.Rune)
				}
			case 0:
				if x == 0 || l[x-1].Width != 2 {
					t.Errorf("row %d col %d: orphan spacer", y, x)
				}
			}
		}
	}
}

const lines4 = "1\r\n2\r\n3\r\n4"

var conformance = []struct {
	name       string
	cols, rows int
	in         string
	want       string
	x, y       int
}{
	// Cursor movement.
	{"CUP", 10, 4, "\x1b[2;3HX", "|  X||", 3, 1},
	{"CUP clamps", 10, 4, "\x1b[99;99HX", "|||         X", 9, 3},
	{"CUP empty params", 10, 4, "ab\x1b[;HX", "Xb|||", 1, 0},
	{"CUP zero params", 10, 4, "ab\x1b[0;0HX", "Xb|||", 1, 0},
	{"HVP", 10, 4, "\x1b[3;2fX", "||" + " X|", 2, 2},
	{"CUU stops at the top", 10, 4, "\x1b[3;1H\x1b[10AX", "X|||", 1, 0},
	{"CUU default 1", 10, 4, "\x1b[3;1H\x1b[AX", "|X||", 1, 1},
	{"CUD stops at the bottom", 10, 4, "\x1b[10BX", "|||X", 1, 3},
	{"CUF and CUB", 10, 4, "\x1b[5CX\x1b[3DY", "   Y X|||", 4, 0},
	{"CUF stops at the edge", 10, 4, "\x1b[50CX", "         X|||", 9, 0},
	{"CUB stops at the edge", 10, 4, "ab\x1b[50DX", "Xb|||", 1, 0},
	{"CNL and CPL", 10, 4, "ab\x1b[2Ec\x1b[1Fd", "ab|d|c|", 1, 1},
	{"CHA", 10, 4, "abcdef\x1b[3GX", "abXdef|||", 3, 0},
	{"HPA", 10, 4, "abcdef\x1b[2`X", "aXcdef|||", 2, 0},
	{"VPA keeps the column", 10, 4, "ab\x1b[3dX", "ab||  X|", 3, 2},
	{"HPR and VPR", 10, 4, "\x1b[2aX\x1b[1eY", "  X|   Y||", 4, 1},
	{"IND", 10, 4, "ab\x1bDc", "ab|  c||", 3, 1},
	{"NEL", 10, 4, "ab\x1bEc", "ab|c||", 1, 1},
	{"CR LF BS", 10, 4, "abc\b\bX\r\nY", "aXc|Y||", 1, 1},
	{"BS stops at col 0", 10, 4, "\b\bX", "X|||", 1, 0},
	{"REP", 10, 4, "ab\x1b[3b", "abbbb|||", 5, 0},

	// Origin mode and margins.
	{"DECOM homes to the region", 10, 4, "\x1b[2;3r\x1b[?6h\x1b[HX", "|X||", 1, 1},
	{"DECOM CUP clamps to the region", 10, 4, "\x1b[2;3r\x1b[?6h\x1b[9;1HX", "||X|", 1, 2},
	{"DECOM CUU stops at the margin", 10, 4, "\x1b[2;3r\x1b[?6h\x1b[2;1H\x1b[5AX", "|X||", 1, 1},
	{"CUU inside the region stops at its top", 10, 4, "\x1b[2;3r\x1b[3;1H\x1b[5AX", "|X||", 1, 1},
	{"CUD inside the region stops at its bottom", 10, 4, "\x1b[2;3r\x1b[2;1H\x1b[5BX", "||X|", 1, 2},
	{"CUD below the region goes to the screen bottom", 10, 4, "\x1b[1;2r\x1b[3;1H\x1b[5BX", "|||X", 1, 3},
	{"DECSTBM homes the cursor", 10, 4, "ab\x1b[2;3rX", "Xb|||", 1, 0},
	{"DECOM reset homes the cursor", 10, 4, "\x1b[2;3r\x1b[?6h\x1b[?6lX", "X|||", 1, 0},
	{"DECSTBM with bottom <= top is ignored", 10, 4, lines4 + "\x1b[3;2r\x1b[4;1H\n", "2|3|4|", 0, 3},
	{"DECSTBM bad bottom is clamped", 10, 4, lines4 + "\x1b[2;99r\x1b[4;1H\n", "1|3|4|", 0, 3},

	// Scrolling regions.
	{"LF at the bottom margin scrolls the region", 10, 4, lines4 + "\x1b[2;3r\x1b[3;1H\n", "1|3||4", 0, 2},
	{"LF below the region does not scroll", 10, 4, lines4 + "\x1b[1;2r\x1b[4;1H\n", "1|2|3|4", 0, 3},
	{"RI at the top margin scrolls down", 10, 4, lines4 + "\x1b[2;3r\x1b[2;1H\x1bM", "1||2|4", 0, 1},
	{"RI at the screen top", 10, 4, lines4 + "\x1b[H\x1bM", "|1|2|3", 0, 0},
	{"IL in the region", 10, 4, lines4 + "\x1b[2;3r\x1b[2;1H\x1b[L", "1||2|4", 0, 1},
	{"IL moves to column 0", 10, 4, "abc\x1b[3D\x1b[2C\x1b[L", "|abc||", 0, 0},
	{"IL count past the region", 10, 4, lines4 + "\x1b[2;3r\x1b[2;1H\x1b[9L", "1|||4", 0, 1},
	{"IL outside the region is ignored", 10, 4, lines4 + "\x1b[2;3r\x1b[4;1H\x1b[L", "1|2|3|4", 0, 3},
	{"DL in the region", 10, 4, lines4 + "\x1b[2;3r\x1b[2;1H\x1b[M", "1|3||4", 0, 1},
	{"DL count past the region", 10, 4, lines4 + "\x1b[2;3r\x1b[2;1H\x1b[9M", "1|||4", 0, 1},
	{"DL outside the region is ignored", 10, 4, lines4 + "\x1b[2;3r\x1b[1;1H\x1b[M", "1|2|3|4", 0, 0},
	{"SU scrolls the region", 10, 4, lines4 + "\x1b[2;3r\x1b[S", "1|3||4", 0, 0},
	{"SD scrolls the region", 10, 4, lines4 + "\x1b[2;3r\x1b[T", "1||2|4", 0, 0},
	{"SU count past the region", 10, 4, lines4 + "\x1b[2;3r\x1b[9S", "1|||4", 0, 0},
	{"SD count past the region", 10, 4, lines4 + "\x1b[2;3r\x1b[9T", "1|||4", 0, 0},
	{"SU whole screen", 10, 4, lines4 + "\x1b[2S", "3|4||", 1, 3},

	// Tab stops.
	{"default tab stops", 10, 4, "\tX", "        X|||", 9, 0},
	{"tab stops at the last column", 10, 4, "\t\t\tX", "         X|||", 9, 0},
	{"HTS after TBC 3", 10, 4, "\x1b[3g\x1b[4G\x1bH\r\tX", "   X|||", 4, 0},
	{"TBC 0 clears one stop", 10, 4, "\x1b[9G\x1b[g\r\tX", "         X|||", 9, 0},
	{"CHT", 20, 2, "\x1b[2IX", "                X|", 17, 0},
	{"CBT", 20, 2, "\x1b[20G\x1b[ZX", "                X|", 17, 0},
	{"CBT twice", 20, 2, "\x1b[20G\x1b[2ZX", "        X|", 9, 0},
	{"CBT stops at col 0", 20, 2, "ab\x1b[5ZX", "Xb|", 1, 0},

	// Autowrap and the pending-wrap state.
	{"wrap after the last column", 5, 3, "abcdeX", "abcde|X|", 1, 1},
	{"pending wrap keeps the cursor on the last column", 5, 3, "abcde", "abcde||", 4, 0},
	{"CR cancels a pending wrap", 5, 3, "abcde\rX", "Xbcde||", 1, 0},
	{"CUB from a pending wrap", 5, 3, "abcde\x1b[DX", "abcXe||", 4, 0},
	{"BS from a pending wrap", 5, 3, "abcde\bX", "abcXe||", 4, 0},
	{"CUP cancels a pending wrap", 5, 3, "abcde\x1b[1;5HX", "abcdX||", 4, 0},
	{"DECAWM off overwrites the last column", 5, 3, "\x1b[?7labcdefg", "abcdg||", 4, 0},
	{"DECAWM on again", 5, 3, "\x1b[?7l\x1b[?7habcdefg", "abcde|fg|", 2, 1},
	{"pending wrap at the bottom scrolls", 3, 2, "abcdefg", "def|g", 1, 1},
	{"wrap inside a region scrolls the region", 3, 3, "x\x1b[1;2rabcdefg", "def|g|", 1, 1},

	// Insert and delete characters, wide characters.
	{"ICH", 10, 2, "abcdef\x1b[1;3H\x1b[2@", "ab  cdef|", 2, 0},
	{"ICH pushes off the end", 5, 2, "abcde\x1b[1;1H\x1b[2@", "  abc|", 0, 0},
	{"ICH count past the end", 5, 2, "abcde\x1b[1;2H\x1b[99@", "a|", 1, 0},
	{"DCH", 10, 2, "abcdef\x1b[1;2H\x1b[2P", "adef|", 1, 0},
	{"DCH count past the end", 10, 2, "abcdef\x1b[1;2H\x1b[99P", "a|", 1, 0},
	{"ECH", 10, 2, "abcdef\x1b[1;2H\x1b[3X", "a   ef|", 1, 0},
	{"ECH past the end", 10, 2, "abcdef\x1b[1;5H\x1b[99X", "abcd|", 4, 0},
	{"wide character", 10, 2, "a中b", "a中b|", 4, 0},
	{"wide character wraps whole", 5, 2, "abcd中", "abcd|中", 2, 1},
	{"overwriting the right half of a wide char", 10, 2, "中\x1b[1;2HX", " X|", 2, 0},
	{"overwriting the left half of a wide char", 10, 2, "中\x1b[1;1HX", "X|", 1, 0},
	{"DCH on a wide char", 10, 2, "a中b\x1b[1;2H\x1b[P", "", -1, -1},
	{"DCH on a wide char's spacer", 10, 2, "a中b\x1b[1;3H\x1b[P", "", -1, -1},
	{"ICH inside a wide char", 10, 2, "中文\x1b[1;2H\x1b[@", "", -1, -1},
	{"ECH over half a wide char", 10, 2, "中文\x1b[1;2H\x1b[2X", "", -1, -1},
	{"EL from the middle of a wide char", 10, 2, "中文\x1b[1;2H\x1b[K", "", -1, -1},

	// Erasing.
	{"EL 0", 10, 2, "abcdef\x1b[1;3H\x1b[K", "ab|", 2, 0},
	{"EL 1", 10, 2, "abcdef\x1b[1;3H\x1b[1K", "   def|", 2, 0},
	{"EL 2", 10, 2, "abcdef\x1b[1;3H\x1b[2K", "|", 2, 0},
	{"EL from a pending wrap", 5, 2, "abcde\x1b[K", "abcd|", 4, 0},
	{"ED 0", 10, 4, "1\r\n2\r\n3\x1b[2;1H\x1b[J", "1|||", 0, 1},
	{"ED 1", 10, 4, "11\r\n22\r\n33\x1b[2;1H\x1b[1J", "| 2|33|", 0, 1},
	{"ED 2 keeps the cursor", 10, 4, "1\r\n2\x1b[2J", "|||", 1, 1},
	{"ED 3 keeps the screen", 10, 4, "1\r\n2\x1b[3J", "1|2||", 1, 1},
	{"DECALN", 4, 2, "ab\x1b#8", "EEEE|EEEE", 0, 0},

	// Save and restore.
	{"DECSC/DECRC position", 10, 4, "\x1b[2;3H\x1b7\x1b[H\x1b8X", "|  X||", 3, 1},
	{"SCOSC/SCORC position", 10, 4, "\x1b[2;3H\x1b[s\x1b[H\x1b[uX", "|  X||", 3, 1},
	{"DECRC restores origin mode", 10, 4, "\x1b[2;3r\x1b[?6h\x1b7\x1b[?6l\x1b8\x1b[HX", "|X||", 1, 1},
	{"DECRC restores the character set", 10, 2, "\x1b(0\x1b7\x1b(B\x1b8q", "─|", 1, 0},
	{"DECRC without DECSC goes home", 10, 4, "\x1b[3;3H\x1b8X", "X|||", 1, 0},
	{"DECRC restores a pending wrap position", 5, 2, "abcde\x1b7\x1b[H\x1b8X", "abcde|X", 1, 1},

	// Character sets.
	{"SO/SI switch to G1 and back", 10, 2, "\x1b)0\x0eqx\x0fqx", "─│qx|", 4, 0},
	{"G0 line drawing", 10, 2, "\x1b(0lqk\x1b(B", "┌─┐|", 3, 0},

	// Reset.
	{"RIS clears and homes", 10, 4, "ab\r\ncd\x1bcX", "X|||", 1, 0},
	{"RIS resets the margins", 10, 4, "\x1b[2;3r\x1bc" + lines4 + "\n", "2|3|4|", 1, 3},
	{"RIS resets autowrap", 5, 2, "\x1b[?7l\x1bcabcdefg", "abcde|fg", 2, 1},
	{"RIS resets tab stops", 10, 2, "\x1b[3g\x1bc\tX", "        X|", 9, 0},
	{"RIS resets the character set", 10, 2, "\x1b(0\x1bcq", "q|", 1, 0},
	{"RIS resets origin mode", 10, 4, "\x1b[2;3r\x1b[?6h\x1bc\x1b[HX", "X|||", 1, 0},
	{"DECSTR soft reset keeps the screen", 10, 4, "ab\x1b[2;3r\x1b[?6h\x1b[!p\x1b[HX", "Xb|||", 1, 0},
}

// conformanceBugs are cases RadTerm is known to get wrong; they are
// skipped until fixed (see the backlog).
var conformanceBugs = map[string]string{}

func TestConformance(t *testing.T) {
	for _, c := range conformance {
		t.Run(c.name, func(t *testing.T) {
			if bug := conformanceBugs[c.name]; bug != "" {
				t.Skip("known bug: " + bug)
			}
			s, _ := newTest(c.cols, c.rows)
			feed(s, c.in)
			checkWide(t, s)
			if c.x < 0 {
				return // only the wide character invariant
			}
			if got := grid(s); got != c.want {
				t.Errorf("input %q\n got: %q\nwant: %q", c.in, got, c.want)
			}
			if x, y := s.Cursor(); x != c.x || y != c.y {
				t.Errorf("input %q: cursor %d,%d, want %d,%d", c.in, x, y, c.x, c.y)
			}
		})
	}
}

func TestWrapFlag(t *testing.T) {
	s, _ := newTest(5, 3)
	feed(s, "abcdefg\r\nhi")
	if !s.Line(0)[4].Wrapped {
		t.Error("a line that wrapped is not marked")
	}
	if s.Line(1)[4].Wrapped {
		t.Error("a line ended by CR LF is marked as wrapped")
	}
}

// Erasing with a background colour set fills with that colour (bce), as
// xterm does with the default terminfo.
func TestBackgroundColourErase(t *testing.T) {
	ref, _ := newTest(4, 1)
	feed(ref, "\x1b[41mX")
	red := ref.Cell(0, 0).Style.BG
	for _, c := range []struct {
		name   string
		in     string
		cells  [][2]int // cells that must be red
		plains [][2]int // cells that must keep the default background
	}{
		{"EL", "abcdef\x1b[1;3H\x1b[41m\x1b[K", [][2]int{{2, 0}, {9, 0}}, [][2]int{{1, 0}, {0, 1}}},
		{"EL 1", "abcdef\x1b[1;3H\x1b[41m\x1b[1K", [][2]int{{0, 0}, {2, 0}}, [][2]int{{3, 0}}},
		{"ED", "\x1b[2;1H\x1b[41m\x1b[J", [][2]int{{0, 1}, {9, 3}}, [][2]int{{0, 0}}},
		{"ED 2", "\x1b[41m\x1b[2J", [][2]int{{0, 0}, {9, 3}}, nil},
		{"ECH", "abc\x1b[1;1H\x1b[41m\x1b[2X", [][2]int{{0, 0}, {1, 0}}, [][2]int{{2, 0}}},
		{"IL", "\x1b[41m\x1b[L", [][2]int{{0, 0}, {9, 0}}, [][2]int{{0, 1}}},
		{"ICH", "abc\x1b[1;1H\x1b[41m\x1b[@", [][2]int{{0, 0}}, [][2]int{{1, 0}}},
		{"DCH", "abc\x1b[1;1H\x1b[41m\x1b[P", [][2]int{{9, 0}}, [][2]int{{0, 0}}},
		{"scroll", "\x1b[41m\x1b[4;1H\n", [][2]int{{0, 3}, {9, 3}}, [][2]int{{0, 2}}},
	} {
		s, _ := newTest(10, 4)
		feed(s, c.in)
		for _, p := range c.cells {
			if bg := s.Cell(p[0], p[1]).Style.BG; bg != red {
				t.Errorf("%s: cell %v background %v, want red", c.name, p, bg)
			}
		}
		for _, p := range c.plains {
			if bg := s.Cell(p[0], p[1]).Style.BG; bg == red {
				t.Errorf("%s: cell %v is red", c.name, p)
			}
		}
	}
}

func TestSaveRestoreAttributes(t *testing.T) {
	ref, _ := newTest(4, 1)
	feed(ref, "\x1b[1;31mX")
	want := ref.Cell(0, 0).Style
	s, _ := newTest(10, 2)
	feed(s, "\x1b[1;31m\x1b7\x1b[0m\x1b8X")
	if got := s.Cell(0, 0).Style; got != want {
		t.Errorf("restored style %+v, want %+v", got, want)
	}
	// RIS drops the attributes.
	feed(s, "\x1bcY")
	if got := s.Cell(0, 0).Style; got == want {
		t.Error("style survived RIS")
	}
}

// IRM (CSI 4 h) makes printed text push the rest of the line right.
// xterm, VTE and kitty support it; RadTerm ignores it.
func TestInsertMode(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "abc\x1b[1;2H\x1b[4hXY\x1b[4lZ")
	expect(t, s, "aXYZc")
}
