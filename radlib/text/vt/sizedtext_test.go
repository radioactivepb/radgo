package vt

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func sizedScreen(cols, rows int) *Screen {
	return NewScreen(cols, rows, &Options{TextSizing: true, LineSizes: true, Scrollback: 1000})
}

func sizedSeq(meta, text string) string { return "\x1b]66;" + meta + ";" + text + "\a" }

// sizedText shows the screen with a letter for each cell of a block: the
// text's in its first cell and dots in the others.
func sizedText(s *Screen) string {
	var rows []string
	for y := range s.rows {
		var b strings.Builder
		for _, c := range s.Line(y) {
			if z, ok := s.SizedText(c); ok && z.Col+z.Row > 0 {
				b.WriteByte('.')
			} else if c.Width > 0 {
				b.WriteString(s.CellText(c))
			}
		}
		rows = append(rows, strings.TrimRight(b.String(), " "))
	}
	return strings.TrimRight(strings.Join(rows, "\n"), "\n")
}

// checkSized checks that every cell of a block has its neighbours in it. The
// rows above the screen may be in the history or gone, and those below it are.
//
// A resize can cut blocks where the shell draws, on the alternate screen and
// at the bottom. After one only what lies in the cells is checked, and also
// once a block is cut by the last row, which can move up: it returns whether
// one is.
func checkSized(t *testing.T, s *Screen, what string, resized ...bool) (cut bool) {
	t.Helper()
	checkLineSizes(t, s, what)
	for y := range s.rows {
		for x, c := range s.Line(y) {
			z, ok := s.SizedText(c)
			if !ok {
				continue
			}
			if c.Width != 1 {
				t.Fatalf("%s: width %d at %d,%d", what, c.Width, x, y)
			}
			is := func(x, y, d int) bool {
				return x >= 0 && x < s.cols && y >= 0 && y < s.rows && s.Cell(x, y).Rune == c.Rune+rune(d)
			}
			cut = cut || y == s.rows-1 && z.Row < z.Scale-1
			if len(resized) > 0 && resized[0] {
				continue
			}
			if z.Col > 0 && !is(x-1, y, -1) || z.Col < z.Scale*z.Width-1 && !is(x+1, y, 1) ||
				z.Row > 0 && y > 0 && !is(x, y-1, -sizedRow) || z.Row < z.Scale-1 && y < s.rows-1 && !is(x, y+1, sizedRow) {
				t.Fatalf("%s: a block is cut at %d,%d:\n%s", what, x, y, sizedText(s))
			}
		}
	}
	return cut
}

func TestSizedScreen(t *testing.T) {
	ab := "\x1b[H" + sizedSeq("s=2", "AB") // at 0,0 to 3,1
	for _, tt := range []struct{ name, in, want string }{
		{"scale", sizedSeq("s=2", "Hi") + "x", "H.i.x\n...."},
		{"width", "a" + sizedSeq("w=3", "xy") + "b", "axy..b"},
		{"scale and width", sizedSeq("s=2:w=2", "xy") + "b", "xy...b\n...."},
		{"wide", sizedSeq("s=2", "日") + "b", "日...b\n...."},
		{"fraction", sizedSeq("n=1:d=2:w=1", "ab") + sizedSeq("n=1:d=2", "cd"), "abcd"},
		{"cluster", sizedSeq("s=2", "e\u0308x"), "e\u0308.x.\n...."},
		{"wraps", "abcdefg" + sizedSeq("s=2", "XY"), "abcdefgX.\nY.     ..\n.."},
		{"wraps when full", "abcdefghij" + sizedSeq("s=2", "X"), "abcdefghij\nX.\n.."},
		{"no autowrap", "\x1b[?7labcdefghij" + sizedSeq("s=2", "X"), "abcdefghX.\n        .."},
		{"scrolls for its rows", "\x1b[4;1Ha\x1b[5;1Hb" + sizedSeq("s=3", "X"), "\na\nbX..\n ...\n ..."},
		{"in a region", "1\r\n2\r\n3\r\n4\r\n5\x1b[2;4r\x1b[4;2H" + sizedSeq("s=2", "X"), "1\n3\n4X.\n ..\n5"},
		{"too high", "\x1b[H" + sizedSeq("s=6", "X") + "a", "a"},
		{"too wide", "\x1b[H" + sizedSeq("s=2:w=6", "X") + "a", "a"},
		{"over the first cell", ab + "\x1b[Hx", "x B.\n  .."},
		{"over the first row", ab + "\x1b[1;2Hx", " xB.\n  .."},
		{"over a lower row", ab + "\x1b[2;1Hx", "A.B.\n....x"},
		{"over a lower row, inside", ab + "\x1b[2;2Hx日", "A.B.\n....x日"},
		{"around it and on", ab + "\x1b[2;4H1234567", "A.B.\n....123456\n7"},
		{"a block over a lower row", ab + "\x1b[2;1H" + sizedSeq("s=2", "X"), "A.B.\n....X.\n    .."},
		{"a block over a block", ab + "\x1b[1;2H" + sizedSeq("s=2", "X"), " X.\n .."},
		{"a mark", ab + "\u0301", "A.B\u0301.\n...."},
		{"ECH", ab + "\x1b[2;3H\x1b[X", "A.\n.."},
		{"EL", ab + "\x1b[2;3H\x1b[K", "A.\n.."},
		{"EL to the left", ab + "\x1b[2;2H\x1b[1K", "  B.\n  .."},
		{"ED below", ab + "\x1b[2;1H\x1b[J", ""},
		{"ED above", "\x1b[3;1H" + sizedSeq("s=2", "A") + "\x1b[4;5H\x1b[1J", ""},
		{"ICH", ab + "\x1b[1;2H\x1b[@", ""},
		{"ICH to the left", "x" + sizedSeq("w=3", "ab") + "y" + "\x1b[1;1H\x1b[@", " xab..y"},
		{"ICH into it", "x" + sizedSeq("w=3", "ab") + "y" + "\x1b[1;3H\x1b[@", "x    y"},
		{"ICH over the edge", "abcdefg" + sizedSeq("w=3", "xy") + "\x1b[1;1H\x1b[@", " abcdefg"},
		{"DCH", "x" + sizedSeq("w=3", "ab") + "y" + "\x1b[1;1H\x1b[P", "ab..y"},
		{"DCH into it", "x" + sizedSeq("w=3", "ab") + "y" + "\x1b[1;3H\x1b[P", "x  y"},
		{"insert mode", "xyz\x1b[H\x1b[4h" + sizedSeq("w=3", "ab"), "ab..xyz"},
		{"IL through it", ab + "\x1b[2;1H\x1b[L", ""},
		{"IL above", ab + "\x1b[1;1H\x1b[L", "\nA.B.\n...."},
		{"DL into the history", ab + "\x1b[1;1H\x1b[M", ""},
		{"DL of its first row", "\n" + ab[3:] + "\x1b[2;1H\x1b[M", ""},
		{"RI", ab + "\x1b[H\x1bM", "\nA.B.\n...."},
		{"SD out of the screen", ab + "\x1b[4T", "\n\n\n\nA.B."},
		{"SD out of the region", ab + "\x1b[1;2r\x1b[T", ""},
		{"IL below", ab + "\x1b[3;1H" + sizedSeq("s=3", "C") + "\x1b[3;1H\x1b[L", "A.B.\n....\n\nC..\n..."},
		{"RI to the bottom", "\x1b[3;1H" + sizedSeq("s=3", "C") + "\x1b[H\x1bM\x1bM", "\n\n\n\nC.."},
		{"IL out of the region", "\x1b[2;4r\x1b[3;1H" + sizedSeq("s=2", "C") + "\x1b[2;1H\x1b[L", ""},
		{"REP", "x" + sizedSeq("s=2", "A") + "\x1b[3b", "xA.\n .."},
		{"margins: ICH", "\x1b[?69h\x1b[2;8sab" + sizedSeq("w=3", "cd") + "e\x1b[1;2H\x1b[2@", "a  bcd..e"},
		{"margins: ICH over the right one", "\x1b[?69h\x1b[1;5s" + sizedSeq("w=3", "ab") + "\x1b[1;9H" + sizedSeq("s=2", "Z") + "\x1b[H\x1b[3@", "        Z.\n        .."},
		{"margins: DCH", "\x1b[?69h\x1b[2;8sab" + sizedSeq("w=3", "cd") + "e\x1b[1;2H\x1b[P", "acd..e"},
		{"margins: IL", "\x1b[?69h\x1b[3;8s\x1b[1;3H" + sizedSeq("s=2", "AB") + "\x1b[1;3H\x1b[L", "\n  A.B.\n  ...."},
		{"margins: IL cuts a block at the left one", ab + "\x1b[?69h\x1b[2;8s\x1b[1;2H\x1b[L", "\n  B.\n  .."},
		{"margins: IL cuts a block at the right one", "\x1b[1;4H" + sizedSeq("s=2", "AB") + "\x1b[?69h\x1b[2;6s\x1b[1;2H\x1b[L", "\n   A.\n   .."},
		{"margins: DL", "\x1b[?69h\x1b[3;8s\x1b[2;3H" + sizedSeq("s=2", "AB") + "\x1b[1;3H\x1b[M", "  A.B.\n  ...."},
		{"margins: DL of its first row", "\x1b[?69h\x1b[3;8s\x1b[1;3H" + sizedSeq("s=2", "AB") + "\x1b[1;3H\x1b[M", ""},
		{"margins: DL beside a block", ab + "\x1b[?69h\x1b[5;9s\x1b[2;5Hxy\x1b[1;5H\x1b[M", "A.B.xy\n...."},
		{"margins: a block at the right one", "\x1b[?69h\x1b[2;6s\x1b[1;5H" + sizedSeq("s=2", "AB"), "    A.\n B. ..\n .."},
		{"margins: wraps at the right one", "\x1b[?69h\x1b[2;6s\x1b[1;6H" + sizedSeq("s=2", "AB"), "\n A.B.\n ...."},
		{"margins: too wide for them", "\x1b[?69h\x1b[2;4s\x1b[1;2H" + sizedSeq("s=2:w=2", "AB"), " AB"},
		{"margins: DECIC", ab + "\x1b[?69h\x1b[1;8s\x1b[1;1H\x1b['}", ""},
		{"margins: DECDC of one row", "x" + sizedSeq("w=3", "ab") + "\x1b[?69h\x1b[1;8s\x1b[1;1H\x1b['~", "ab.."},
		{"DECALN", ab + "\x1b#8\x1b[2J", ""},
		{"a part", sizedSeq("s=2:w=1:y=1:r=1", "A") + "x", "..x"},
		{"a wide part", sizedSeq("w=2:c=1", "日") + "x", "日x"},
		{"parts make a whole", sizedSeq("s=2:w=1:y=0:r=1", "A") + "\r\n" + sizedSeq("s=2:w=1:y=1:r=1", "A") + "\x1b[H\x1b[X", ""},
		{"a part again", ab[3:] + "\x1b[2;1H" + sizedSeq("s=2:w=1:y=1:r=1", "A"), "A.B.\n...."},
		{"a part outside of the block", sizedSeq("s=2:w=1:y=2", "A") + sizedSeq("s=2:y=1", "A") + "x", "x"},
		{"bad values", sizedSeq("s=9", "ab") + sizedSeq("s=0", "c") + sizedSeq("s=x", "d"), "abcd"},
		{"plain", sizedSeq("s=1", "ab") + sizedSeq("w=1", "c") + sizedSeq("w=2", "日"), "abc日"},
		{"alternate screen", ab + "\x1b[?1049hx\x1b[?1049l", "A.B.\n...."},
	} {
		s := sizedScreen(10, 5)
		feed(s, tt.in)
		if got := sizedText(s); got != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", tt.name, got, tt.want)
		}
		if !strings.Contains(tt.name, "part") {
			checkSized(t, s, tt.name)
		}
	}
}

// What a front end gets of a cell.
func TestSizedText(t *testing.T) {
	s := sizedScreen(20, 5)
	feed(s, "a"+sizedSeq("s=3:w=2:n=1:d=2:v=2:h=1", "héy")+sizedSeq("s=2", "日"))
	want := SizedText{Text: "héy", Scale: 3, Width: 2, Num: 1, Den: 2, VAlign: SizeCenter, HAlign: SizeEnd, Col: 4, Row: 2}
	if got, ok := s.SizedText(s.Cell(5, 2)); !ok || got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if got, _ := s.SizedText(s.Cell(7, 0)); got != (SizedText{Text: "日", Scale: 2, Width: 2}) {
		t.Errorf("automatic width: %+v", got)
	}
	if got, ok := s.SizedText(s.Cell(0, 0)); ok || got != (SizedText{}) {
		t.Errorf("a normal cell: %+v", got)
	}
}

// The cells left at the end of a row where a block did not fit are spacers,
// and read as blanks. A front end can't tell them from sized text otherwise.
func TestSizedSpacer(t *testing.T) {
	s := sizedScreen(10, 5)
	feed(s, "abcdefgh"+sizedSeq("s=3", "X"))
	for x, c := range s.Line(0) {
		_, sized := s.SizedText(c)
		if c.Spacer() != (x >= 8) || sized || x >= 8 && (s.CellText(c) != " " || s.Base(c.Rune) != ' ') {
			t.Errorf("column %d: spacer %v, sized %v, text %q", x, c.Spacer(), sized, s.CellText(c))
		}
	}
	if s.Cell(0, 1).Spacer() || s.Cell(1, 2).Spacer() {
		t.Error("a cell of the block is a spacer")
	}
}

// The check of the protocol, and that of libvaxis and OpenTUI (w=1), with
// the option on and off.
func TestSizedDetection(t *testing.T) {
	in := "\r\x1b[6n" + sizedSeq("w=2", " ") + "\x1b[6n" + sizedSeq("s=2", " ") + "\x1b[6n" +
		"\r" + sizedSeq("w=2:c=1", " ") + "\x1b[6n" + "\r" + sizedSeq("w=1", " ") + "\x1b[6n"
	for _, on := range []bool{false, true} {
		var got []byte
		s := NewScreen(20, 5, &Options{TextSizing: on, OnReply: func(b []byte) { got = append(got, b...) }})
		feed(s, in)
		want := "\x1b[1;1R\x1b[1;2R\x1b[1;3R\x1b[1;1R\x1b[1;1R"
		if on {
			want = "\x1b[1;1R\x1b[1;3R\x1b[1;5R\x1b[1;2R\x1b[1;2R"
		}
		if string(got) != want {
			t.Errorf("option %v: %q, want %q", on, got, want)
		}
	}
}

// Without the option no cell is of a block.
func TestSizedOff(t *testing.T) {
	s, _ := newTest(20, 5)
	feed(s, sizedSeq("s=2", "ab")+sizedSeq("s=3:w=2", "cd")+sizedSeq("n=1:d=2:w=1", "ef"))
	expect(t, s, "abcdef\n\n\n\n")
	for y := range 5 {
		for _, c := range s.Line(y) {
			if _, ok := s.SizedText(c); ok || c.Rune > unicode.MaxRune {
				t.Fatalf("%+v", c)
			}
		}
	}
}

// Copying, words and searching find the text once.
func TestSizedCopy(t *testing.T) {
	s := sizedScreen(20, 6)
	feed(s, "x "+sizedSeq("s=2", "Title")+" y\r\n\r\nmore")
	first, last := Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 19}
	if got := strings.TrimRight(s.Text(first, last), "\n"); got != "x Title y\n\nmore" {
		t.Errorf("Text %q", got)
	}
	if got := strings.TrimRight(s.RectText(first, last), "\n"); got != "x Title y\n\nmore" {
		t.Errorf("RectText %q", got)
	}
	if a, b := s.WordAt(Pos{0, 5}); a.Col != 2 || b.Col != 11 {
		t.Errorf("word from %d to %d", a.Col, b.Col)
	}
	if !s.IsWordAt(Pos{0, 3}) {
		t.Error("not a word")
	}
	s.SetWordSeparators("t")
	if s.IsWordAt(Pos{0, 7}) || !s.IsWordAt(Pos{0, 3}) { // the first t of Title
		t.Error("the separator t, in a block")
	}
	s.SetWordSeparators("")
	for _, re := range []bool{false, true} {
		m, err := NewMatcher(Query{Text: "title", Regex: re})
		if err != nil {
			t.Fatal(err)
		}
		found := s.FindIn(m, first.Line, last.Line, nil)
		if len(found) != 1 || found[0] != (Match{Pos{0, 2}, Pos{0, 11}}) {
			t.Errorf("regexp %v: %v", re, found)
		}
	}
}

// A block goes into the history row by row, and stays whole for a view.
func TestSizedHistory(t *testing.T) {
	s := sizedScreen(10, 4)
	feed(s, "a"+sizedSeq("s=3", "X")+"\r\n\n\n\n\n")
	if sizedText(s) != " ...\n\n\n" && sizedText(s) != " ..." {
		t.Errorf("screen:\n%s", sizedText(s))
	}
	checkSized(t, s, "scrolled")
	for y := range 3 {
		for x := range 3 {
			if z, ok := s.SizedText(s.AbsLine(int64(y))[x+1]); !ok || z.Text != "X" || z.Col != x || z.Row != y {
				t.Errorf("line %d, column %d: %+v", y, x+1, z)
			}
		}
	}
	// What is over the rest leaves the history alone.
	feed(s, "\x1b[H\x1b[2K")
	if sizedText(s) != "" {
		t.Errorf("erased:\n%s", sizedText(s))
	}
	if z, _ := s.SizedText(s.AbsLine(0)[1]); z.Text != "X" {
		t.Error("the row in the history is gone")
	}
}

func TestSizedResize(t *testing.T) {
	for _, tt := range []struct {
		name, in   string
		cols, rows int
		want       string
	}{
		{"fits", "a" + sizedSeq("s=2", "XY") + "b\r\n\n\nend", 7, 6, "aX.Y.b\n ....\n\nend"},
		{"wider", "a" + sizedSeq("s=2", "XY") + "b\r\n\n\nend", 30, 6, "aX.Y.b\n ....\n\nend"},
		{"too narrow", "a" + sizedSeq("s=2", "XY") + "b\r\n\n\nend", 3, 9, "aXY\nb\n\n\nend"},
		{"text beside it", "a" + sizedSeq("s=2", "XY") + "\x1b[2;8Hbcd\r\n\nend", 9, 8, "aXY\n       bc\nd\n\nend"},
		{"one row, wrapped before it", "abcde" + sizedSeq("w=3", "xy") + "fg", 7, 4, "abcde\nxy..fg"},
		{"one row, too wide", "a" + sizedSeq("w=5", "xy") + "b", 4, 4, "axyb"},
	} {
		s := sizedScreen(10, 6)
		feed(s, tt.in)
		s.Resize(tt.cols, tt.rows)
		if got := sizedText(s); got != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", tt.name, got, tt.want)
		}
		checkSized(t, s, tt.name)
	}
	// The alternate screen is cut.
	s := sizedScreen(10, 6)
	feed(s, "\x1b[?1049h"+sizedSeq("s=2", "ab")+"\x1b[1;7H"+sizedSeq("s=2", "cd"))
	s.Resize(9, 6)
	if got, want := sizedText(s), "a.b.  c.d\n....  ..."; got != want {
		t.Errorf("alternate screen:\n%s\nwant\n%s", got, want)
	}
}

// sizedLetters returns what is not blank of all of the text.
func sizedLetters(s *Screen) string {
	return strings.Join(strings.Fields(s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: s.cols - 1})), "")
}

func TestSizedResizeLosesNoText(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := range 300 {
		s := sizedScreen(10+rng.Intn(30), 8+rng.Intn(10))
		n := 0
		word := func(k int) string {
			b := make([]rune, k)
			for i := range b {
				b[i] = 'a' + rune(n%26)
				if n++; n%11 == 0 {
					b[i] = '日'
				}
			}
			return string(b)
		}
		var in string
		for range 5 + rng.Intn(20) {
			switch rng.Intn(5) {
			case 0:
				in += sizedSeq(fmt.Sprintf("s=%d", 1+rng.Intn(4)), word(1+rng.Intn(4)))
			case 1:
				in += sizedSeq(fmt.Sprintf("s=%d:w=%d:n=1:d=2", 1+rng.Intn(3), 1+rng.Intn(3)), word(1+rng.Intn(3)))
			case 2:
				in += "\r\n" + strings.Repeat("\n", rng.Intn(4))
			default:
				in += word(1+rng.Intn(25)) + " "
			}
		}
		feed(s, in+"\r\n\n\n\n\n")
		checkSized(t, s, fmt.Sprintf("round %d, %q", round, in))
		want := sizedLetters(s)
		if n := len([]rune(want)); n < 5 {
			continue
		}
		for range 6 {
			cols, rows := 2+rng.Intn(50), 3+rng.Intn(20)
			s.Resize(cols, rows)
			what := fmt.Sprintf("round %d, %q at %dx%d", round, in, cols, rows)
			checkSized(t, s, what)
			if got := sizedLetters(s); got != want {
				t.Fatalf("%s:\n%s\nwant\n%s\n%s", what, got, want, sizedText(s))
			}
		}
	}
}

var sizedPieces = []string{
	"hello ", "日本", "x", "\r", "\n", "\b", "\t", "\r\n", "\u0301", "\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h", "0123456789abcdefghijk",
	"\x1b[2@", "\x1b[3P", "\x1b[L", "\x1b[2M", "\x1b[S", "\x1b[2T", "\x1b[2X", "\x1b[K", "\x1b[1K", "\x1b[J", "\x1b[1J", "\x1b[3b", "\x1b[2J",
	"\x1bD", "\x1bE", "\x1bM", "\x1b[2;3H", "\x1b[H", "\x1b[9;99H", "\x1b[3G", "\x1b[2A", "\x1b[2;5r", "\x1b[r", "\x1b[?1049h", "\x1b[?1049l", "\x1b7", "\x1b8",
	"\x1b[?69h\x1b[2;7s", "\x1b[?69h\x1b[4;9s", "\x1b[?69l", "\x1b[2'}", "\x1b[2'~", "\x1b[ @", "\x1b[ A", "\x1b[6G", "\x1b6", "\x1b9",
	"\x1b]133;A\a$ ", "\x1b]133;B\a", "\x1b]133;C\a", "\x1b[3J", "\x1b#8", "\x1bc", "\x1b[?2027h", "👍🏽",
	"\x1b#3", "\x1b#4", "\x1b#5", "\x1b#6", "\x1b#6", "\x1b[2;3;3;99$z", "\x1b[1;1;2;9;1;2;3$v", "\x1b[2;2;3;9;7$r",
	sizedSeq("s=2", "AB"), sizedSeq("s=3", "C"), sizedSeq("s=2:w=2", "DE"), sizedSeq("w=3", "FG"), sizedSeq("s=2", "日"), sizedSeq("s=2", "AB"), sizedSeq("s=3:w=2:n=1:d=3", "HIJ"),
}

// sizedOps feeds a screen what d says: pieces of output, and sizes.
func sizedOps(t *testing.T, d []byte) {
	if len(d) < 3 {
		return
	}
	s := sizedScreen(int(d[0])%14+1, int(d[1])%9+1)
	s.SetRepaintsOnResize(d[2]&1 != 0)
	s.SetScrollback(int(d[2]) / 4)
	in := fmt.Sprintf("%dx%d (%d) ", s.cols, s.rows, d[2])
	resized := false
	for d = d[3:]; len(d) > 0; d = d[1:] {
		if n := int(d[0]) - 240; n < 0 {
			p := sizedPieces[int(d[0])%len(sizedPieces)]
			in += p
			feed(s, p)
		} else if n < 8 && len(d) > 2 {
			cols, rows := int(d[1])%30+1, int(d[2])%12+1
			d, resized = d[2:], true
			if in += fmt.Sprintf(" (%d: to %dx%d) ", n, cols, rows); n < 4 {
				s.Resize(cols, rows)
			} else {
				s.ResizeAtRedraw(cols, rows)
			}
		} else if n < 12 {
			in += " (done) "
			s.RepaintDone()
		} else {
			in += " (cancel) "
			s.CancelResize()
		}
		resized = checkSized(t, s, fmt.Sprintf("%q", in), resized) || resized
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			for _, c := range s.AbsLine(n) {
				if z, ok := s.SizedText(c); ok && z.Text == "\uFFFD" {
					t.Fatalf("%q: a text is lost", in)
				}
			}
		}
	}
}

// Whatever comes in, no block is left cut.
func TestSizedRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	d := make([]byte, 60)
	for range 3000 {
		rng.Read(d)
		sizedOps(t, d)
	}
}

func FuzzSizedText(f *testing.F) {
	f.Add([]byte("\x0a\x05\x20\x31\x32\x33\xf0\x05\x05\x34"))
	f.Add([]byte("\x0a\x05\x21\x31\x32\x33\xf4\x05\x05\x34\xf8"))
	f.Fuzz(func(t *testing.T, d []byte) {
		if len(d) < 300 {
			sizedOps(t, d)
		}
	})
}

// The table is bounded in entries and in bytes. What does not fit is shown
// at the normal size, and what is not used any more makes room.
func TestSizedLimit(t *testing.T) {
	defer func(n int) { maxSized = n }(maxSized)
	maxSized = 3
	s := sizedScreen(10, 4)
	feed(s, sizedSeq("s=2", "abcde"))
	if got, want := sizedText(s), "a.b.c.de\n......"; got != want {
		t.Errorf("full:\n%s\nwant\n%s", got, want)
	}
	feed(s, "\x1bc\x1b[3J"+sizedSeq("s=2", "xyz"))
	if got, want := sizedText(s), "x.y.z.\n......"; got != want {
		t.Errorf("after a reset:\n%s\nwant\n%s", got, want)
	}

	maxSized = 1 << 20
	s = NewScreen(10, 4, &Options{TextSizing: true, Scrollback: 100000})
	most := 0
	for i := range 6000 {
		most = max(most, s.sized.bytes)
		feed(s, sizedSeq("w=7", fmt.Sprintf("%06d%s", i, strings.Repeat("x", 4000)))+"\r\n")
	}
	sum := 0
	for _, k := range s.sized.keys {
		sum += len(k.text) + sizedOverhead
	}
	if most > maxSizedBytes || sum != s.sized.bytes || most < maxSizedBytes-8<<10 {
		t.Errorf("%d bytes counted, %d held, %d at most, limit %d", s.sized.bytes, sum, most, maxSizedBytes)
	}
	long := strings.Repeat("y", maxSizedText+1)
	s = sizedScreen(10, 4)
	if feed(s, sizedSeq("s=2", long)); s.sized.any {
		t.Error("text that is longer than the protocol allows was taken")
	}
}

// The history is laid out when it is looked at. The result is the same as
// laying out all of it each time, blocks and positions included.
func TestSizedLazy(t *testing.T) {
	defer func(all bool) { reflowAll = all }(reflowAll)
	rng := rand.New(rand.NewSource(1))
	for round := range 400 {
		var in strings.Builder
		for range 10 + rng.Intn(60) {
			switch rng.Intn(10) {
			case 9:
				in.WriteString("\x1b#" + string(rune('3'+rng.Intn(4))))
			case 0:
				in.WriteString(sizedSeq(fmt.Sprintf("s=%d", 1+rng.Intn(4)), "Head"[:1+rng.Intn(4)]) + strings.Repeat("\r\n", rng.Intn(4)))
			case 1:
				in.WriteString(sizedSeq(fmt.Sprintf("w=%d:n=1:d=2", 1+rng.Intn(7)), "small"))
			case 2:
				in.WriteString("日本語")
			case 3:
				in.WriteString("\x1b[4" + string(rune('0'+rng.Intn(8))) + "m ")
			case 4:
				in.WriteString("\r\n")
			default:
				in.WriteString("0123456789abcdefghijklmnopqrstuvwxyz"[:1+rng.Intn(36)])
			}
		}
		cols := 7 + rng.Intn(30)
		var sizes [][2]int
		for was := cols; len(sizes) == 0 || rng.Intn(3) > 0; {
			// At the same width the history stays as it is, however it came
			// to be so.
			if w := 7 + rng.Intn(40); w != was {
				sizes, was = append(sizes, [2]int{w, 2 + rng.Intn(6)}), w
			}
		}
		share := rng.Intn(4) == 0
		look := rng.Intn(3) == 0
		var s [2]*Screen
		var at [2][]Pos
		for i := range s {
			reflowAll = i == 0
			s[i] = sizedScreen(cols, 4)
			s[i].SetRepaintsOnResize(share)
			feed(s[i], in.String())
			at[i] = make([]Pos, 20)
			var track []*Pos
			for j := range at[i] {
				at[i][j] = Pos{int64(j * 7919 % int(s[i].LastLine()+1)), j * 31 % cols}
				track = append(track, &at[i][j])
			}
			for n, size := range sizes {
				s[i].Resize(size[0], size[1], track...)
				if look && n == 1 {
					s[i].AbsLine(s[i].FirstLine())
				}
			}
		}
		what := fmt.Sprintf("round %d, %q, from %d columns to %v", round, in.String(), cols, sizes)
		if s[0].FirstLine() != s[1].FirstLine() || s[0].LastLine() != s[1].LastLine() {
			t.Fatalf("%s: %d lines, want %d", what, s[1].LastLine(), s[0].LastLine())
		}
		for n := s[0].FirstLine(); n <= s[0].LastLine(); n++ {
			a, b := s[0].AbsLine(n), s[1].AbsLine(n)
			if s[0].LineSize(a) != s[1].LineSize(b) {
				t.Fatalf("%s: line %d has size %d, want %d", what, n, s[1].LineSize(b), s[0].LineSize(a))
			}
			for x := range a {
				za, _ := s[0].SizedText(a[x])
				zb, _ := s[1].SizedText(b[x])
				a, b := a[x], b[x]
				if za != zb || a.Style != b.Style || a.Width != b.Width || a.Wrapped != b.Wrapped || s[0].CellText(a) != s[1].CellText(b) {
					t.Fatalf("%s: line %d, column %d: %+v %+v, want %+v %+v", what, n, x, b, zb, a, za)
				}
			}
		}
		for i, s := range s { // where after the text does not matter
			for j, p := range at[i] {
				l := s.AbsLine(p.Line)
				for p.Col > 0 && (p.Col > len(l) || isFill(l[p.Col-1])) {
					p.Col--
				}
				at[i][j] = p
			}
		}
		if !reflect.DeepEqual(at[0], at[1]) {
			t.Fatalf("%s: positions\n%v, want\n%v", what, at[1], at[0])
		}
	}
}

// Blocks of several rows that were cut by a resize come back from what the
// shell last wrote, as other text does (first review of #416).
func TestSizedResizeAtPrompt(t *testing.T) {
	s := sizedScreen(20, 6)
	feed(s, sizedSeq("s=2:w=2:n=1:d=2", "abcdefgh")+sizedSeq("s=2:w=2:n=1:d=2", "ijklmnop"))
	s.Resize(20, 1)
	if got := sizedLetters(s); got != "abcdefghijklmnop" {
		t.Errorf("one row: %q", got)
	}

	s = sizedScreen(40, 12)
	feed(s, "\x1b[?2004h\x1b]133;A\a$ \r\n"+sizedSeq("s=3", "Title"))
	s.SetShellEditing(true)
	s.Resize(12, 2)
	s.Resize(40, 12)
	if got := sizedLetters(s); got != "$Title" {
		t.Errorf("at the prompt: %q", got)
	}
}

// While rows are laid out again no id is reclaimed that one of them has: not
// all of them are where collectRefs looks.
func TestSizedReflowKeepsClusters(t *testing.T) {
	setTableLimits(t, 8, 8)
	s := sizedScreen(24, 12)
	want, in := "", ""
	for i := range 7 {
		want += string(rune('a'+i)) + "\u033d"
	}
	feed(s, want+"\r\n")
	for i := range 4 {
		in += sizedSeq("s=2:w=2", string(rune('v'+i))+"\u033d") + "\r\n\n"
	}
	feed(s, in)
	s.Resize(3, 24)
	// There is room for one more. The next ones lose their marks.
	if got := sizedLetters(s); got != want+"v\u033dwxy" {
		t.Errorf("%q, want %q", got, want+"v\u033dwxy")
	}
}

// Once a screen had sized text, a new width still lays out only what is
// looked at.
func TestSizedResizeTime(t *testing.T) {
	for _, tt := range []struct{ name, in string }{
		{"after a check for support", "\r" + sizedSeq("w=2", " ") + "\r\x1b[K"},
		{"with a heading", sizedSeq("s=2", "Title") + "\r\n\r\n"},
	} {
		s := NewScreen(200, 50, &Options{TextSizing: true, Scrollback: 60000})
		feed(s, tt.in)
		line := strings.Repeat("some words ", 15) + "\r\n"
		for range 600 {
			feed(s, strings.Repeat(line, 100))
		}
		start := time.Now()
		for i := range 20 {
			s.Resize(199-i%2, 50)
		}
		if d := time.Since(start); d > Slowly(2*time.Second) { // it was 5 s, and is 10 ms
			t.Errorf("%s: %v", tt.name, d)
		}
	}
}

// Marks after a block join its text, as many as a cell can have. Each makes
// a new entry of the table.
func TestSizedMarks(t *testing.T) {
	s := sizedScreen(10, 4)
	in := sizedSeq("s=2", "x") + strings.Repeat("\u0301\u0302", 200_000)
	if d := testutil.Cost(func() { feed(s, in) }); d > Slowly(3*time.Second) { // it was 8 s, and is 0.1 s
		t.Error(d)
	}
	z, _ := s.SizedText(s.Cell(0, 0))
	if n := len([]rune(z.Text)); n != maxRunes {
		t.Errorf("%d characters, want %d", n, maxRunes)
	}
	// Nor do they make a text longer than one can be.
	s = sizedScreen(10, 4)
	feed(s, sizedSeq("w=2", strings.Repeat("y", maxSizedText-4))+"\u0301\u0301\u0301")
	if z, _ = s.SizedText(s.Cell(0, 0)); len(z.Text) != maxSizedText-2 && len(z.Text) != maxSizedText {
		t.Errorf("%d bytes", len(z.Text))
	}
}

// An entry holds its own text, not the whole sequence it came in.
func TestSizedMemory(t *testing.T) {
	s := NewScreen(10, 4, &Options{TextSizing: true, Scrollback: 10000})
	held := func() int {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int(m.HeapAlloc)
	}
	before := held()
	for i := range 5000 {
		feed(s, sizedSeq("s=2", string(rune(0x4e00+i))+strings.Repeat("\u200b", 1300))+"\r\n")
	}
	if got := held() - before; got > 8<<20 {
		t.Errorf("%d bytes held, %d counted", got, s.sized.bytes)
	}
	runtime.KeepAlive(s)
}

// A full table is searched for free entries once in many misses.
func TestSizedWait(t *testing.T) {
	defer func(n int) { maxSized = n }(maxSized)
	maxSized = 80
	s := sizedScreen(10, 4)
	for i := range 100 {
		feed(s, sizedSeq("w=2", fmt.Sprintf("t%d", i))+"\r\n")
	}
	if s.sized.wait == 0 || len(s.sized.keys) != 80 {
		t.Errorf("all in use: wait %d, %d entries", s.sized.wait, len(s.sized.keys))
	}
	feed(s, "\x1b[3J")
	for i := range 11 {
		feed(s, sizedSeq("w=2", fmt.Sprintf("u%d", i))+"\r")
	}
	if z, ok := s.SizedText(s.Cell(0, s.cur.y)); !ok || z.Text != "u10" {
		t.Errorf("after the wait: %+v", z)
	}

	// A few long texts can fill it too, with all but one entry free.
	maxSized = maxSizedBytes / sizedOverhead
	s = NewScreen(10, 4, &Options{TextSizing: true, Scrollback: 100000})
	n := maxSizedBytes/(4000+sizedOverhead) + 10
	for i := range n {
		feed(s, sizedSeq("w=7", fmt.Sprintf("%06d%s", i, strings.Repeat("x", 3994)))+"\r\n")
	}
	if s.sized.wait == 0 {
		t.Error("long texts: no wait")
	}
}

// Positions follow the text when a block becomes normal text, and so does
// the cursor.
func TestSizedPositions(t *testing.T) {
	s := sizedScreen(12, 5)
	feed(s, "ab"+sizedSeq("s=2", "XYZ")+"cd") // X at 2, Y at 4, Z at 6, c at 8
	at := []Pos{{0, 1}, {0, 2}, {0, 4}, {0, 5}, {0, 8}, {0, 9}, {0, 11}, {1, 4}}
	want := []Pos{{0, 1}, {0, 2}, {0, 3}, {0, 3}, {1, 0}, {1, 1}, {1, 3}, {2, 4}}
	var track []*Pos
	for i := range at {
		track = append(track, &at[i])
	}
	s.Resize(5, 6, track...)
	if got := sizedText(s); got != "abXYZ\ncd" {
		t.Fatalf("%q", got)
	}
	if s.cur.y != 1 || s.cur.x != 2 {
		t.Errorf("cursor at %d,%d", s.cur.x, s.cur.y)
	}
	if !reflect.DeepEqual(at, want) {
		t.Errorf("%v, want %v", at, want)
	}

	// Blanks before the cursor are text.
	s = sizedScreen(12, 5)
	feed(s, sizedSeq("s=2", "XYZ")+"a   ")
	s.Resize(5, 5)
	if s.cur.y != 1 || s.cur.x != 2 {
		t.Errorf("after blanks: cursor at %d,%d\n%s", s.cur.x, s.cur.y, sizedText(s))
	}
}
