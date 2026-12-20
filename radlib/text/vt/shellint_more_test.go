package vt

import "testing"

func TestPromptMarksAndOutputAt(t *testing.T) {
	s := NewScreen(20, 12, nil)
	s.SetScrollback(100)
	prompt := "\x1b]133;A\x07$ \x1b]133;B\x07"
	s.Write([]byte(prompt + "ls\r\n\x1b]133;C\x07a\r\nb\r\n\x1b]133;D;0\x07"))
	s.Write([]byte(prompt + "false\r\n\x1b]133;C\x07oops\r\n\x1b]133;D;1\x07"))
	s.Write([]byte(prompt))
	top := s.ViewToPos(0, 0, 0).Line
	marks := s.PromptMarks(top, s.LastLine())
	if len(marks) != 3 {
		t.Fatalf("marks %+v", marks)
	}
	if !marks[0].Done || marks[0].Exit != 0 || !marks[0].HasExit || marks[1].Exit != 1 || marks[2].Done {
		t.Errorf("marks %+v", marks)
	}
	a, b, ok := s.OutputAt(top + 2) // the "b" line of the first command
	if !ok || s.Text(a, b) != "a\nb" {
		t.Errorf("first output %q (%v)", s.Text(a, b), ok)
	}
	a, b, ok = s.OutputAt(top + 3) // the second prompt
	if !ok || s.Text(a, b) != "oops" {
		t.Errorf("second output %q (%v)", s.Text(a, b), ok)
	}
	if _, _, ok := s.OutputAt(top + 5); ok {
		t.Error("the current prompt has output")
	}
	in, ok := s.InputStart()
	if !ok || in.Line != top+5 || in.Col != 2 {
		t.Errorf("input start %+v %v", in, ok)
	}
	s.Write([]byte("sleep 9\r\n\x1b]133;C\x07"))
	if _, ok := s.InputStart(); ok {
		t.Error("input start while a command runs")
	}
	// Reflow keeps the marks with their prompts.
	s.Resize(10, 12)
	if m := s.PromptMarks(s.FirstLine(), s.LastLine()); len(m) != 3 || m[1].Exit != 1 {
		t.Errorf("after reflow %+v", m)
	}
}
