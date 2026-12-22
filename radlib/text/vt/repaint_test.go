package vt

import (
	"fmt"
	"math/rand/v2"
	"os"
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

// TestRepaintRecorded plays back what a real pseudo console sent for
// PowerShell and cmd with a long line typed, while the window went small
// and large again.
func TestRepaintRecorded(t *testing.T) {
	typed := strings.Repeat("abcdefghi", 15) + "x"
	for name, prompt := range map[string]string{"powershell": `PSC:\>`, "cmd": `C:\>`} {
		for _, piece := range []int{0, 7} {
			t.Run(fmt.Sprint(name, piece), func(t *testing.T) {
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
