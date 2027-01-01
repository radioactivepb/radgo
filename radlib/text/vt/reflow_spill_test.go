package vt

import (
	"strings"
	"testing"
)

// The shell filled its row exactly. A one-row window leaves only the
// cursor visible. When the window grows again, typing must continue
// the original line even if the shell never received a resize.
func TestResizeFullInputContinues(t *testing.T) {
	for _, input := range []string{strings.Repeat("x", 10), strings.Repeat("界", 5)} {
		s, _ := newTest(12, 8)
		s.SetShellEditing(true)
		s.SetScrollback(1000)
		s.PtySized(12)
		feed(s, "old\r\n\r\x1b[J\x1b]133;A\auser@home\r\n# "+input+"\x1b[?2004h")
		want := allText(s) + "Z"
		s.Resize(5, 1)
		s.Resize(12, 8)
		s.PtySized(12)
		feed(s, "Z")
		checkGrid(t, s)
		if got := allText(s); got != want {
			t.Errorf("continued input got %q, want %q", got, want)
		}
	}
}
