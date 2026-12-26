package vt

import (
	"slices"
	"testing"
)

// bash has its drawing for a narrow window ready when the window is wide
// again, and goes up a row too many at the size after that. The output above
// its prompt stays, however the prompt is marked (#646).
func TestResizeLateBashDrawing(t *testing.T) {
	const (
		prompt = "/home/u/projects/radgo $ " // 25 columns
		end    = "\x1b]133;B\a"
		again  = "\r\x1b[K\r" + prompt + end
		upOne  = "\r\x1b[K\r\x1b[A\x1b[K\r" + prompt + end
	)
	for _, mark := range []string{"\x1b]133;A\a", "\x1b]133;A;redraw=0\a"} {
		for _, first := range []string{"", "(main)\r\n"} { // a prompt of two rows
			s, _ := newTest(90, 40)
			s.SetScrollback(100)
			s.SetShell(ShellBash)
			size := func(cols, rows int) {
				s.SetShellEditing(true)
				s.Resize(cols, rows)
			}
			s.PtySized(90)
			feed(s, "\x1b]133;C\aone\r\ntwo\r\n\x1b]133;D;0\a"+mark+"\x1b[?2004h"+first+prompt+end)
			size(15, 20)
			s.PtySized(15)
			size(98, 40)
			feed(s, again)
			size(44, 3)
			s.PtySized(44)
			feed(s, upOne)

			want := []string{"one", "two"}
			if got := logicalLines(s); !slices.Equal(got[:min(2, len(got))], want) {
				t.Errorf("mark %q, first row %q: the lines are %q, want %q first", mark, first, got, want)
			}
		}
	}
}

// The same with ResizeAtRedraw: bash goes up before the new size is taken.
func TestResizeAtRedrawLateBashDrawing(t *testing.T) {
	const prompt = "/home/u/projects/radgo $ \x1b]133;B\a"
	for _, mark := range []string{"\x1b]133;A\a", "\x1b]133;A;redraw=0\a"} {
		s, _ := newTest(90, 40)
		s.SetScrollback(100)
		s.SetShell(ShellBash)
		s.PtySized(90)
		feed(s, "\x1b]133;C\aone\r\ntwo\r\n\x1b]133;D;0\a"+mark+"\x1b[?2004h"+prompt)
		s.SetShellEditing(true)
		s.ResizeAtRedraw(44, 10)
		s.PtySized(44)
		feed(s, "\r\x1b[K\r\x1b[A\x1b[K\r"+prompt)
		if got, want := logicalLines(s), []string{"one", "two", "/home/u/projects/radgo $"}; !slices.Equal(got, want) {
			t.Errorf("mark %q: the lines are %q, want %q", mark, got, want)
		}
	}
}

// bash can go up twice without an erase between. The second move stops at the
// prompt's first row as the first does, though that row has text.
func TestResizeBashGoesUpTwice(t *testing.T) {
	const prompt = "/home/u/projects/radgo $ \x1b]133;B\a"
	for _, up := range []string{"\x1b[2A", "\x1b[A\x1b[A", "\x1b[A\x1b[A\x1b[A"} {
		s, _ := newTest(34, 6)
		s.SetScrollback(100)
		s.SetShell(ShellBash)
		s.SetShellEditing(true)
		s.PtySized(34)
		feed(s, "\x1b]133;C\aone\r\ntwo\r\n\x1b]133;D;0\a\x1b]133;A;redraw=0\a\x1b[?2004h"+prompt+"echo typed text here")
		s.Resize(8, 6)
		s.PtySized(8)
		feed(s, "\r\x1b[K\r"+up+"\x1b[K\r"+prompt+"echo typed text here")
		if got := logicalLines(s); len(got) < 2 || got[0] != "one" || got[1] != "two" {
			t.Errorf("up %q: the lines are %q, want one and two first", up, got)
		}
	}
}
