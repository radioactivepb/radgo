package vt

import (
	"fmt"
	"strings"
	"testing"
)

// bash typed into a shell with integration runs as a command there, after
// that shell's OSC 133 C. Its prompt is its own to draw again all the same:
// it goes up by the rows it counts, and the output above is not among them. (#499)
func TestResizeInnerShell(t *testing.T) {
	const typed = "echo unfinished input line that is typed and not sent" // 55 columns with the prompt
	narrow, wide := "$ "+typed[:28]+typed[28:29]+"\r"+typed[28:], "$ "+typed
	s := NewScreen(30, 10, &Options{Scrollback: 100})
	s.PtySized(30)
	feed(s, "\x1b]133;A\a% \x1b]133;B\abash\r\n\x1b]133;C\a")
	var want []string
	for i := range 20 {
		l := fmt.Sprintf("line %d", i)
		want = append(want, l)
		feed(s, l+"\r\n")
	}
	feed(s, "\x1b[?2004h"+narrow)
	s.ShellChanged()
	s.SetShellEditing(true)
	for range 3 {
		s.Resize(60, 10)
		s.PtySized(60)
		feed(s, "\r\x1b[K\x1b[A"+wide) // it took two rows
		s.Resize(30, 10)
		s.PtySized(30)
		feed(s, "\r\x1b[K"+narrow) // and now one
	}
	s.Resize(60, 10)
	s.PtySized(60)
	feed(s, "\r\x1b[K\x1b[A"+wide)
	got := strings.Join(logicalLines(s), "\n")
	for _, l := range want {
		if !strings.Contains(got+"\n", l+"\n") {
			t.Errorf("%q is gone", l)
		}
	}
	if !strings.HasSuffix(got, "\n$ "+typed) || strings.Count(got, "unfinished") != 1 {
		t.Errorf("the typed line is not there once")
	}
	if t.Failed() {
		t.Log(got)
	}

	// A command the inner shell marks is output again.
	feed(s, "\x1b]133;C\a")
	if !s.commandRuns() {
		t.Error("the inner shell's command is not known to run")
	}
}
