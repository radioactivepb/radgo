package vt

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// console is a stand-in for a Windows pseudo console: a screen without a
// history that is painted again from the top-left corner after a new size.
type console struct {
	con, term *Screen
	paint     string // the repaint that is still to be sent
}

func newConsole(cols, rows int) *console {
	c := &console{con: NewScreen(cols, rows, &Options{}), term: NewScreen(cols, rows, &Options{Scrollback: 5000})}
	c.term.SetRepaintsOnResize(true)
	return c
}

func (c *console) print(s string) {
	c.con.Write([]byte(s))
	c.term.Write([]byte(s))
}

// size gives the console and the terminal a new size; send sends the
// repaint, in pieces of at most piece bytes when that is not 0.
func (c *console) size(cols, rows int, track ...*Pos) {
	c.term.ResizeAtRedraw(cols, rows, track...)
	c.con.Resize(cols, rows)
	c.painting()
}

// painting has the console paint all of its screen.
func (c *console) painting() {
	_, rows := c.con.Size()
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[H")
	for y := range rows {
		l := c.con.Line(y)
		n := len(l)
		for n > 0 && !textCell(l[n-1]) && l[n-1].Width != 0 {
			n--
		}
		for _, cell := range l[:n] {
			if cell.Width != 0 {
				b.WriteString(c.con.CellText(cell))
			}
		}
		if n < len(l) {
			b.WriteString("\x1b[K")
		}
		if y < rows-1 && !wrappedLine(l) {
			b.WriteString("\r\n")
		}
	}
	x, y := c.con.Cursor()
	fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", y+1, x+1)
	c.paint = b.String()
}

func (c *console) send(piece int) {
	for p := c.paint; p != ""; {
		n := len(p)
		if piece > 0 {
			n = min(n, piece)
		}
		c.term.Write([]byte(p[:n]))
		p = p[n:]
	}
	c.paint = ""
}

// lines returns the logical lines of the history and the screen without
// their blanks, and no empty ones.
func (s *Screen) testLines() []string {
	var out []string
	var line strings.Builder
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		for _, c := range s.AbsLine(n) {
			if textCell(c) {
				line.WriteString(s.CellText(c))
			}
		}
		if !s.lineWrapped(n) {
			if line.Len() > 0 {
				out = append(out, line.String())
			}
			line.Reset()
		}
	}
	if line.Len() > 0 {
		out = append(out, line.String())
	}
	return out
}

func wantLines(t *testing.T, s *Screen, want []string) {
	t.Helper()
	// Where the console cut a line at the top of its screen the two parts
	// are lines of their own.
	got := strings.Join(s.testLines(), "")
	if w := strings.Join(want, ""); got != w {
		t.Fatalf("text\n got %q\nwant %q", got, w)
	}
}

func numbered(from, to int) (out []string) {
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("line-%d", i))
	}
	return out
}

// TestRepaintInPiecesThenOutput: a program prints right after a repaint
// that comes in several Writes. The repaint can look whole before its last
// piece, which only places the cursor; the rows the output then scrolls off
// are the repaint's, and not there a second time.
func TestRepaintInPiecesThenOutput(t *testing.T) {
	for piece := range 60 {
		c := newConsole(80, 25)
		for _, l := range numbered(1, 40) {
			c.print(l + "\r\n")
		}
		c.print("$ ")
		c.size(49, 24)
		c.con.Write([]byte("\r\nline-41\r\n$ "))
		c.paint += "\r\nline-41\r\n$ "
		c.send(piece)
		c.term.RepaintDone()
		want := append(numbered(1, 40), "$", "line-41", "$")
		if got := c.term.testLines(); !slices.Equal(got, want) {
			t.Errorf("in pieces of %d:\n got %q\nwant %q", piece, got, want)
		}
	}
}

// playConsole gives a screen what a real pseudo console sent, as recorded in
// testdata/conpty-<name>.txt, in Writes of at most piece bytes (0: as it was
// read), and the sizes when the console got them.
func playConsole(t *testing.T, name string, piece int) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/conpty-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	var s *Screen
	for l := range strings.Lines(string(b)) {
		l = strings.TrimSuffix(strings.TrimSuffix(l, "\n"), "\r")
		var cols, rows int
		if n, _ := fmt.Sscanf(l, "size %dx%d", &cols, &rows); n == 2 {
			if s == nil {
				s = NewScreen(cols, rows, &Options{Scrollback: 1000})
				s.SetRepaintsOnResize(true)
				continue
			}
			s.RepaintDone()
			s.ResizeAtRedraw(cols, rows)
			continue
		}
		if !strings.HasPrefix(l, `"`) {
			continue
		}
		out, err := strconv.Unquote(l)
		if err != nil {
			t.Fatal(err)
		}
		for out != "" {
			n := len(out)
			if piece > 0 {
				n = min(n, piece)
			}
			s.Write([]byte(out[:n]))
			out = out[n:]
		}
	}
	if s.ResizePending() {
		t.Fatal("a size was not taken")
	}
	return s
}

// TestRepaintRecorded plays back what a real pseudo console sent for
// PowerShell and cmd with a long line typed, while the window went small
// and large again.
func TestRepaintRecorded(t *testing.T) {
	typed := strings.Repeat("abcdefghi", 15) + "x"
	for name, prompt := range map[string]string{"powershell": `PSC:\>`, "cmd": `C:\>`} {
		for _, piece := range []int{0, 7} {
			t.Run(fmt.Sprint(name, piece), func(t *testing.T) {
				s := playConsole(t, name, piece)
				var want []string
				for i := range 40 {
					want = append(want, fmt.Sprintf("outputline%d", i+1))
				}
				wantLines(t, s, append(want, prompt+typed))
			})
		}
	}
}

// TestRepaintKeepsText prints lines, many of them alike, while the size
// changes at random, and checks that each is there once.
func TestRepaintKeepsText(t *testing.T) {
	kinds := []func(i int) string{
		func(i int) string { return fmt.Sprintf("line-%d", i) },
		func(int) string { return "yes" },
		func(int) string { return "" },
		func(int) string { return "+-----+-----+-----+" },
		func(i int) string { return fmt.Sprintf("%d:%s.", i, strings.Repeat("long-", 12)) },
		func(i int) string { return fmt.Sprintf("%d日本語テキスト端末", i) },
	}
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 105))
		c := newConsole(80, 24)
		var want []string
		print := func(n int) {
			for range n {
				l := kinds[r.IntN(len(kinds))](len(want))
				c.print(l + "\r\n")
				want = append(want, l)
			}
		}
		print(r.IntN(60))
		for range 12 {
			cols, rows := 2+r.IntN(100), 1+r.IntN(30)
			if r.IntN(3) == 0 {
				cols, rows = 14, 1
			}
			c.size(cols, rows)
			c.send([]int{0, 0, 5}[r.IntN(3)])
			if c.term.ResizePending() {
				t.Fatalf("seed %d: size %dx%d not taken", seed, cols, rows)
			}
			if r.IntN(2) == 0 {
				c.term.RepaintDone()
			}
			print(r.IntN(5))
		}
		got, w := strings.Join(c.term.testLines(), ""), strings.Join(want, "")
		if got != w {
			t.Fatalf("seed %d\n got %q\nwant %q", seed, got, w)
		}
	}
}

// TestRepaintPrintedBetween: a program that is still printing between the
// new size and the repaint loses nothing.
func TestRepaintPrintedBetween(t *testing.T) {
	for _, n := range []int{1, 3, 30} {
		c := newConsole(40, 10)
		c.print(strings.Join(numbered(1, 50), "\r\n") + "\r\n")
		c.term.ResizeAtRedraw(20, 4)
		c.print(strings.Join(numbered(51, 50+n), "\r\n") + "\r\n")
		c.size(20, 4)
		c.send(0)
		c.print("end")
		wantLines(t, c.term, append(numbered(1, 50+n), "end"))
	}
}

// TestRepaintAfterClear: what cls cleared does not come back.
func TestRepaintAfterClear(t *testing.T) {
	for _, late := range []bool{false, true} {
		c := newConsole(40, 10)
		c.print(strings.Join(numbered(1, 8), "\r\n"))
		const cls = "\x1b[H\x1b[2J\x1b[3J"
		if late { // on its way when the size is given
			c.con.Write([]byte(cls + "C:\\>"))
			c.size(20, 4)
			c.term.Write([]byte(cls + "C:\\>"))
		} else {
			c.print(cls + "C:\\>")
			c.size(20, 4)
		}
		c.send(0)
		wantLines(t, c.term, []string{`C:\>`})
	}
}

// TestRepaintEditedLine: the start of a line that no longer fits goes
// into the history, and out of it when the program draws it whole again.
func TestRepaintEditedLine(t *testing.T) {
	c := newConsole(40, 10)
	line := "$ " + strings.Repeat("0123456789", 6)
	c.print(strings.Join(numbered(1, 20), "\r\n") + "\r\n" + line)
	c.size(20, 2)
	c.send(0)
	want := append(numbered(1, 20), strings.ReplaceAll(line, " ", ""))
	wantLines(t, c.term, want)
	c.size(40, 10)
	c.send(0)
	wantLines(t, c.term, want)
	c.term.RepaintDone()
	c.print("\x1b[H" + line + "z")
	want[20] += "z"
	wantLines(t, c.term, want)
}

// TestRepaintPositions: positions stay on their text, also when a size is
// taken a second time.
func TestRepaintPositions(t *testing.T) {
	c := newConsole(40, 10)
	c.print(strings.Join(numbered(1, 30), "\r\n") + "\r\n\x1b]133;A\a$ ")
	at := func(p Pos) string { return strings.TrimRight(lineAt(c.term, p.Line), " ") }
	pos := Pos{Line: c.term.LastLine() - 4}
	was := at(pos)
	c.size(20, 3, &pos)
	c.send(0)
	if at(pos) != was {
		t.Errorf("position on %q, want %q", at(pos), was)
	}
	c.term.Write([]byte("\x1b[3;3H"))
	if at(pos) != was {
		t.Errorf("position on %q after more of the repaint, want %q", at(pos), was)
	}
	if m := c.term.marks; len(m) != 1 || at(Pos{Line: m[0]}) != "$" {
		t.Errorf("marks %v", m)
	}
}

func lineAt(s *Screen, n int64) string {
	var b strings.Builder
	for _, c := range s.AbsLine(n) {
		if c.Width != 0 {
			b.WriteString(s.CellText(c))
		}
	}
	return b.String()
}

// TestRepaintPieces replays the shapes of a repaint that a stand-in does
// not make, each after a number of printed lines, as a real pseudo
// console sent them while a program printed a line every 15 ms.
func TestRepaintPieces(t *testing.T) {
	type step struct {
		cols, rows int // a new size, when not 0
		out        string
	}
	for _, c := range []struct {
		name       string
		cols, rows int
		lines      int
		steps      []step
		want       string
	}{
		{"a new line that starts like the last", 28, 3, 307, []step{
			{13, 1, "\x1b[?25l\x1b[?25l\x1b[Houtput line 3\x1b[?25h\x1b[H\n08\x1b[K\x1b[?25h"},
			{0, 0, "\x1b[?25l\x1b[H\n\x1b[K\x1b[?25h"},
		}, "outputline308"},
		{"no cursor address, as the cursor is in the corner", 28, 1, 102, []step{
			{39, 4, "\x1b[?25l\x1b[K\r\n\x1b[K\r\n\x1b[K\r\n\x1b[K\x1b[H\x1b[?25h"},
			{49, 6, "\x1b[?25loutput line 103\x1b[K\r\n\x1b[K\r\n\x1b[K\r\n\x1b[K\r\n\x1b[K\r\n\x1b[K\x1b[2;1H\x1b[?25h"},
			{0, 0, "output line 104\r\noutput line 105\r\n"},
		}, "outputline103outputline104outputline105"},
		{"the same with blanks for an erase", 39, 1, 555, []step{
			{17, 1, "output line 556  \x1b[1;16H"},
			{0, 0, "\x1b[?25l\x1b[H\n\x1b[K\x1b[?25h"},
			{13, 1, "\x1b[K"},
			{0, 0, "\x1b[?25loutput line 5\x1b[H\n57\x1b[K\x1b[?25h"},
			{0, 0, "\x1b[?25l\x1b[H\n\x1b[K\x1b[?25h"},
		}, "outputline556outputline557"},
		{"scrolled on by one row", 28, 1, 132, []step{
			{0, 0, "output line 133"},
			{13, 1, "\x1b[?25l\x1b[H\n\x1b[K\x1b[?25h"},
			{0, 0, "\x1b[?25loutput line 1\x1b[H\n34\x1b[K\x1b[?25h"},
			{0, 0, "\x1b[?25l\x1b[H\n\x1b[K\x1b[?25h"},
		}, "outputline133outputline134"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(c.cols, c.rows, &Options{Scrollback: 5000})
			s.SetRepaintsOnResize(true)
			want := ""
			for i := range c.lines {
				fmt.Fprintf(writer{s}, "output line %d\r\n", i+1)
				want += fmt.Sprintf("outputline%d", i+1)
			}
			for _, p := range c.steps {
				if p.cols != 0 {
					s.ResizeAtRedraw(p.cols, p.rows)
				}
				s.Write([]byte(p.out))
			}
			wantLines(t, s, []string{want + c.want})
		})
	}
}

type writer struct{ s *Screen }

func (w writer) Write(b []byte) (int, error) { w.s.Write(b); return len(b), nil }

// TestRepaintNeverWhole: what a program prints while a repaint is still
// waited for is kept when the wait ends without one.
func TestRepaintNeverWhole(t *testing.T) {
	s := NewScreen(40, 5, &Options{Scrollback: 1000})
	s.SetRepaintsOnResize(true)
	s.Write([]byte("line-1\r\nline-2\r\n$ "))
	s.ResizeAtRedraw(30, 4)
	s.Write([]byte("\x1b[2;1Hline-3\r\nline-4\r\n"))
	if !s.ResizePending() {
		t.Fatal("taken for a repaint")
	}
	s.CancelResize()
	if c, r := s.Size(); c != 40 || r != 5 || s.TakeResized() {
		t.Errorf("size %dx%d after CancelResize", c, r)
	}
	s.Resize(30, 4)
	wantLines(t, s, []string{"line-1line-2$line-3line-4"})
}

// TestRepaintMidDraw: a size that comes while a line editor has its line
// only half drawn does not leave the pieces in the history.
func TestRepaintMidDraw(t *testing.T) {
	c := newConsole(40, 6)
	line := "$ abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	c.print(strings.Join(numbered(1, 9), "\r\n") + "\r\n" + line)
	c.size(30, 6)
	c.send(0)
	c.term.Write([]byte("\x1b[H\x1b[J")) // it starts to draw its line again
	c.term.ResizeAtRedraw(20, 2)
	c.term.Write([]byte("\x1b[1;1H$ abcdefghijklmnopqr\nstuvwxyz0123456789AB\n\n"))
	c.size(20, 2)
	c.send(0)
	got := strings.Join(c.term.testLines(), "")
	if n := strings.Count(got, "abcdefgh"); n > 1 {
		t.Errorf("the start of the line is there %d times: %q", n, got)
	}
	for _, l := range numbered(1, 5) {
		if !strings.Contains(got, l) {
			t.Errorf("%s was lost: %q", l, got)
		}
	}
}

// cmd's cursor can leave its line before the repaint has a cursor address.
func TestRepaintLeavesLine(t *testing.T) {
	c := newConsole(39, 4)
	words := "w001 w002 w003 w004 w005 w006 w007 w008 w009 w010 w011 w012 w013 w014 w015 w016 w017 w018 w019 w020 w021 w022 w023 w024 w025 w026 w027 w028 w029 w030"
	c.print(strings.Join(numbered(1, 9), "\r\n") + "\r\n>" + words)
	s := c.term
	s.CancelResize()
	s.ResizeAtRedraw(28, 3)
	for _, p := range []string{
		"\x1b[?25l", "\r\n", "\n\x1b[H" + strings.Repeat(" ", 84) + "\r\n\n", "\n\x1b[H" + words[:85],
		"\r\n\n\x1b[3;1H" + words[84:112] + "\r\n\n\x1b[3;1H" + words[112:140],
		"\r\n\x1b[H" + words[84:] + "\x1b[K\x1b[?25h",
	} {
		s.Write([]byte(p))
	}
	got := strings.Join(s.testLines(), "")
	if n := strings.Count(got, "w015"); n != 1 {
		t.Errorf("the line is there %d times: %q", n, got)
	}
	for _, l := range numbered(1, 9) {
		if !strings.Contains(got, l) {
			t.Errorf("%s was lost: %q", l, got)
		}
	}
}

// TestRepaintHalfGivenUp: what was not painted yet when a repaint is given
// up on is still there.
func TestRepaintHalfGivenUp(t *testing.T) {
	for _, next := range [][2]int{{40, 1}, {30, 4}, {60, 12}} {
		c := newConsole(40, 10)
		want := append(numbered(1, 50), "$")
		c.print(strings.Join(numbered(1, 50), "\r\n") + "\r\n$ ")
		c.size(40, 6)
		c.term.Write([]byte(c.paint[:len(c.paint)/2]))
		c.term.CancelResize()
		c.term.Resize(40, 6)
		wantLines(t, c.term, want)
		c.size(next[0], next[1])
		c.send(0)
		wantLines(t, c.term, want)
	}
}

// TestRepaintAfterEnter: a line that was entered before the repaint came is
// no longer edited, and output that repeats a part of it is kept.
func TestRepaintAfterEnter(t *testing.T) {
	c := newConsole(40, 3)
	c.print("one\r\ntwo\r\n$ echo hi & echo yo")
	c.term.ResizeAtRedraw(50, 3)
	p := c.term.pend
	c.print("\r\nhi\r\nyo\r\n")
	c.size(50, 3)
	c.term.pend.line, c.term.pend.drawn = p.line, p.drawn
	c.send(0)
	c.print("hi\r\nyo\r\n$ ")
	c.term.Write([]byte("\x1b[3;3H"))
	wantLines(t, c.term, []string{"one", "two", "$echohi&echoyo", "hi", "yo", "hi", "yo", "$"})
}

// painted is a console whose terminal has just taken a size.
func painted() *console {
	c := newConsole(40, 6)
	c.print(strings.Join(numbered(1, 20), "\r\n") + "\r\n$ cmd")
	c.size(30, 6)
	c.send(0)
	return c
}

func TestRepaintSmallHistory(t *testing.T) {
	s := NewScreen(4, 1, &Options{Scrollback: 2})
	s.SetRepaintsOnResize(true)
	s.Write([]byte("abcdefghijk"))
	s.ResizeAtRedraw(1, 8)
	s.Write([]byte("\x1b[Habcdefghijk"))
	if n := s.HistoryLen(); n < 0 || n > 2 {
		t.Errorf("history of %d lines", n)
	}
}

// TestRepaintSoonAfter: what comes in the moment in which more of the
// repaint could follow is a program's, and stays.
func TestRepaintSoonAfter(t *testing.T) {
	has := func(t *testing.T, s *Screen, want ...string) {
		t.Helper()
		got := strings.Join(s.testLines(), "|")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q was lost: %q", w, got)
			}
		}
	}
	t.Run("clear", func(t *testing.T) {
		for _, p := range [][]string{{"\x1b[2J\x1b[3J\x1b[H"}, {"\x1b[H\x1b[2J\x1b[3J"}, {"\x1b[H\x1b[3J\x1b[2J"}, {"\x1b[H\x1b[2J\x1b[3J", "\x1b[H"}, {"\x1b[H\x1b[3J", "\x1b[2J\x1b[H"}} {
			c := painted()
			for _, w := range p {
				c.term.Write([]byte(w))
			}
			if g := c.term.testLines(); len(g) > 0 {
				t.Errorf("cleared text is back after %q: %q", p, g)
			}
		}
	})
	t.Run("mark", func(t *testing.T) {
		c := painted()
		c.term.Write([]byte("\r\n\x1b]133;A\a> "))
		c.term.Write([]byte("\x1b[6;3H"))
		if len(c.term.marks) != 1 {
			t.Errorf("marks %v, want one", c.term.marks)
		}
	})
	t.Run("scroll by more", func(t *testing.T) {
		c := painted()
		c.term.Write([]byte("\x1b[H\x1b[J\nAAA\r\nBBB\r\nCCC\r\nDDD"))
		c.term.Write([]byte("\x1b[5S"))
		c.term.Write([]byte("\x1b[2;1H"))
		has(t, c.term, "AAA", "BBB", "CCC", "DDD")
	})
	t.Run("rows like the line", func(t *testing.T) {
		c := newConsole(40, 6)
		c.print("PS> yes")
		c.size(30, 6)
		c.send(0)
		c.print(strings.Repeat("\r\ny", 100))
		c.term.Write([]byte("\x1b[6;1H"))
		if n := strings.Count(strings.Join(c.term.testLines(), "|"), "|y"); n != 100 {
			t.Errorf("%d rows, want 100", n)
		}
	})
}

// TestRepaintMarkInside: a prompt that comes in one piece with the repaint
// is marked on its own row, and the old mark stays.
func TestRepaintMarkInside(t *testing.T) {
	c := newConsole(40, 6)
	c.print(strings.Join(numbered(1, 9), "\r\n") + "\r\n\x1b]133;A\a$ one\r\n" + strings.Join(numbered(10, 30), "\r\n") + "\r\n")
	c.size(30, 3)
	c.paint += "\x1b]133;A\a$ two"
	c.send(0)
	var got []string
	for _, m := range c.term.marks {
		got = append(got, strings.TrimSpace(lineAt(c.term, m)))
	}
	if fmt.Sprint(got) != "[$ one $ two]" {
		t.Errorf("marks on %q", got)
	}
}

// TestRepaintGoesOn: output that goes on after a long line of one
// character does not look like the line drawn again.
func TestRepaintGoesOn(t *testing.T) {
	c := newConsole(40, 6)
	c.print("start\r\n" + strings.Repeat(".", 205))
	c.size(20, 3)
	c.send(0)
	c.term.RepaintDone()
	for n := 206; n < 400; n++ {
		c.print(".")
		if g := strings.Count(strings.Join(c.term.testLines(), ""), "."); g != n {
			t.Fatalf("%d dots, want %d", g, n)
		}
	}
}

// TestRepaintRefs: the characters and links of the grid that is not in
// use are not given to others.
func TestRepaintRefs(t *testing.T) {
	s := NewScreen(40, 5, &Options{Scrollback: 100})
	s.SetRepaintsOnResize(true)
	s.SetGraphemeDefault(true)
	s.Write([]byte("e\u0301\u0302x \x1b]8;;http://keep/\aLINK\x1b]8;;\a\r\n"))
	s.ResizeAtRedraw(30, 5)
	s.Write([]byte("\x1b[2;2H"))
	text, link := lineAt(s, 0), s.LinkURI(s.AbsLine(0)[3].Link)
	s.swapGrid()
	s.collectRefs() // what a full table does during a Write
	s.swapGrid()
	if g := lineAt(s, 0); g != text {
		t.Errorf("text %q, want %q", g, text)
	}
	if g := s.LinkURI(s.AbsLine(0)[3].Link); g != link || g == "" {
		t.Errorf("link %q, want %q", g, link)
	}
}

// BenchmarkRepaintSame is a screen of one character, which looks the same
// everywhere.
func BenchmarkRepaintSame(b *testing.B) {
	paint := []byte("\x1b[H" + strings.Repeat("=", 200*60) + "\x1b[60;200H")
	for b.Loop() {
		s := NewScreen(200, 60, &Options{Scrollback: 100})
		s.SetRepaintsOnResize(true)
		s.Write(paint)
		s.ResizeAtRedraw(200, 59)
		s.Write(paint)
	}
}

// FuzzRepaint mixes output, whole and in pieces, with sizes.
func FuzzRepaint(f *testing.F) {
	pieces := []string{
		"\x1b[H", "\x1b[K", "\r\n", "yes\r\n", "\x1b[2J", "\x1b[3J", "\x1b[?1049h", "\x1b[?1049l", "\x1bc", "\x1b[2;4r", "\x1b[r",
		"日本語テキスト", "abcdefghijklmnopqrstuvwxyz0123456789", "\x1b]133;A\a$ ", "\x1b]133;C\a", "\x1b[3S", "\x1b[2T", "\x1b[9;9H",
		"\x1b[2;3H", "\x1b7", "\x1b8", "\x1b[5C", "\n", "\x1b[?25l", "\x1b[?25h", "\x1b_Ga=T,f=24,s=1,v=1;AAAA\x1b\\", "\x1b[J", "\x1bM",
		"\x1b[4L", "\x1b[3P", "\x1b[4@", "e\u0301\u0302", "\x1b]8;;http://x/\ay\x1b]8;;\a", "\x1b#8", "\x1b[!p",
	}
	f.Add(uint8(20), uint8(5), uint8(10), []byte("\x00\x05\x02\x80\x01\x07\x83\x02\x86\x04"))
	f.Add(uint8('?'), uint8('0'), uint8('|'), []byte("\x8b\xc5\x00B0\x0300\xbc"))
	f.Add(uint8(40), uint8(8), uint8(3), []byte("\x8c\x8c\x8c\x8c\x8c\x8c\x00\x01\x02\x80\x8c\x8c\x00\x09\x03\x80\x82\x82\x92\x04\x93"))
	f.Fuzz(func(t *testing.T, cols, rows, limit uint8, d []byte) {
		if len(d) > 400 {
			return
		}
		s := NewScreen(int(cols)%60+1, int(rows)%12+1, &Options{Scrollback: int(limit) % 40, MaxImageBytes: 1 << 16})
		s.SetRepaintsOnResize(true)
		var pos Pos
		for i := 0; i < len(d); i++ {
			switch b := d[i]; {
			case b >= 0x80:
				w := ""
				for ; i < len(d) && d[i] >= 0x80; i++ {
					w += pieces[int(d[i]&0x7f)%len(pieces)]
				}
				i--
				s.Write([]byte(w))
			case b < 5 && i+2 < len(d):
				c, r := int(d[i+1])%60+1, int(d[i+2])%12+1
				i += 2
				pos = Pos{Line: s.FirstLine() + int64(d[i])%(s.LastLine()-s.FirstLine()+1)}
				if b < 3 {
					s.ResizeAtRedraw(c, r, &pos)
				} else {
					s.Resize(c, r, &pos)
				}
			case b == 5:
				s.RepaintDone()
			case b == 6:
				s.CancelResize()
			case b == 7:
				s.SetScrollback(int(limit) % 30)
			default:
				s.Write([]byte{b})
			}
			c, r := s.Size()
			if len(s.primary.lines) != r || len(s.alt.lines) != r || len(s.dirty) != r || len(s.tabs) < c || s.rep.in {
				t.Fatalf("%dx%d: %d and %d rows, %d dirty, %d tabs", c, r, len(s.primary.lines), len(s.alt.lines), len(s.dirty), len(s.tabs))
			}
			for y, l := range s.primary.lines {
				if len(l) != c {
					t.Fatalf("row %d has %d cells, not %d", y, len(l), c)
				}
				for x := range l {
					if l[x].Width == 2 && (x+1 >= c || l[x+1].Width != 0) {
						t.Fatalf("half a character at %d,%d", x, y)
					}
				}
			}
			if s.cur.x < 0 || s.cur.x >= c || s.cur.y < 0 || s.cur.y >= r || s.top < 0 || s.bot >= r || s.top > s.bot {
				t.Fatalf("cursor %d,%d, region %d to %d in %dx%d", s.cur.x, s.cur.y, s.top, s.bot, c, r)
			}
			if s.hist.n < 0 || s.hist.n > s.hist.limit {
				t.Fatalf("%d lines of history, limit %d", s.hist.n, s.hist.limit)
			}
			for n := s.FirstLine(); n <= s.LastLine(); n++ {
				s.AbsLine(n)
			}
			s.Images(0)
		}
	})
}

// alt runs a full-screen program while the console gets sizes. The console
// leaves its main screen alone meanwhile, and paints it when the program has
// gone if the size is another then, or was in between.
func (c *console) alt(piece int, sizes ...[2]int) {
	main := c.con
	cols, rows := main.Size()
	c.con = NewScreen(cols, rows, &Options{})
	c.print("\x1b[?1049h\x1b[Hfull screen")
	for _, z := range sizes {
		c.size(z[0], z[1])
		c.send(piece)
		c.term.TakeResized()
		c.term.RepaintDone()
		cols, rows = z[0], z[1]
	}
	c.term.Write([]byte("\x1b[?1049l"))
	c.con = main
	if len(sizes) > 0 {
		main.Resize(cols, rows)
		c.painting()
		c.send(piece)
		c.term.TakeResized()
		c.term.RepaintDone()
	}
}

// TestRepaintAfterFullScreen: sizes that come while a full-screen program
// runs leave every line there once when it ends.
func TestRepaintAfterFullScreen(t *testing.T) {
	for seed := range uint64(300) {
		rnd := rand.New(rand.NewPCG(seed, 3))
		c := newConsole(100, 30)
		for _, l := range numbered(1, 40) {
			c.print(l + "\r\n")
		}
		c.print("$ ")
		var sizes [][2]int
		for range rnd.IntN(5) {
			sizes = append(sizes, [2]int{20 + rnd.IntN(120), 2 + rnd.IntN(50)})
		}
		if seed%3 == 0 && len(sizes) > 0 {
			sizes = append(sizes, [2]int{100, 30})
		}
		c.alt([]int{0, 7, 40}[rnd.IntN(3)], sizes...)
		if c.term.ResizePending() {
			t.Fatalf("seed %d, sizes %v: still waits", seed, sizes)
		}
		c.print("after\r\n$ ")
		if got, want := c.term.testLines(), append(numbered(1, 40), "$after", "$"); !slices.Equal(got, want) {
			t.Fatalf("seed %d, sizes %v:\n got %q\nwant %q", seed, sizes, got, want)
		}
	}
}

// TestNoRepaintAfterFullScreen: a console that paints nothing then keeps
// nobody waiting, and loses nothing.
func TestNoRepaintAfterFullScreen(t *testing.T) {
	for _, next := range []string{"text", "\x1b[3;5Htext"} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.SetRepaintsOnResize(true)
		s.Write([]byte("one\r\ntwo\r\n\x1b[?1049h\x1b[Hfull"))
		s.ResizeAtRedraw(30, 5)
		s.Write([]byte("\x1b[Hfull"))
		s.Write([]byte("\x1b[?1049l"))
		s.Write([]byte(next))
		if s.ResizePending() {
			t.Errorf("%q: still waits", next)
		}
		if got := s.testLines(); !slices.Equal(got, []string{"one", "two", "text"}) {
			t.Errorf("%q: %q", next, got)
		}
	}
}

// TestRepaintAfterFullScreenRecorded plays back what a real pseudo console
// sent when the window got another size under a full-screen program: a went
// smaller and back, b only smaller, c only larger, d stayed as it was.
func TestRepaintAfterFullScreenRecorded(t *testing.T) {
	want := []string{`PS>1..40|%{"outputline$_"}`}
	for i := range 40 {
		want = append(want, fmt.Sprintf("outputline%d", i+1))
	}
	want = append(want,
		`PS>$e=[char]27;[Console]::Write("$e[?1049h");"afewwords";Start-Sleep6;[Console]::Write("$e[?1049l")`,
		"PS>echoafter", "after", "PS>exit")
	for _, name := range []string{"a", "b", "c", "d"} {
		for _, piece := range []int{0, 1, 7, 40} {
			s := playConsole(t, "altscreen-"+name, piece)
			if got := s.testLines(); !slices.Equal(got, want) {
				t.Errorf("%s, in pieces of %d:\n got %q\nwant %q", name, piece, got, want)
			}
		}
	}
}

// TestAfterFullScreenWaits: what is waited for when a full-screen program has
// ended is not kept past the next one, and takes a size given meanwhile.
func TestAfterFullScreenWaits(t *testing.T) {
	want := append(numbered(1, 20), "$text")
	// The window went small and back while a program ran. The console, unlike
	// the grid, still has rows 11 to 20 on its screen.
	start := func() *console {
		c := newConsole(40, 11)
		c.print(strings.Join(numbered(1, 20), "\r\n") + "\r\n$ ")
		c.term.Write([]byte("\x1b[?1049h\x1b[Hfull"))
		for _, rows := range []int{5, 11} {
			c.term.ResizeAtRedraw(40, rows)
			c.term.Write([]byte("\x1b[Hfull"))
		}
		c.term.Write([]byte("\x1b[?1049l"))
		return c
	}

	c := start()
	c.term.Write([]byte("\x1b[?1049h\x1b[2;2Hfull\x1b[?1049l"))
	c.term.Write([]byte("text"))
	if c.term.ResizePending() {
		t.Error("still waits after a second program and text")
	}
	wantLines(t, c.term, want)

	c = start()
	c.term.Write([]byte("\x1b[?1049h\x1b[2;2Hfull\x1b[?1049l")) // the paint comes only now
	c.painting()
	c.send(0)
	c.print("text")
	wantLines(t, c.term, want)

	c = start()
	c.term.Resize(35, 8)
	c.con.Resize(35, 8)
	c.painting()
	c.send(0)
	c.print("text")
	if cols, rows := c.term.Size(); cols != 35 || rows != 8 {
		t.Errorf("size %dx%d after Resize to 35x8", cols, rows)
	}
	wantLines(t, c.term, want)
}

// TestRepaintOutputRightAfter: a program prints right after the repaint, and
// a Write ends in the middle of that. The first characters of the new line are
// like those of the lines before it, which the repaint does not show then.
func TestRepaintOutputRightAfter(t *testing.T) {
	for _, prompt := range []string{"$ ", "$ dir ", "C:\\Work\\dir>"} {
		for _, size := range [][2]int{{26, 1}, {12, 1}, {60, 1}, {59, 3}, {7, 2}} {
			for _, out := range []string{"line-14\r\n", "line-14\r\nline-15\r\n", "\rwork 1\x1b[K\rwork 2\x1b[K\r" + prompt + "\x1b[K\r\nline-14\r\n"} {
				for piece := range 40 {
					c := newConsole(40, 10)
					for _, l := range numbered(1, 9) {
						c.print(l + "\r\n")
					}
					c.print(prompt + "\r\n" + strings.Join(numbered(10, 13), "\r\n") + "\r\n" + prompt)
					c.size(size[0], size[1])
					if !strings.HasPrefix(out, "\r") {
						c.paint += "\r\n"
					}
					c.paint += out + prompt
					c.send(piece)
					got, last := strings.Join(c.term.testLines(), " "), -1
					for i := 1; i < 14+strings.Count(out, "line"); i++ {
						n := strings.Index(got, fmt.Sprintf("line-%d", i))
						if n < 0 || n < last {
							t.Fatalf("prompt %q, size %v, output %q, pieces of %d: no line %d in its place: %q", prompt, size, out, piece, i, got)
						}
						last = n
					}
				}
			}
		}
	}
}
