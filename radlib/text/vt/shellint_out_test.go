package vt

import (
	"fmt"
	"strings"
	"testing"
)

// PromptMark.Out is where the output starts, also when that is a blank
// line.
func TestPromptMarkOutBlankStart(t *testing.T) {
	s := NewScreen(20, 8, nil)
	s.Write([]byte("\x1b]133;A\x07$ cmd\r\n\x1b]133;C\x07\r\n\r\ntext\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ "))
	m := s.PromptMarks(0, s.LastLine())
	if len(m) != 2 || !m[0].Ran || m[0].Out != (Pos{Line: 1}) {
		t.Fatalf("marks %+v, want the output of the first at line 1", m)
	}
	if m[1].Ran || m[1].Out.Line != -1 {
		t.Errorf("a prompt with no command: %+v", m[1])
	}

	// Nothing but blank lines: OutputAt has nothing, Out is still there.
	s = NewScreen(20, 8, nil)
	s.Write([]byte("\x1b]133;A\x07$ cmd\r\n\x1b]133;C\x07\r\n\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ "))
	if _, _, ok := s.OutputAt(0); ok {
		t.Error("OutputAt found text in blank lines")
	}
	if m := s.PromptMarks(0, 0); len(m) != 1 || !m[0].Ran || m[0].Out != (Pos{Line: 1}) {
		t.Errorf("blank output: %+v", m)
	}

	// A D without a C: nothing ran.
	s.Write([]byte("\r\n\x1b]133;D;1\x07\x1b]133;A\x07$ "))
	if m := s.PromptMarks(2, s.LastLine()); m[len(m)-2].Ran || m[len(m)-2].Out.Line != -1 {
		t.Errorf("D without C: %+v", m)
	}
}

// outMarks checks that the Out of every command is still where its output
// started: on the row after the command line, which is blank, with the
// text of the output below.
func outMarks(t *testing.T, s *Screen, what string) int {
	t.Helper()
	text := func(n int64) string {
		return strings.TrimRight(s.Text(Pos{Line: n}, Pos{Line: n, Col: s.cols - 1}), " ")
	}
	n := 0
	for _, m := range s.PromptMarks(s.FirstLine(), s.LastLine()) {
		if !m.Ran {
			continue
		}
		var cmd int
		if _, err := fmt.Sscanf(text(m.Line), "$ c%d", &cmd); err != nil {
			t.Fatalf("%s: prompt row %d is %q", what, m.Line, text(m.Line))
		}
		want := fmt.Sprintf("o%d", cmd)
		if m.Out.Col != 0 || m.Out.Line <= m.Line || text(m.Out.Line) != "" ||
			text(m.Out.Line+1) != want || s.lineWrapped(m.Out.Line-1) {
			t.Fatalf("%s: command %d at row %d has Out %v: %q then %q",
				what, cmd, m.Line, m.Out, text(m.Out.Line), text(m.Out.Line+1))
		}
		n++
	}
	return n
}

func runCommand(s *Screen, i int) {
	// The command line is longer than the narrower widths.
	fmt.Fprintf(s, "\x1b]133;A\x07$ c%d %s\r\n\x1b]133;C\x07\r\no%d\r\n\x1b]133;D;0\x07",
		i, strings.Repeat("x", i%40), i)
}

func TestPromptMarkOutMoves(t *testing.T) {
	s := NewScreen(40, 6, &Options{Scrollback: 5000})
	for i := range 500 {
		runCommand(s, i)
	}
	if n := outMarks(t, s, "at first"); n != 500 {
		t.Fatalf("%d commands, want 500", n)
	}
	cold := false
	for _, cols := range []int{23, 17, 61, 9, 40} {
		s.Resize(cols, 6)
		cold = cold || s.hist.cold != nil
		// PromptMarks itself does not lay out the rows left for later,
		// so the marks are taken while there still are some.
		before := s.PromptMarks(s.FirstLine(), s.LastLine())
		if n := outMarks(t, s, fmt.Sprintf("%d columns", cols)); n != 500 {
			t.Fatalf("%d columns: %d commands, want 500", cols, n)
		}
		if after := s.PromptMarks(s.FirstLine(), s.LastLine()); fmt.Sprint(before) != fmt.Sprint(after) {
			t.Fatalf("%d columns: marks change when the history is laid out", cols)
		}
	}
	if !cold {
		t.Error("no resize left rows for later")
	}

	// A clear of the screen drops the prompts on it and moves no other
	// Out, also not one on the screen, whose text is gone.
	before := s.PromptMarks(s.FirstLine(), s.hist.total-1)
	s.Write([]byte("\x1b[H\x1b[2J"))
	after := s.PromptMarks(s.FirstLine(), s.LastLine())
	if len(before) < 400 || fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("after a clear: %d marks, %d before in the history", len(after), len(before))
	}
	s.Write([]byte("\x1b[3J"))
	if m := s.PromptMarks(0, s.LastLine()); len(m) != 0 {
		t.Errorf("marks left without history: %+v", m)
	}
}

func TestPromptMarkOutShortHistory(t *testing.T) {
	s := NewScreen(40, 4, &Options{Scrollback: 20})
	for i := range 100 {
		runCommand(s, i)
		outMarks(t, s, fmt.Sprintf("command %d", i))
	}
	for _, cols := range []int{15, 50} {
		s.Resize(cols, 4)
		if outMarks(t, s, fmt.Sprintf("%d columns", cols)) == 0 {
			t.Fatalf("%d columns: no command left", cols)
		}
	}

	// A C above the prompt, on a row that goes first.
	s = NewScreen(20, 3, &Options{Scrollback: 2})
	s.Write([]byte("one\r\n\x1b]133;A\x07$ \x1b[A\x1b]133;C\x07\x1b[B\r\n\r\n\r\n\r\n"))
	m := s.PromptMarks(0, s.LastLine())
	if len(m) != 1 || !m[0].Ran || m[0].Out.Line >= s.FirstLine() || m[0].Out.Line < 0 {
		t.Errorf("first line %d, marks %+v", s.FirstLine(), m)
	}
}
