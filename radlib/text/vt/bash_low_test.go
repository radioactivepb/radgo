package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// lowBash draws as bash 5.2 does for a new size: it erases its last row, goes
// up over its line by the rows it counted when it drew that last, erasing each,
// and prints all of the line again, or, where the window has no room for that,
// "<" and the end of it. With breaks it ends the first row itself, as it does where
// it is wrong about the column. With pieces the mark at the end of the prompt and
// what is typed come in a Write of their own. With clears it erases the whole
// screen before it draws a line taller than the window, as bash 5.3 does.
type lowBash struct {
	s          *Screen
	late       bool // ResizeAtRedraw, as RadUI's terminal widget does
	line       string
	typed      string // the end of line
	cols, rows int    // of its last drawing
	lowBashWays
}

type lowBashWays struct{ breaks, pieces, clears bool }

func (b *lowBash) resize(cols, rows int) {
	b.s.SetShellEditing(true)
	if b.late {
		b.s.ResizeAtRedraw(cols, rows)
	} else {
		b.s.Resize(cols, rows)
	}
}

// draws is bash's answer to the last of the sizes given.
func (b *lowBash) draws(cols, rows int) {
	if !b.late {
		b.s.PtySized(cols)
	}
	out := "\r\x1b[K" + strings.Repeat("\r\x1b[A\x1b[K", b.rows-1) + "\r"
	const mark = "\x1b]133;B\a"
	line := b.line
	switch n := cols * rows; {
	case len(line) <= n:
	case b.clears && rows > 1:
		out += "\x1b[H\x1b[2J"
	default:
		line = "<" + line[len(line)-n+2:]
	}
	first := 0
	if b.breaks && len(line) > cols {
		first = min(b.cols, cols)
		out += line[:first] + "\r\n\r"
		line = line[first:]
	}
	b.cols, b.rows = cols, (len(line)-1)/cols+1+min(first, 1)
	if i := len(line) - len(b.typed); line[0] != '<' && i > 0 {
		out += line[:i]
		line = mark + line[i:]
		if b.pieces {
			b.s.Write([]byte(out))
			out = ""
		}
	}
	b.s.Write([]byte(out + line))
}

func newLowBash(t *testing.T, late bool, typed string) *lowBash {
	const host = "user@host:~/some/long/directory/of/a/project$ "
	s := NewScreen(60, 12, &Options{Scrollback: 1000})
	s.SetShell(ShellBash)
	s.PtySized(60)
	for i := range 20 {
		fmt.Fprintf(s, "line %d\r\n", i)
	}
	fmt.Fprintf(s, "\x1b[?2004h\x1b]133;A;redraw=0\a%s\x1b]133;B\a", host)
	s.Write([]byte(typed))
	return &lowBash{s: s, late: late, line: host + typed, typed: typed, cols: 60, rows: (len(host+typed)-1)/60 + 1}
}

func eachWay(t *testing.T, f func(t *testing.T, late bool)) {
	t.Run("Resize", func(t *testing.T) { f(t, false) })
	t.Run("ResizeAtRedraw", func(t *testing.T) { f(t, true) })
}

// TestBashLowWindow: in a window with fewer rows than bash's line, the first of
// them are in the history, where bash can't go. When it draws the line again,
// they don't stay above it, and all the output does (radgo #667).
func TestBashLowWindow(t *testing.T) {
	const typed = "echo a line that is typed and not sent"
	for _, sizes := range [][][2]int{
		{{20, 3}, {60, 12}},
		{{20, 5}, {30, 2}, {60, 12}},
		{{12, 2}, {25, 3}, {60, 12}}, // no room for all of the line: "<"
		{{30, 1}, {14, 4}, {9, 3}, {40, 6}, {60, 12}},
		{{16, 6}, {16, 2}, {16, 6}, {60, 12}},
	} {
		for _, ways := range []lowBashWays{{}, {breaks: true}, {pieces: true}, {clears: true}, {pieces: true, clears: true}} {
			eachWay(t, func(t *testing.T, late bool) {
				b := newLowBash(t, late, typed)
				want := logicalLines(b.s)
				for range 3 {
					for i, z := range sizes {
						b.lowBashWays = ways
						b.breaks = ways.breaks && i < len(sizes)-1
						b.resize(z[0], z[1])
						b.draws(z[0], z[1])
					}
				}
				if got := logicalLines(b.s); !slices.Equal(got, want) {
					t.Errorf("%v, %+v:\n%s\n-- want:\n%s", sizes, ways, lastLines(got), lastLines(want))
				}
			})
		}
	}
}

// A job can print into the line without a line break, which looks like typing.
// What bash doesn't draw again is not taken for its own.
func TestBashLowWindowKeepsJobsWords(t *testing.T) {
	eachWay(t, func(t *testing.T, late bool) {
		b := newLowBash(t, late, "echo typed")
		b.s.Write([]byte(" job-1 of a job that prints a long text into the line and ends no row of it"))
		b.resize(15, 2)
		b.draws(15, 2)
		b.resize(60, 12)
		b.draws(60, 12)
		if got := strings.Join(logicalLines(b.s), "\n"); !strings.Contains(got, "job-1") || !strings.HasSuffix(got, b.line) {
			t.Errorf("got:\n%s", got)
		}
	})
}

// A job's lines below bash's put the cursor further down than bash knows, and in
// a window that has become wider bash's line has fewer rows than bash goes up.
// Neither takes it above the row where it started to draw.
func TestBashStaysBelowOutput(t *testing.T) {
	b := newLowBash(t, false, "echo typed")
	b.s.Write([]byte("\r\njob 1\r\n"))
	b.resize(9, 12)
	b.draws(9, 12)
	b.s.Write([]byte("\r\njob 2\r\n")) // bash erases this one itself
	b.resize(60, 12)
	b.draws(60, 12)
	got := logicalLines(b.s)
	want := []string{"job 1"}
	for i := range 20 {
		want = append(want, fmt.Sprintf("line %d", i))
	}
	for _, l := range want {
		if !slices.Contains(got, l) {
			t.Errorf("%q is gone:\n%s", l, lastLines(got))
		}
	}
}

// What bash has left of its line is looked for while the line is edited, not
// once it runs: a command can print the same text.
func TestBashLowWindowAfterCommand(t *testing.T) {
	eachWay(t, func(t *testing.T, late bool) {
		b := newLowBash(t, late, "echo typed")
		b.resize(15, 2)
		b.draws(15, 2)
		b.s.Write([]byte("\r\n\x1b[?2004l\r\x1b]133;C\a" + b.line + "\r\n\x1b]133;D;0\a\x1b[?2004h\x1b]133;A;redraw=0\a" + b.line))
		b.rows = (len(b.line)-1)/15 + 1
		b.resize(60, 12)
		b.draws(60, 12)
		if n := strings.Count(strings.Join(logicalLines(b.s), "\n"), b.line); n < 2 {
			t.Errorf("%d of the output and the line:\n%s", n, lastLines(logicalLines(b.s)))
		}
	})
}
