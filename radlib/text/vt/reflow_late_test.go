package vt

import "testing"

// The shell redraws for 37 columns when the grid has already shrunk
// to 9 by 2. Part of the first prompt row scrolls into history. The
// next redraw only goes up one row, as the shell still counts at 37.
func TestLatePromptAcrossHistory(t *testing.T) {
	for _, marks := range []bool{true, false} {
		l := newLateShell(marks)
		l.s.SetShell(ShellZsh)
		feed(l.s, "\x1b[?2004h")
		size := func(w, h int) {
			l.s.Resize(w, h)
			l.cols = w
		}
		size(37, 9)
		l.tell()
		size(9, 2)
		l.draw()
		size(46, 6)
		size(40, 8)
		l.tell()
		l.draw()
		checkGrid(t, l.s)
		if got := allText(l.s); got != promptText {
			t.Errorf("marks %v: got %q, want %q", marks, got, promptText)
		}
	}
}
