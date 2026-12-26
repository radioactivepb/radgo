package vt

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// A recording from RadTerm on KDE: zsh 5.9 with a prompt of a blank line and
// two rows, its window dragged by the corner to 9x3 and back to 66x19. Each
// line of testdata/redrawn-prompt.txt is what was done to the screen: a new
// screen (n), scrollback (s), grapheme widths (g), cell size (x), the shell
// (k), whether it is editing (e), a new size (r), the width the pty was told
// (p) or bytes written (w). The half of a prompt "╭─ alice@" stayed above the
// next one (see TestReflowKeepsNoCutRowsTheShellErased).
//
// Blank lines are not compared: the first row of one drawing had scrolled into
// the history, where zsh can't reach to draw over it.
func TestReflowRecordedCornerDrag(t *testing.T) {
	data, err := os.ReadFile("testdata/redrawn-prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	var s *Screen
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		kind, rest, _ := strings.Cut(line, " ")
		var a, b int
		var out string
		if kind == "w" {
			if out, err = strconv.Unquote(rest); err != nil {
				t.Fatal(err)
			}
		} else {
			first, second, _ := strings.Cut(rest, " ")
			a, _ = strconv.Atoi(first)
			b, _ = strconv.Atoi(second)
		}
		switch kind {
		case "n":
			s = NewScreen(a, b, &Options{})
		case "s":
			s.SetScrollback(a)
			s.SetClearKeeps(b == 1)
		case "g":
			s.SetGraphemeDefault(a == 1)
		case "x":
			s.SetCellPixels(a, b)
		case "k":
			s.SetShell(ShellKind(a))
		case "e":
			s.SetShellEditing(a == 1)
		case "r":
			s.Resize(a, b)
		case "p":
			s.PtySized(a)
		case "w":
			s.Write([]byte(out))
		}
	}
	var got []string
	for _, l := range strings.Split(allText(s), "\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			got = append(got, l)
		}
	}
	const head, end = "╭─ alice@linux ~", "╰─ ☢"
	want := []string{
		head, end + "  echo hello world", "hello world",
		head, end + "  echo second command", "second command",
		head, end,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
