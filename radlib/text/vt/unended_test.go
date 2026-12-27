package vt

import (
	"fmt"
	"strings"
	"testing"
)

// zsh and fish print a mark and spaces before a prompt, so that output without a
// line break at its end stays. That also works on a grid wider than they know.
func TestOutputWithoutLineBreak(t *testing.T) {
	zsh := func(cols int) string {
		return "\x1b[1m\x1b[7m%\x1b[27m\x1b[1m\x1b[0m" + strings.Repeat(" ", cols-1) + "\r \r\r\x1b[0m\x1b[27m\x1b[24m\x1b[J$ "
	}
	fish := func(cols int) string {
		return "\x1b[2m⏎\x1b(B\x1b[m" + strings.Repeat(" ", cols-1) + "\r⏎ \r\x1b[K$ "
	}
	mark := func(m string, cols int) string { // zsh's PROMPT_EOL_MARK
		return m + strings.Repeat(" ", cols-len(m)) + "\r" + strings.Repeat(" ", len(m)) + "\r\x1b[J$ "
	}
	for _, tc := range []struct {
		name string
		cols []int // told to the shell, the last one also the grid's
		in   string
		want string
	}{
		{"zsh", []int{20, 30}, "out" + zsh(20), "out%\n$"},
		{"zsh, some widths ago", []int{20, 22, 25, 28, 30}, "out" + zsh(20), "out%\n$"},
		{"zsh, it knows the width", []int{20, 30}, "out" + zsh(30), "out%\n$"},
		{"zsh, up to the last column", []int{20, 30}, "out4567890" + zsh(20), "out4567890%\n$"},
		{"zsh, one more", []int{20, 30}, "out45678901" + zsh(20), "out45678901%\n$"},
		{"zsh, after a line break", []int{20, 30}, "out\r\n" + zsh(20), "out\n$"},
		{"zsh, nothing before it", []int{20, 30}, zsh(20), "$"},
		{"zsh, one character", []int{20, 30}, "o" + zsh(20), "o%\n$"},
		{"fish", []int{20, 30}, "out" + fish(20), "out⏎\n$"},
		{"fish, after a line break", []int{20, 30}, "out\r\n" + fish(20), "out\n$"},
		{"a longer mark", []int{20, 30}, "out" + mark("<eol>", 20), "out<eol>\n$"},
		{"a longer mark, after a line break", []int{20, 30}, "out\r\n" + mark("<eol>", 20), "out\n$"},
		{"no mark", []int{20, 30}, "out" + mark("", 20), "out\n$"},
		{"at the bottom", []int{20, 30}, "1\r\n2\r\n3\r\n4\r\n5\r\nout" + zsh(20), "1\n2\n3\n4\n5\nout%\n$"},

		// What only looks like it.
		{"a width it was never told", []int{20, 30}, "out" + zsh(24), "$"},
		{"a prompt in a very narrow window", []int{1, 2, 30}, "$ \r \r$ x", "$ x"},
		{"the same, no mark", []int{1, 2, 30}, "$ \r\r$ x", "$ x"},
		{"a line being edited", []int{20, 30}, "\x1b[?2004h$ ab" + strings.Repeat(" ", 20) + "\r\r$ abc", "$ abc"},
		{"a progress bar", []int{20, 30}, "[##        ]  20%   \r[###       ]  30%   \r", "[###       ]  30%"},
		{"a line cleared", []int{20, 30}, "20%\r" + strings.Repeat(" ", 20) + "\r30%", "30%"},
		{"a line cleared twice", []int{20, 30}, "wait" + strings.Repeat(" ", 16) + "\r" + strings.Repeat(" ", 20) + "\rdone", "done"},
		{"a spinner", []int{20, 30}, "a" + strings.Repeat(" ", 20) + "\r|\r/\r", "/"},
	} {
		for _, told := range []bool{true, false} { // whether the front end calls PtySized
			for _, whole := range []bool{true, false} {
				s := NewScreen(tc.cols[0], 5, &Options{Scrollback: 100})
				for _, c := range tc.cols {
					s.Resize(c, 5)
					if told {
						s.PtySized(c)
					}
				}
				if whole {
					s.Write([]byte(tc.in))
				} else {
					for i := range len(tc.in) {
						s.Write([]byte{tc.in[i]})
					}
				}
				got := ""
				for l := s.FirstLine(); l <= s.LastLine(); l++ {
					got += strings.TrimRight(strings.TrimRight(s.Text(Pos{l, 0}, Pos{l, 29}), "\n"), " ") + "\n"
				}
				if got = strings.TrimRight(got, "\n"); got != tc.want {
					t.Errorf("%s (PtySized %v, in one Write %v): %q, want %q", tc.name, told, whole, got, tc.want)
				}
			}
		}
	}
}

// The start of the row, which the shell overwrites before it is known what it
// does, comes back as it was.
func TestOutputWithoutLineBreakStyle(t *testing.T) {
	s := NewScreen(20, 5, nil)
	s.Resize(30, 5)
	fmt.Fprintf(s, "\x1b[31m世界\x1b[m out%%%s\r \r", strings.Repeat(" ", 19))
	if got := s.Line(0); s.CellText(got[0]) != "世" || got[0].Width != 2 || got[1].Width != 0 || got[0].Style.FG == (Style{}).FG {
		t.Errorf("the first cells are %+v %+v", got[0], got[1])
	}
	if x, y := s.Cursor(); x != 0 || y != 1 {
		t.Errorf("the cursor is at %d,%d", x, y)
	}
}
