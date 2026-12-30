package vt

import (
	"strings"
	"testing"
)

// The cursor is editing the first line of a multiline command when
// a drag crosses a row boundary before crossing a column boundary.
func TestResizeHeightKeepsInputBelowCursor(t *testing.T) {
	for _, before := range []string{"", "old\r\n"} {
		s, _ := newTest(24, 8)
		s.SetScrollback(100)
		s.SetShellEditing(true)
		s.PtySized(24)
		feed(s, before+"\x1b]133;A\a$ echo first\r\n> second\x1b[A")
		want := allText(s)
		for _, size := range [][2]int{{24, 1}, {24, 8}, {24, 1}, {7, 4}, {24, 8}} {
			s.Resize(size[0], size[1])
			if size[1] == 8 {
				if got := allText(s); got != want {
					t.Errorf("got %q, want %q", got, want)
				}
			}
		}
	}
}

// The prompt starts in history after the first resize. The second cuts
// the hard line below the cursor, without a shell redraw between sizes.
func TestResizeMultilineAcrossHistory(t *testing.T) {
	for _, replace := range []bool{false, true} {
		s, _ := newTest(11, 20)
		s.SetShell(ShellBash)
		s.SetShellEditing(true)
		s.SetScrollback(1000)
		s.PtySized(11)
		feed(s, "old\r\n\r\x1b[J\x1b]133;A\auser@home\r\n# "+strings.Repeat("a界", 15)+"Z\r\n> second\x1b[?2004h\x1b[A")
		want := allText(s)
		s.Resize(15, 3)
		s.Resize(37, 1)
		if replace {
			// Even a write that leaves the last visible row unchanged
			// invalidates the saved input.
			feed(s, "\r")
		}
		s.Resize(9, 6)
		s.Resize(11, 20)
		s.PtySized(11)
		checkGrid(t, s)
		if replace {
			if got := allText(s); strings.Contains(got, "> second") {
				t.Errorf("stale input after write: %q", got)
			}
		} else if got := allText(s); got != want {
			t.Errorf("after drag: got %q, want %q", got, want)
		}
	}
}
