package vt

import (
	"math/rand"
	"strings"
	"testing"
)

// zsh without OSC 133. The pty is told a size, then the grid shrinks
// again before the response arrives. zsh counts the rows at its own
// width and cannot erase the first row once it has entered history.
func TestZshLateDiagonalResize(t *testing.T) {
	const prompt = "radon@radon ~\r\n# "
	const input = "ls -d /"
	const redraw = "\r\r\x1b[A\x1b[J" + prompt + input
	s, _ := newTest(60, 14)
	s.SetScrollback(1000)
	s.SetShell(ShellZsh)
	s.SetShellEditing(true)
	s.PtySized(60)
	feed(s, "\r\x1b[J"+prompt+"\x1b[?2004hecho hi\x1b[?2004l\r\nhi\r\n\r\x1b[J"+prompt+"\x1b[?2004h"+input)
	want := allText(s)
	rnd := rand.New(rand.NewSource(784))
	for i := range 100 {
		w, h, small, rows := 30, 8, 8, 1
		if i > 0 {
			w, h, small, rows = 20+rnd.Intn(36), 4+rnd.Intn(8), 3+rnd.Intn(12), 1+rnd.Intn(4)
		}
		s.Resize(w, h)
		s.PtySized(w)
		s.Resize(small, rows)
		feed(s, redraw)
		checkGrid(t, s)
		s.Resize(60, 14)
		s.PtySized(60)
		feed(s, redraw)
		checkGrid(t, s)
		if got := allText(s); got != want {
			t.Fatalf("step %d (%dx%d to %dx%d): got %q, want %q", i, w, h, small, rows, got, want)
		}
		if x, _ := s.Cursor(); x != len("# "+input) {
			t.Fatalf("step %d: cursor column %d", i, x)
		}
	}
}

func TestZshLateResizeKeepsJobOutput(t *testing.T) {
	s, _ := newTest(60, 14)
	s.SetScrollback(1000)
	s.SetShell(ShellZsh)
	s.SetShellEditing(true)
	s.PtySized(60)
	feed(s, "\r\x1b[Juser\r\n# \x1b[?2004h\r\njob finished\r\n")
	s.Resize(30, 8)
	s.PtySized(30)
	s.Resize(8, 1)
	feed(s, "\r\x1b[2A\x1b[Juser\r\n# ")
	s.Resize(60, 14)
	if got := allText(s); !strings.Contains(got, "job finished") {
		t.Fatalf("job output lost: %q", got)
	}
}
