package vt

import (
	"strings"
	"testing"
)

// The front end can resize the grid several times without telling the
// shell. A wrapped input row below the cursor falls off the bottom and
// the top of the prompt moves into history. Both must come back intact.
func TestResizeRejoinsCutInput(t *testing.T) {
	for _, input := range []string{strings.Repeat("x", 39), strings.Repeat("a界b", 15)} {
		s, _ := newTest(40, 20)
		s.SetShell(ShellBash)
		s.SetShellEditing(true)
		s.SetScrollback(1000)
		s.PtySized(40)
		feed(s, "old\r\n\r\x1b[J\x1b]133;A\auser@home\r\n# "+input+"\x1b[?2004h\x1b[1A")
		want := allText(s)
		s.Resize(63, 1)
		s.Resize(61, 1)
		s.Resize(49, 7)
		s.Resize(40, 20)
		s.PtySized(40)
		checkGrid(t, s)
		if got := allText(s); got != want {
			t.Errorf("after drag got %q, want %q", got, want)
		}
	}
}
