package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A shell like zsh at a prompt of two lines. draw is the shell drawing
// the prompt where the cursor is; redraw is what it does when told of a
// new size: up as many rows as it counts between the cursor and the
// prompt's first row, at the width it knew, then erase and draw.
type twoLinePrompt struct {
	s     *Screen
	marks bool
	knows int // the width the shell was last told
}

const promptTop, promptEnd = "alice@alpha ~", "# "

func (p *twoLinePrompt) draw() {
	feed(p.s, "\r\x1b[J")
	if p.marks {
		feed(p.s, "\x1b]133;A\a")
	}
	feed(p.s, promptTop+"\r\n"+promptEnd)
}

// rowsAt is how many rows the shell counts above the cursor at cols.
func (p *twoLinePrompt) rowsAt(cols int) int {
	return (len(promptTop)-1)/cols + 1 + (len(promptEnd))/cols
}

// told tells the shell of the pty's new width, as the front end does.
func (p *twoLinePrompt) told(cols int) {
	p.s.PtySized(cols)
	if cols == p.knows {
		return
	}
	if up := p.rowsAt(p.knows); up > 0 {
		feed(p.s, fmt.Sprintf("\x1b[%dA", up))
	}
	p.knows = cols
	p.draw()
}

func newTwoLinePrompt(marks bool) *twoLinePrompt {
	s, _ := newTest(40, 8)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	s.SetShell(zshIf(!marks))
	s.PtySized(40)
	p := &twoLinePrompt{s: s, marks: marks, knows: 40}
	feed(s, "$ echo hi\r\nhi\r\n")
	p.draw()
	return p
}

const promptText = "$ echo hi\nhi\n" + promptTop + "\n#"

// Every row of a prompt of several lines keeps its place through a
// resize, not only the cursor's: the shell goes up over all of them when
// it redraws. Rewrapping the first line left a copy of it at every step
// of a drag that made the window narrower than the prompt.
func TestReflowPromptOfTwoLines(t *testing.T) {
	for _, marks := range []bool{true, false} {
		p := newTwoLinePrompt(marks)
		s := p.s
		// A drag: many sizes, the shell told of some of them.
		for i, w := range []int{30, 12, 11, 9, 7, 5, 6, 10, 13, 25, 8, 40} {
			s.Resize(w, 8)
			if i%3 == 2 || w == 40 {
				p.told(w)
				if got := allText(s); got != promptText {
					t.Fatalf("marks %v, redrawn at %d columns:\n%s", marks, w, got)
				}
			}
			checkGrid(t, s)
		}
		expectRows(t, s, "$ echo hi", "hi", promptTop, "#")
		// Sizes the shell never hears of give the prompt back whole.
		for _, w := range []int{6, 3, 20, 40} {
			s.Resize(w, 8)
		}
		p.told(40)
		expectRows(t, s, "$ echo hi", "hi", promptTop, "#")
		expectCursor(t, s, 2, 3)
	}
}

// bash draws only the last line of its prompt again, and says so
// (OSC 133 ; A ; redraw=0): the lines above it are rewrapped like any
// other text.
func TestReflowPromptRedrawnInPart(t *testing.T) {
	s, _ := newTest(40, 8)
	s.SetShellEditing(true)
	feed(s, "\x1b]133;A;redraw=0\a"+promptTop+"\r\n$ ls")
	s.Resize(8, 8)
	expectRows(t, s, "alice@al", "pha ~", "$ ls")
	feed(s, "\r\x1b[K$ ls") // its redraw
	s.Resize(40, 8)
	expectRows(t, s, promptTop, "$ ls")
}

// The pty is told of a new size only once the size settles, so a drag
// that goes on just as the shell was told has it drawing its prompt for
// one width on a grid of another. The rows are then kept as the shell
// counts them, not as the grid wrapped them; otherwise its next redraw
// went up too few rows and left a copy (or too many, and erased output).
func TestReflowPromptDrawnForAnotherWidth(t *testing.T) {
	for _, marks := range []bool{true, false} {
		// Narrower than the shell thinks: the first line wraps on the
		// grid, and is one row to the shell.
		p := newTwoLinePrompt(marks)
		s := p.s
		s.Resize(30, 8)
		s.PtySized(30) // the shell is told...
		s.Resize(9, 8) // ...and the drag goes on before it has drawn
		feed(s, fmt.Sprintf("\x1b[%dA", p.rowsAt(40)))
		p.knows = 30
		p.draw()
		s.Resize(8, 8)
		p.told(8)
		if got := allText(s); got != promptText {
			t.Errorf("marks %v, narrower:\n%s", marks, got)
		}
		s.Resize(40, 8)
		p.told(40)
		expectRows(t, s, "$ echo hi", "hi", promptTop, "#")

		// Wider than the shell thinks: one row on the grid, two to the
		// shell.
		p = newTwoLinePrompt(marks)
		s = p.s
		s.Resize(8, 8)
		s.PtySized(8)
		s.Resize(30, 8)
		feed(s, fmt.Sprintf("\x1b[%dA", p.rowsAt(40)))
		p.knows = 8
		p.draw()
		// The size settles with no further step: the shell is told.
		p.told(30)
		if got := allText(s); got != promptText {
			t.Errorf("marks %v, wider:\n%s", marks, got)
		}
		checkGrid(t, s)
	}
}

// bash without marks: it turns bracketed paste on before its prompt, and
// draws only the last row of the prompt again for a new size. The rows
// above are rewrapped, not cut (#252), also after a clear at the prompt.
func TestReflowBashPromptOfTwoLines(t *testing.T) {
	const top, end = "user@host ~", "$ ls"
	for _, before := range []string{"", "\x1b[H\x1b[2J" + top + "\r\n" + end} {
		s, _ := newTest(40, 6)
		s.PtySized(40)
		s.SetShellEditing(true)
		feed(s, "\x1b[?2004h"+top+"\r\n"+end+before)
		for _, w := range []int{8, 40, 5, 12, 40} {
			s.Resize(w, 6)
			s.PtySized(w)
			feed(s, "\r\x1b[K"+end)
			checkGrid(t, s)
			if got, want := allText(s), top+"\n"+end; strings.Join(logicalLines(s), "\n") != want {
				t.Fatalf("at %d columns, after %q:\n%s", w, before, got)
			}
		}
		expectRows(t, s, top, end)
		expectCursor(t, s, len(end), 1)
	}
}

// The typed line is still laid out as bash counts its rows when it was
// drawn for another width than the grid's.
func TestReflowBashLineDrawnForAnotherWidth(t *testing.T) {
	const top, end = "user@host ~", "$ echo abcdefghij klmnop"
	s, _ := newTest(40, 8)
	s.PtySized(40)
	s.SetShellEditing(true)
	s.Resize(10, 8) // the pty isn't told, and bash draws for 40 columns
	feed(s, "\x1b[?2004h"+top+"\r\n"+end)
	s.PtySized(10) // told: one row up to its count, the last of its prompt
	feed(s, "\r\x1b[K"+end)
	if got, want := strings.Join(logicalLines(s), "\n"), top+"\n"+end; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A job printed at the prompt in a window one row high, which is then made
// taller twice with nothing written in between: the prompt's row comes back
// from the history at the first, and is kept with the job's row at the
// second, which gets back what the first cut off it. Also with older lines
// that each new width numbers anew, and that fall out of a short history
// (#308).
func TestReflowKeepsPromptRowPulledFromHistory(t *testing.T) {
	older := strings.Repeat("an older line that wraps when narrow\r\n", 6)
	for _, c := range []struct {
		name, prompt string
		zsh          bool
	}{
		{"133 marks", "\x1b[?2004h\x1b]133;A\a$ cmd\r\n", false},
		{"zsh without marks", "\x1b[J$ cmd\x1b[?2004h\r\n", true},
	} {
		for _, job := range []string{"JOB", "JOBJOBJOBJOB", "JOB45"} {
			for _, back := range []int{3, 8, 100} {
				s := NewScreen(20, 1, &Options{Scrollback: back})
				s.SetShell(zshIf(c.zsh))
				s.Write([]byte(older + c.prompt + job))
				s.SetShellEditing(true)
				for _, size := range [][2]int{{5, 2}, {20, 3}, {5, 4}, {20, 5}} {
					s.Resize(size[0], size[1])
					got := logicalLines(s)
					i := slices.Index(got, "$ cmd")
					// Narrow, the job's row is cut until it is widened.
					want := job[:min(len(job), size[0])]
					if i < 0 || i+1 >= len(got) || !strings.HasPrefix(got[i+1], want) {
						t.Errorf("%s, %q, %d lines of history, %v: got %q", c.name, job, back, size, got)
					}
				}
			}
		}
	}
}

// Rows of a job's output that a Resize cut at the prompt, and that the
// shell does not draw again, are whole after whatever sizes follow: ones
// too low to hold them all, and ones taken as the shell redraws, which
// cuts the history's own rows too (#308).
func TestReflowCutRowsSurviveLaterSizes(t *testing.T) {
	const job = "JOB-ABCDEFGHIJKLMN"
	for _, c := range []struct {
		name  string
		rows  int
		sizes [][2]int
		// redraw is the size taken as the shell draws again, after them.
		redraw [2]int
	}{
		{"low windows", 4, [][2]int{{10, 1}, {20, 1}, {20, 6}}, [2]int{}},
		{"redraw wider", 4, [][2]int{{10, 4}}, [2]int{30, 4}},
		{"redraw lower", 4, [][2]int{{10, 4}}, [2]int{10, 2}},
		{"redraw at the same size", 4, [][2]int{{10, 4}}, [2]int{10, 4}},
		{"redraw from one row", 4, [][2]int{{10, 1}}, [2]int{30, 4}},
	} {
		s := NewScreen(20, c.rows, &Options{Scrollback: 100})
		s.PtySized(20)
		s.Write([]byte("\x1b[?2004h\x1b]133;A\a$ cmd\r\n" + job + "\r\n"))
		s.SetShellEditing(true)
		for _, size := range c.sizes {
			s.Resize(size[0], size[1])
			s.PtySized(size[0])
		}
		if w := c.redraw[0]; w > 0 {
			s.ResizeAtRedraw(w, c.redraw[1])
			s.Write([]byte("\r\x1b[K$ "))
			s.PtySized(w)
			s.SettleRedraw()
		}
		s.Resize(20, 6)
		if got := logicalLines(s); !slices.Contains(got, job) {
			t.Errorf("%s: got %q", c.name, got)
		}
	}
}

// Cut rows that start in the middle of a line in the history are laid out
// with the start of that line: the lines before it, which wait to be laid
// out at the new width, must end at the end of one. Reading them crashed
// (#308).
func TestReflowCutRowsFromTheMiddleOfALine(t *testing.T) {
	s := NewScreen(17, 2, &Options{Scrollback: 20})
	s.Write([]byte("\n"))
	s.SetShellEditing(true)
	s.Resize(7, 3)
	s.Write([]byte("\x1b[A" + strings.Repeat("x", 32) + "\x1b[2J"))
	s.ResizeAtRedraw(5, 4)
	s.Write([]byte("\n\x1b]133;A\a"))
	s.FinishResize()
	got := strings.Join(logicalLines(s), "")
	if n := strings.Count(got, "x"); n == 0 {
		t.Errorf("got %q", logicalLines(s))
	}
}

// Rows that a Resize cut are not made whole from before once the shell has
// erased them and drawn there again. The new drawing can be the start of
// the old row, wrapped: restoring the old one then left the second half on
// a row of its own, the shell counted one row too few above the cursor,
// and the top of its prompt stayed behind with every such drag.
func TestReflowKeepsNoCutRowsTheShellErased(t *testing.T) {
	const head, line = "~/project", "> echo some typed text"
	drawing := "\x1b]133;A\a\r\n" + head + "\r\n" + line
	s, _ := newTest(40, 8)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.PtySized(40)
	feed(s, "output\r\n"+drawing)
	// The shell is told of 30 columns, but the grid is at 14 by the time
	// its drawing for that width arrives.
	s.Resize(30, 8)
	s.PtySized(30)
	s.Resize(14, 8)
	feed(s, "\r\x1b[2A\x1b[J"+drawing)
	// It counts two rows up, which holds only if its line is one row again
	// at the width it knows.
	s.Resize(12, 8)
	s.PtySized(12)
	feed(s, "\r\x1b[2A\x1b[J"+drawing)
	s.Resize(40, 8)
	s.PtySized(40)
	feed(s, "\r\x1b[3A\x1b[J"+drawing)
	if got, want := allText(s), "output\n\n"+head+"\n"+line; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A typed line that fills its row leaves the cursor on a row of its own after a
// Resize. An erase there is below the line, whose cut end still comes back.
func TestReflowEraseBelowAFullTypedLine(t *testing.T) {
	const line = "% abcdefghijklmnopqr"
	s, _ := newTest(len(line), 8)
	s.SetScrollback(50)
	s.SetShell(ShellZsh)
	s.SetShellEditing(true)
	s.PtySized(len(line))
	feed(s, "out\r\n\x1b]133;A\a\x1b[?2004h"+line)
	s.Resize(10, 8)
	feed(s, "\x1b[J")
	s.Resize(len(line), 8)
	if got, want := allText(s), "out\n"+line; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// In a window too low for the prompt its first rows are in the history, where
// zsh can't reach them: it goes up to the top of the screen and draws all of it
// again from there. The old rows are dropped, not left above the new ones.
func TestReflowDropsPromptRowsZshCannotReach(t *testing.T) {
	const head, line = "~/project", "> typed"
	drawing := "\x1b[J\x1b]133;A\a\r\n" + head + "\r\n" + line
	s, _ := newTest(30, 8)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.PtySized(30)
	feed(s, "output\r\n\r"+drawing+"\x1b[?2004h")
	for _, rows := range []int{2, 8} {
		s.Resize(30, rows)
		s.PtySized(30)
		feed(s, "\r\x1b[2A"+drawing)
	}
	if got, want := allText(s), "output\n\n"+head+"\n"+line; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Rows in the history are not dropped when something else has printed since the
// prompt was drawn: it may be among them.
func TestReflowKeepsRowsAfterOtherOutput(t *testing.T) {
	const head, line = "~/project", "> typed"
	drawing := "\x1b[J\x1b]133;A\a\r\n" + head + "\r\n" + line
	s, _ := newTest(30, 8)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.PtySized(30)
	feed(s, "output\r\n\r"+drawing+"\x1b[?2004h")
	feed(s, "\r\njob one\r\njob two\r\njob three\r\n")
	s.Resize(30, 2)
	s.PtySized(30)
	feed(s, "\r\x1b[2A"+drawing)
	got := allText(s)
	for _, want := range []string{"output", "job one", "job two"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is gone:\n%s", want, got)
		}
	}
}

// Nor are they when a job has printed without a line break, or when the prompt
// began on the row where a command's output ended.
func TestReflowKeepsOutputNextToUnreachedPrompt(t *testing.T) {
	const mark, prompt = "\x1b]133;A\a", "\r\n~/project\r\n> typed"
	job := strings.Repeat("j", 60) // two rows
	for _, c := range []struct{ name, out, keeps string }{
		{"a job", "output\r\n\r\x1b[J" + mark + prompt + "\x1b[?2004h" + job, "typed" + job[:20]},
		{"no line break", "output\r\nthe end" + mark + prompt + "\x1b[?2004h", "the end"},
	} {
		s, _ := newTest(30, 8)
		s.SetScrollback(100)
		s.SetShellEditing(true)
		s.SetShell(ShellZsh)
		s.PtySized(30)
		feed(s, c.out)
		s.Resize(30, 2)
		s.PtySized(30)
		feed(s, "\r\x1b[2A\x1b[J"+mark+prompt)
		if got := allText(s); !strings.Contains(got, c.keeps) {
			t.Errorf("%s: %q is gone:\n%s", c.name, c.keeps, got)
		}
	}
}

// Once rows were dropped, a cleared screen still grows at the bottom only.
func TestReflowGrowsAfterDroppedPromptRows(t *testing.T) {
	const drawing = "\x1b[J\x1b]133;A\a\r\n~/project\r\n> typed"
	s, _ := newTest(30, 8)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.PtySized(30)
	feed(s, "output\r\n\r"+drawing+"\x1b[?2004h")
	for _, rows := range []int{2, 8} {
		s.Resize(30, rows)
		s.PtySized(30)
		feed(s, "\r\x1b[2A"+drawing)
	}
	feed(s, "\x1b[?2004l\r\r\n\x1b]133;C\a\x1b[H\x1b[2Jtop\r\n")
	s.Resize(30, 12)
	if got := strings.TrimSpace(rowText(s, 0)); got != "top" {
		t.Errorf("the first row is %q, want %q", got, "top")
	}
}
