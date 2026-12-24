package vt

import (
	"strings"
	"testing"
)

// zsh ends output without a line break by filling the row with blanks, which
// go on in the row its prompt then starts on. The prompt is a line of its own
// all the same: a line taller than the window starts with it at a Resize, and
// not with the output, which zsh would then erase (#335).
func TestPromptIsItsOwnLine(t *testing.T) {
	text := func(s *Screen) string {
		var all []string
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			all = append(all, strings.TrimRight(s.Text(Pos{n, 0}, Pos{n, s.cols - 1}), " "))
		}
		return strings.TrimRight(strings.Join(all, "|"), "|")
	}
	for _, mark := range []bool{true, false} {
		s := NewScreen(12, 4, &Options{Scrollback: 100})
		s.PtySized(12)
		s.SetEraseStartsPrompt(!mark)
		s.SetShellEditing(true)
		prompt := "\x1b[J$ "
		if mark {
			prompt = "\x1b[J\x1b]133;A\a$ "
		}
		s.Write([]byte("output#" + strings.Repeat(" ", 11) + "\r \r" + prompt + "\x1b[?2004h" + strings.Repeat("word ", 12)))
		if s.prompt.at.Line >= s.hist.total {
			t.Fatal("the line is not taller than the window")
		}
		s.Resize(20, 4)
		s.PtySized(20)
		s.Write([]byte("\x1b[5A\r" + prompt + strings.Repeat("word ", 12)))
		want := "output#|$ word word word wor|d word word word wor|d word word word wor|d"
		if got := text(s); got != want {
			t.Errorf("mark %v:\ngot  %q\nwant %q", mark, got, want)
		}
	}
}
