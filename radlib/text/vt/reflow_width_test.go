package vt

import (
	"math/rand"
	"strings"
	"testing"
)

// A short grid pushes the prompt into history. It comes back wrapped
// more narrowly than the saved input below it. No shell output arrives
// during the drag, and the pty never sees the intermediate widths.
func TestReflowReturnedPromptWidth(t *testing.T) {
	s, _ := newTest(40, 10)
	s.SetShellEditing(true)
	s.SetScrollback(1000)
	s.PtySized(40)
	feed(s, "hi\r\n\x1b]133;A\auser@home\r\n# "+strings.Repeat("abcdef ", 11)+"\x1b[1A")
	want := allText(s)
	r := rand.New(rand.NewSource(784))
	for i := range 64 {
		w, h := 7, 4
		if i > 0 {
			w, h = 2+r.Intn(7), 4+r.Intn(6)
		}
		s.Resize(40, 1)
		s.Resize(w, h)
		s.Resize(40, 10)
		s.PtySized(40)
		checkGrid(t, s)
		if got := allText(s); got != want {
			t.Fatalf("step %d at %dx%d: got %q, want %q", i, w, h, got, want)
		}
	}
}
