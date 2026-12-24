package vt_test

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt"
)

// rowTexts is the text of the screen's first n rows, with a "+" after a
// row that goes on in the next.
func rowTexts(s *vt.Screen, n int) []string {
	cols, _ := s.Size()
	var out []string
	for y := range n {
		var b strings.Builder
		for x := range cols {
			b.WriteString(s.CellText(s.Cell(x, y)))
		}
		l := strings.TrimRight(b.String(), " ")
		if s.Cell(cols-1, y).Wrapped {
			l += "+"
		}
		out = append(out, l)
	}
	return out
}

// The bytes are what bash 5.3.15 wrote for a coloured prompt of 72 columns
// with 53 columns typed. When the command line wraps in a narrow window,
// readline ends one of the rows with CR LF CR itself, as it miscounts the
// columns of a prompt with invisible characters. It still counts all five
// rows.
func TestBashRowBreakInWrappedPrompt(t *testing.T) {
	const prompt = "\x1b[32mradon@radon\x1b[0m \x1b[34m~/some/long/directory/name/for/wrapping\x1b[0m (git-branch-name) $ "
	const up4 = "\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r"
	for _, c := range []struct{ name, brk string }{{"readline's break", "\r\n\r"}, {"terminal's wrap", ""}} {
		for _, late := range []bool{false, true} {
			for _, paste := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/late=%v/paste=%v", c.name, late, paste), func(t *testing.T) {
					s := vt.NewScreen(127, 30, &vt.Options{Scrollback: 100})
					s.PtySized(127)
					resize := func(cols int) {
						if late {
							s.ResizeAtRedraw(cols, 30)
						} else {
							s.Resize(cols, 30)
						}
						s.PtySized(cols)
					}
					wide := prompt + "echo unfinished input line that is typed and not sent"
					out := "out1\r\nout2\r\nout3\r\nout4\r\n"
					if paste {
						out += "\x1b[?2004h"
					}
					s.Write([]byte(out + wide))
					s.SetShellEditing(true)
					up := "\r\x1b[K\r"
					for range 3 {
						resize(31)
						s.Write([]byte(up + prompt + "echo unfinished input" + c.brk + " line that is typed and not sent"))
						resize(127)
						s.Write([]byte(up4 + wide))
					}
					want := []string{"out1", "out2", "out3", "out4", "radon@radon ~/some/long/directory/name/for/wrapping (git-branch-name) $ echo unfinished input line that is typed and not sent", ""}
					if got := rowTexts(s, 6); strings.Join(got, "\n") != strings.Join(want, "\n") {
						t.Errorf("got\n%s", strings.Join(got, "\n"))
					}
				})
			}
		}
	}
}

// What bash 5.3.15 wrote in the same way, in cases where more than one of the
// line's logical lines, or its start in the history, has to be known.
func TestBashRowsOfTheLine(t *testing.T) {
	const prompt = "\x1b[32mradon@radon\x1b[0m \x1b[34m~/some/long/directory/name/for/wrapping\x1b[0m (git-branch-name) $ "
	const line = "echo unfinished input line that is typed and not sent"
	up := func(n int) string { return "\r\x1b[K\r" + strings.Repeat("\x1b[A\x1b[K\r", n) }
	for _, c := range []struct {
		name                  string
		narrow, rows          int
		typed, narrower, back string // the drawings at each size
	}{
		{
			"taller than the window", 12, 6, line,
			"\r\x1b[K\r\x1b[H\x1b[2J" + prompt + "echo unfinis\r\n\rhed input line that is typed and not sent",
			up(10) + prompt + line,
		},
		{
			"several lines", 31, 40, "echo unfinished input line that\r\n\recho $f",
			up(1) + prompt + "echo unfinished input\r\n\r line that\r\n\recho $f",
			up(4) + prompt + "echo unfinished input line that\r\n\recho $f",
		},
		{
			"several lines, one empty", 31, 40, "echo unfinished input line that\r\n\r\n\recho $f",
			up(2) + prompt + "echo unfinished input\r\n\r line that\r\n\r\n\recho $f",
			up(5) + prompt + "echo unfinished input line that\r\n\r\n\recho $f",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := vt.NewScreen(127, c.rows, &vt.Options{Scrollback: 100})
			s.PtySized(127)
			for i := range 20 {
				fmt.Fprintf(s, "out%d\r\n", i+10)
			}
			s.Write([]byte("\x1b[?2004h" + prompt + c.typed))
			s.SetShellEditing(true)
			for range 3 {
				s.Resize(c.narrow, c.rows)
				s.PtySized(c.narrow)
				s.Write([]byte(c.narrower))
				s.Resize(127, c.rows)
				s.PtySized(127)
				s.Write([]byte(c.back))
			}
			var all []string
			for n := s.FirstLine(); n <= s.LastLine(); n++ {
				var b strings.Builder
				for _, c := range s.AbsLine(n) {
					b.WriteString(s.CellText(c))
				}
				all = append(all, strings.TrimRight(b.String(), " "))
			}
			for i := range 20 {
				if want := fmt.Sprintf("out%d", i+10); i >= len(all) || all[i] != want {
					t.Fatalf("no %s in\n%s", want, strings.Join(all, "\n"))
				}
			}
		})
	}
}

// What counts as readline's break and what does not.
func TestRowBreak(t *testing.T) {
	const at = "\x1b[?2004h$ "
	for _, c := range []struct {
		name, in string
		want     bool
	}{
		{"readline", at + "12345678\r\n\rnext", true},
		{"with a colour after it", at + "12345678\r\n\r\x1b[0;32mnext", true},
		{"with a colour before it", at + "12345678\x1b[0m\r\n\rnext", true},
		{"at the last row", "\r\n\r\n\r\n" + at + "12345678\r\n\rnext", true},
		{"a line of output", at + "12345678\r\nnext", false},
		{"a line of output and an empty one", at + "12345678\r\n\r\nnext", false},
		{"a row that is not full", at + "1234567\r\n\rnext", false},
		{"written over", at + "12345678\rx\r\n\rnext", false},
		{"an erase", at + "12345678\r\n\r\x1b[Knext", false},
		{"the cursor moved", at + "12345678\r\n\r\x1b[Cnext", false},
		{"moved before the line break", at + "12345678\r\x1b[A\n\rnext", false},
		{"a command's output", at + "\x1b[?2004l\r1234567890\r\n\rnext", false},
		{"the alternate screen", at + "\x1b[?1049h\x1b[H1234567890\r\n\rnext", false},
		{"a line of output, a full one after it", at + "\r\n1234567890\r\n\rnext", false},
		{"a scroll region", at + "\x1b[1;2r1234567890\r\n\rnext", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			whole := vt.NewScreen(10, 4, &vt.Options{Scrollback: 10})
			whole.Write([]byte(c.in))
			bytewise := vt.NewScreen(10, 4, &vt.Options{Scrollback: 10})
			for i := range len(c.in) {
				bytewise.Write([]byte{c.in[i]})
			}
			for i, s := range []*vt.Screen{whole, bytewise} {
				got := false
				for _, l := range rowTexts(s, 4) {
					got = got || strings.HasSuffix(l, "+")
				}
				if got != c.want {
					t.Errorf("screen %d: joined %v, want %v: %q", i, got, c.want, rowTexts(s, 4))
				}
			}
		})
	}

	// A resize in the middle of it: the row may no longer be the one above.
	s := vt.NewScreen(10, 4, &vt.Options{Scrollback: 10})
	s.Write([]byte(at + "12345678\r\n\r"))
	s.Resize(8, 4)
	before := rowTexts(s, 4)
	s.Write([]byte("next"))
	for y, l := range rowTexts(s, 4) {
		if strings.HasSuffix(l, "+") != strings.HasSuffix(before[y], "+") {
			t.Errorf("row %d joined after a resize: %q, before %q", y, l, before[y])
		}
	}
}

// allRows is the text of the history and the screen, a line for each row.
func allRows(s *vt.Screen) string {
	var all []string
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		var b strings.Builder
		for _, c := range s.AbsLine(n) {
			if c.Width > 0 {
				b.WriteString(s.CellText(c))
			}
		}
		all = append(all, strings.TrimRight(b.String(), " "))
	}
	return strings.Join(all, "\n")
}

// A pasted loop under a prompt of two rows, of which bash draws only the last
// again. When the loop no longer fits in the window, bash 5.3 clears it.
func TestBashClearsUnderPromptOfTwoRows(t *testing.T) {
	const cmd = "for f in a b c d; do\r\n\recho one unfinished line $f\r\n\recho two unfinished line $f\r\n\recho three\r\n\rdone"
	const up4 = "\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r"
	s := vt.NewScreen(80, 14, &vt.Options{Scrollback: 100})
	s.PtySized(80)
	s.Write([]byte("K1\r\nK2\r\nK3\r\nK4\r\nK5\r\n\x1b[?2004hme@host ~/dir\r\r\n$ " + cmd))
	s.SetShellEditing(true)
	for _, c := range []struct {
		cols  int
		clear string
	}{{60, ""}, {8, "\x1b[H\x1b[2J"}} {
		s.Resize(c.cols, 14)
		s.PtySized(c.cols)
		s.Write([]byte(up4 + c.clear + "$ " + cmd))
	}
	if got := allRows(s); !strings.HasPrefix(got, "K1\nK2\nK3\nK4\nK5\nme@host") {
		t.Errorf("got\n%s", got)
	}
}

// What a background job prints below the prompt can end in a line break like
// readline's, or in none. Resize may take it for the line being edited, but
// when the shell draws again further down, it is whole.
func TestJobOutputAtPromptStaysWhole(t *testing.T) {
	const long = "Downloading a file with a long name to somewhere END1"
	for _, c := range []struct{ name, job string }{
		{"progress", long + "\r\n\r 10%\r 20%"},
		{"rows that end in LF CR", long + "\r\n\r" + strings.ReplaceAll(long, "1", "2") + "\r\n\rnext"},
		{"unbroken text", long + strings.ReplaceAll(long, "1", "2") + long},
	} {
		for _, rows := range []int{4, 12} {
			t.Run(fmt.Sprintf("%s/%d", c.name, rows), func(t *testing.T) {
				s := vt.NewScreen(60, rows, &vt.Options{Scrollback: 100})
				s.PtySized(60)
				s.Write([]byte("out1\r\nout2\r\n\x1b[?2004h$ " + c.job))
				s.SetShellEditing(true)
				for range 2 {
					for _, cols := range []int{40, 20, 60} {
						s.Resize(cols, rows)
						s.PtySized(cols)
						s.Write([]byte("\r\x1b[K\r$ "))
					}
				}
				got := strings.ReplaceAll(allRows(s), "\n", "")
				if !strings.Contains(got, "out1") || !strings.Contains(got, "out2") {
					t.Errorf("output is gone:\n%s", allRows(s))
				}
				got = strings.ReplaceAll(got, " ", "")
				want := strings.Count(c.job, "somewhere END")
				if c.name == "unbroken text" {
					want-- // bash erases the row its cursor is on
				}
				if n := strings.Count(got, "somewhereEND"); n < want {
					t.Errorf("%d of %d lines are whole:\n%s", n, want, allRows(s))
				}
			})
		}
	}
}

// A pasted command can end in a line break: the row it goes to is empty, and
// the shell's too.
func TestBashLineEndsInEmptyRow(t *testing.T) {
	s := vt.NewScreen(70, 20, &vt.Options{Scrollback: 100})
	s.PtySized(70)
	const cmd = "$ echo one two three four five six\r\n\r"
	s.Write([]byte("out1\r\nout2\r\nout3\r\n\x1b[?2004h" + cmd))
	s.SetShellEditing(true)
	for _, c := range []struct{ cols, up int }{{20, 1}, {70, 2}, {12, 1}, {70, 3}} {
		s.Resize(c.cols, 20)
		s.PtySized(c.cols)
		s.Write([]byte("\r\x1b[K\r" + strings.Repeat("\x1b[A\x1b[K\r", c.up) + cmd))
	}
	if got := allRows(s); !strings.HasPrefix(got, "out1\nout2\nout3\n$ echo one two three four five six\n") {
		t.Errorf("got\n%s", got)
	}
}

// The text of a job's rows is not lost when its progress display goes on
// between two sizes, when the rows have left the screen or when a wide
// character is at the edge.
func TestJobRowsCutTwice(t *testing.T) {
	const answer = "\r\x1b[K\r$ "
	for _, c := range []struct {
		name, job string
		steps     []any // a size or output
		limit     int
	}{
		{"output between two sizes", "Downloading a long name END1", []any{[2]int{25, 8}, "\r 11%", [2]int{18, 8}, answer}, 100},
		{"rows in the history", "Downloading a long name END1", []any{[2]int{20, 1}, answer}, 100},
		{"output before the answer", "Downloading a long name END1", []any{[2]int{20, 4}, "\r\nx1\r\nx2\r\nx3\r\nx4\r\nx5\r\n", answer}, 100},
		{"little history", "Downloading a long name END1", []any{[2]int{20, 8}, answer}, 5},
		{"no history", "Downloading a long name END1", []any{[2]int{20, 8}, answer}, 0},
		{"wide characters", "日本日本日本日本日本日本", []any{[2]int{11, 8}, answer}, 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := vt.NewScreen(40, 8, &vt.Options{Scrollback: c.limit})
			s.PtySized(40)
			s.Write([]byte("\x1b[?2004h$ " + c.job + "\r\n\r 10%"))
			s.SetShellEditing(true)
			for _, st := range c.steps {
				switch st := st.(type) {
				case string:
					s.Write([]byte(st))
				case [2]int:
					s.Resize(st[0], st[1])
					s.PtySized(st[0])
				}
			}
			for n := s.FirstLine(); n <= s.LastLine(); n++ {
				l := s.AbsLine(n)
				if l[len(l)-1].Width == 2 || l[0].Width == 0 {
					t.Errorf("row %d has half of a wide character", n)
				}
			}
			all := strings.NewReplacer("\n", "", " ", "").Replace(allRows(s))
			if want := strings.ReplaceAll(c.job, " ", ""); !strings.Contains(all, want) {
				t.Errorf("no %q in\n%s", c.job, allRows(s))
			}
		})
	}
}
