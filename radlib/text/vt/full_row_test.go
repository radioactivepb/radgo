package vt

import (
	"fmt"
	"strings"
	"testing"
)

// zsh whose prompt and line exactly fill their last row sends a space, CR
// and EL 0, and counts itself on the row after. Drawn for one width on a grid
// of another that is not where the grid has it, and the next size must not
// cost a line of output for it (#528).
func TestResizeFullZshRow(t *testing.T) {
	const out = "out 1\r\nout 2\r\nout 3\r\n"
	prompt := "\x1b[J\x1b]133;A\a$ \x1b]133;B\a"
	text := strings.Repeat("abcdefghi ", 12)
	for _, erase := range []bool{true, false} { // not erased: only the cursor counts
		for drawn := 12; drawn <= 34; drawn++ {
			for grid := 12; grid <= 34; grid++ {
				for i, more := range []string{"", "x", "xyz", "", "x", "xyz", "", "x", "xyz"} {
					rows := i/3 + 1
					typed := text[:rows*drawn-2]
					s := NewScreen(drawn+1, 9, &Options{Scrollback: 100})
					s.SetEraseStartsPrompt(true)
					s.SetShellEditing(true)
					s.PtySized(drawn + 1)
					s.Write([]byte(out + prompt + typed))
					s.Resize(drawn, 9)
					s.PtySized(drawn)
					s.Resize(grid, 9)
					end := " \r"
					if erase {
						end += "\x1b[K"
					}
					up := "\r" + strings.Repeat("\x1b[A", (rows*drawn-1)/(drawn+1))
					s.Write([]byte(up + prompt + typed + end + more))
					to := 40 - 29*(grid%2) // 40 or 11
					s.Resize(to, 9)
					name := fmt.Sprintf("drawn %d, grid %d, erased %v, %q", drawn, grid, erase, more)
					// What the shell counts: rows full rows, and its cursor below.
					if got := s.hist.total + int64(s.cur.y) - s.prompt.at.Line; got != int64(rows) || s.cur.x != len(more) {
						t.Errorf("%s: the cursor is %d rows below the prompt, in column %d; want %d, %d", name, got, s.cur.x, rows, len(more))
					}
					s.PtySized(to)
					s.Write([]byte("\r" + strings.Repeat("\x1b[A", rows) + prompt + typed + more))
					if got, want := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: to}), strings.ReplaceAll(out, "\r", "")+"$ "+typed+more; strings.TrimRight(got, " \n") != strings.TrimRight(want, " ") {
						t.Errorf("%s: got\n%s\nwant\n%s", name, got, want)
					}
					if t.Failed() {
						return
					}
				}
			}
		}
	}
}

// The example of #528.
func TestResizeFullZshRowLosesNothing(t *testing.T) {
	s := NewScreen(26, 6, &Options{Scrollback: 100})
	s.SetEraseStartsPrompt(true)
	s.SetShellEditing(true)
	s.PtySized(26)
	typed := strings.Repeat("abcdefghi ", 5)[:48] // 50 with the prompt: two full rows of 25
	prompt := "\x1b[J\x1b]133;A\a$ \x1b]133;B\a"
	s.Write([]byte("out 1\r\nout 2\r\nout 3\r\n" + prompt + typed))
	s.Resize(25, 6)
	s.PtySized(25)
	s.Resize(24, 6) // the drag goes on; zsh now draws for 25
	s.Write([]byte("\r\x1b[A" + prompt + typed + " \r\x1b[K"))
	s.Resize(23, 6)
	s.PtySized(23)
	s.Write([]byte("\r\x1b[A\x1b[A" + prompt + typed))
	want := "out 1\nout 2\nout 3\n$ " + typed
	if got := strings.TrimRight(s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 23}), "\n"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// bash without prompt marks, as recorded: it draws for 30 columns when the
// grid has 31 already. Its line fills three rows of 30.
func TestResizeFullBashRow(t *testing.T) {
	s := NewScreen(32, 8, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.PtySized(32)
	typed := strings.Repeat("abcdefghi ", 9)[:88]
	erase := "\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r"
	s.Write([]byte("out 1\r\nout 2\r\nout 3\r\n\x1b[?2004h$ " + typed))
	s.Resize(30, 8)
	s.PtySized(30)
	s.Resize(31, 8)
	s.Write([]byte(erase + "$ " + typed + " \r"))
	s.Resize(33, 8)
	s.PtySized(33)
	s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r$ " + typed))
	want := "out 1\nout 2\nout 3\n$ " + typed
	if got := strings.TrimRight(s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 33}), "\n"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
