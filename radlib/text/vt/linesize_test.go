package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// checkLineSizes checks that a mark is nowhere but at the end of a row, that
// wide lines are blank right of their text and don't go on in the next, and that
// the cursor is where text can be. (The row above can say that it goes on: a
// cell that did so once can be moved back to the edge.)
func checkLineSizes(t *testing.T, s *Screen, what string) {
	t.Helper()
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		l := s.AbsLine(n)
		for x, c := range l[:len(l)-1] {
			if isPad(c.Rune) && c.Rune != sizedPad {
				t.Fatalf("%s: a mark in column %d of line %d", what, x, n)
			}
		}
		if size := s.LineSize(l); size != LineNormal {
			for x := len(l) / 2; x < len(l)-1; x++ {
				if !isFill(l[x]) {
					t.Fatalf("%s: line %d of size %d has %+v in column %d", what, n, size, l[x], x)
				}
			}
			if wrappedLine(l) {
				t.Fatalf("%s: line %d of size %d goes on in the next", what, n, size)
			}
		}
	}
	if x, y := s.Cursor(); x >= s.rowCols(y) {
		t.Fatalf("%s: the cursor is at %d, %d, past a wide line's text", what, x, y)
	}
}

// lineSizeText shows the screen with a mark before each line that is not
// normal: = for wide, ^ and v for the halves of tall ones.
func lineSizeText(s *Screen) string {
	rows := strings.Split(screenRows(s), "|")
	for y := range rows {
		l := s.Line(y)
		size := s.LineSize(l)
		if size != LineNormal {
			l = l[:len(l)-1]
		}
		var b strings.Builder
		for _, c := range l {
			b.WriteString(s.CellText(c))
		}
		rows[y] = []string{"", "=", "^", "v"}[size] + strings.TrimRight(b.String(), " ")
	}
	return strings.Join(rows, "|")
}

func TestLineSizes(t *testing.T) {
	const wide = "abc\x1b#6" // in the first of three rows of ten
	for _, c := range []struct{ name, in, want string }{
		{"wide", "abc\x1b#6", "=abc||"},
		{"tall", "abc\x1b#3\r\nabc\x1b#4", "^abc|vabc|"},
		{"and back", "abc\x1b#6\x1b#5", "abc||"},
		{"another size", "abc\x1b#6\x1b#3", "^abc||"},
		{"what is right of the middle goes", "abcdefghij\x1b#6", "=abcde||"},
		{"and does not come back", "abcdefghij\x1b#6\x1b#5", "abcde||"},
		{"a wide character in the middle", "abcd漢\x1b#6", "=abcd||"},
		{"the cursor comes back to the middle", "abcdefgh\x1b#6X", "=abcdX||"},
		{"text wraps there", "\x1b#6abcdefg", "=abcde|fg|"},
		{"into another wide line", "\n\x1b#6\x1b[H\x1b#6abcdefg", "=abcde|=fg|"},
		{"from a normal line", "\n\x1b#6\x1b[Habcdefghijklm", "abcdefghij|=klm|"},
		{"a wide character wraps", "\x1b#6abcd漢x", "=abcd|漢x|"},
		{"no autowrap", "\x1b#6\x1b[?7labcdefg", "=abcdg||"},
		{"not past it with CUF", wide + "\x1b[9CX", "=abc X||"},
		{"nor with CUP", wide + "\x1b[1;9HX", "=abc X||"},
		{"nor from above", "\n" + wide + "\x1b[1;9H\nX", "|=abc X|"},
		{"nor with a tab", wide + "\tX", "=abc X||"},
		{"nor with a saved cursor", "\x1b[1;9H\x1b7\x1b[H" + wide + "\x1b8X", "=abc X||"},
		{"ICH", wide + "\x1b[H\x1b[3@", "=   ab||"},
		{"DCH", wide + "\x1b[H\x1b[P", "=bc||"},
		{"DCH of many", wide + "\x1b[H\x1b[99P", "=||"},
		{"ECH", wide + "\x1b[H\x1b[99X", "=||"},
		{"EL", wide + "\x1b[2D\x1b[K", "=a||"},
		{"EL of all", wide + "\x1b[2K", "=||"},
		{"DECSEL", wide + "\x1b[?2K", "=||"},
		{"insert mode", wide + "\x1b[H\x1b[4hXYZ", "=XYZab||"},
		{"REP", wide + "\x1b[4b", "=abccc|cc|"},
		{"ED", wide + "\x1b[2J", "||"},
		{"ED from the middle", "\n" + wide + "\x1b[2D\x1b[J", "|=a|"},
		{"ED from the first column", "\n" + wide + "\r\x1b[J", "||"},
		{"ED below", "\n" + wide + "\x1b[H\x1b[J", "||"},
		{"ED above", wide + "\n\x1b[1J", "||"},
		{"DECALN", wide + "\x1b#8", "EEEEEEEEEE|EEEEEEEEEE|EEEEEEEEEE"},
		{"RIS", wide + "\x1bc", "||"},
		{"it scrolls", "\n" + wide + "\n\n", "=abc||"},
		{"and back down", wide + "\x1b[T", "|=abc|"},
		{"IL", wide + "\x1b[L", "|=abc|"},
		{"DL", "\n" + wide + "\x1b[H\x1b[M", "=abc||"},
		{"columns scroll", "abcdefghij\r\n" + wide + "\x1b[1;8H\x1b['}", "abcdefg hi|=abc|"},
		{"DECFRA", wide + "\x1b[42;1;1;2;10$x", "=*****|**********|"},
		{"DECERA", wide + "\x1b[1;2;2;10$z", "=a||"},
		{"DECCRA out", wide + "\x1b[1;1;1;10;1;2;1$v", "=abc|abc|"},
		{"DECCRA in", wide + "\r\n漢漢漢漢漢\x1b[2;1;2;10;1;1;2$v", "=a漢漢|漢漢漢漢漢|"},
		{"DECCARA", wide + "\x1b[1;1;2;10;7$r", "=abc||"},
		{"margins", wide + "\x1b[?69h", "abc||"},
		{"not with margins", "\x1b[?69habc\x1b#6", "abc||"},
		{"a mark", "\x1b#6abcde\u0301x", "=abcdé|x|"},
		{"a block of one row", wide + sizedSeq("w=2", "x") + "y", "=abcx|y|"},
		{"a block that does not fit", wide + sizedSeq("w=3", "x") + "y", "=abc|xy|"},
		{"a tall block", wide + sizedSeq("s=2", "x") + "y", "abcxy||"},
		{"over a tall block", sizedSeq("s=2", "x") + "abc\x1b#6", "=  abc||"},
	} {
		s := sizedScreen(10, 3)
		s.Write([]byte(c.in))
		if got := lineSizeText(s); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		checkLineSizes(t, s, c.name)
		for y := 1; y < 3; y++ {
			if s.LineSize(s.Line(y)) != LineNormal && wrappedLine(s.Line(y-1)) {
				t.Errorf("%s: row %d is joined with a wide line", c.name, y-1)
			}
		}
	}

	// Without the option, and where half a screen is too small, nothing happens.
	for _, s := range []*Screen{NewScreen(10, 1, nil), sizedScreen(3, 1)} {
		s.Write([]byte("abc\x1b#3\x1b#4\x1b#6"))
		if s.LineSize(s.Line(0)) != LineNormal || s.sized.any || rowText(s, 0) != "abc" {
			t.Errorf("%d columns: the line has changed", s.cols)
		}
	}
	// A slice without the last cell says nothing.
	s := sizedScreen(10, 1)
	s.Write([]byte(wide))
	if got := s.LineSize(s.Line(0)[:9]); got != LineNormal || s.LineSize(nil) != LineNormal {
		t.Errorf("a shortened line has size %d", got)
	}
}

// Copying and searching find the text and nothing else, in the history too.
func TestLineSizeText(t *testing.T) {
	s := sizedScreen(20, 2)
	s.Write([]byte("one\x1b#3\r\none\x1b#4\r\ntwo words\x1b#6\r\n\r\nend"))
	if got, want := s.MainText(0), "one\none\ntwo words\n\nend"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
	if got := s.LineSize(s.AbsLine(0)); got != LineTallTop {
		t.Errorf("in the history: size %d", got)
	}
	a, b := s.WordAt(Pos{2, 5})
	if got := s.Text(a, b); got != "words" {
		t.Errorf("word %q", got)
	}
	if got := s.RectText(Pos{1, 0}, Pos{2, 19}); got != "one\ntwo words" {
		t.Errorf("block %q", got)
	}
	if c := s.AbsLine(2)[19]; !c.Spacer() || s.CellText(c) != " " || s.Base(c.Rune) != ' ' || s.ClusterText(c.Rune) != "" {
		t.Errorf("the mark reads as %q", s.CellText(c))
	}
}

func TestLineSizeResize(t *testing.T) {
	for _, c := range []struct {
		name, in string
		cols     []int
		want     string
	}{
		{"wider", "\x1b#6abcde", []int{20}, "=abcde||"},
		{"narrower, with room", "\x1b#3abc", []int{6}, "^abc||"},
		{"odd", "\x1b#3abc", []int{7}, "^abc||"},
		{"narrower, without", "\x1b#6abcde", []int{8}, "abcde||"},
		{"much narrower", "\x1b#6abcde", []int{3}, "abc|de|"},
		{"it stays normal", "\x1b#6abcde", []int{8, 20}, "abcde||"},
		{"a wide character", "\x1b#6abc漢", []int{9}, "abc漢||"},
		{"after a wrapped line", "abcdefghijkl\r\n\x1b#6xyz", []int{20}, "abcdefghijkl|=xyz|"},
		{"back", "abcdefghijkl\r\n\x1b#6xyz", []int{6, 10}, "abcdefghij|kl|=xyz"},
	} {
		for _, alt := range []string{"", "\x1b[?1049h\x1b[H"} {
			if alt != "" && strings.Contains(c.name, "much") || alt != "" && strings.Contains(c.in, "jkl") {
				continue // text there is cut, not wrapped
			}
			s := sizedScreen(10, 3)
			s.Write([]byte(alt + c.in))
			for _, cols := range c.cols {
				s.Resize(cols, 3)
				checkGrid(t, s)
				checkLineSizes(t, s, c.name)
			}
			if got := lineSizeText(s); got != c.want {
				t.Errorf("%s%q: %s, want %s", c.name, alt, got, c.want)
			}
		}
	}

	// A cursor that waits to wrap goes on doing so.
	s := sizedScreen(10, 3)
	s.Write([]byte("\x1b#6abcde"))
	s.Resize(11, 3)
	s.Write([]byte("f"))
	if got, want := lineSizeText(s), "=abcde|f|"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// The background right of the text goes with what the program has set.
func TestLineSizeColours(t *testing.T) {
	s := sizedScreen(8, 1)
	s.Write([]byte("\x1b[44m\x1b#6ab\x1b[K"))
	for x, c := range s.Line(0) {
		if c.Style.BG != Indexed(4) {
			t.Errorf("column %d has %+v", x, c)
		}
	}
}

// Whatever a shell does with its line, no mark is left where it isn't one.
func TestLineSizesShell(t *testing.T) {
	pieces := []string{"\x1b]133;A\a$ ", "\x1b]133;B\a", "ls -la some/long/path", "\r\n", "\x1b]133;C\aout\r\n", "\x1b[J", "\r\x1b[K", "\x1b#6", "\x1b#3", "\x1b#5", "\r\x1b[A", "漢字", "\x1b[3D"}
	for seed := range int64(2000) {
		r := rand.New(rand.NewSource(seed))
		s := sizedScreen(4+r.Intn(20), 2+r.Intn(5))
		s.SetShellEditing(true)
		s.SetShell([]ShellKind{ShellZsh, ShellBash, 0}[r.Intn(3)])
		in := ""
		for range 30 {
			if r.Intn(5) == 0 {
				cols, rows := 1+r.Intn(24), 1+r.Intn(6)
				in += fmt.Sprintf(" (%dx%d) ", cols, rows)
				s.Resize(cols, rows)
			} else {
				p := pieces[r.Intn(len(pieces))]
				in += p
				s.Write([]byte(p))
			}
			checkLineSizes(t, s, fmt.Sprintf("seed %d, %q", seed, in))
			checkGrid(t, s)
		}
	}
}

// The tables that are cleared of what no cell has any more don't forget that
// there are wide lines, which are in none of them.
func TestLineSizesKept(t *testing.T) {
	defer func(a, b int) { maxClusters, maxSized = a, b }(maxClusters, maxSized)
	maxClusters, maxSized = 4, 2
	s := sizedScreen(10, 4)
	s.Write([]byte("abc\x1b#6\r\n"))
	for i := range 20 {
		s.Write([]byte("\x1b[3Hx" + string(rune(0x300+i)) + "\u0323\u0332"))
	}
	if s.Write([]byte("\x1b[3;1H\x1b[K\x1b[1;9HXY\x1b[H\x1b[2@")); lineSizeText(s) != "=  abc|Y||" {
		t.Errorf("%s", lineSizeText(s))
	}
	checkLineSizes(t, s, "after many clusters")
	for i := range 20 {
		s.Write([]byte("\x1b[3H" + sizedSeq("s=2", fmt.Sprint(i)) + "\x1b[3H\x1b[J"))
	}
	if s.Write([]byte("\x1b[1;9HZ")); lineSizeText(s) != "=  abZ|Y||" {
		t.Errorf("%s", lineSizeText(s))
	}
	checkLineSizes(t, s, "after many blocks")
}

// An empty wide line at the end is not output.
func TestLineSizeOutput(t *testing.T) {
	s := sizedScreen(20, 8)
	s.Write([]byte("\x1b]133;A\a$ \x1b]133;B\als\r\n\x1b]133;C\aone\r\n\x1b#6\r\n\x1b]133;D\a\x1b]133;A\a$ "))
	if a, b, ok := s.OutputAt(0); !ok || a.Line != 1 || b.Line != 1 {
		t.Errorf("output from %v to %v, %v", a, b, ok)
	}
}
