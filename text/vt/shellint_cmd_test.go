package vt

import "testing"

// OSC 133 C and D mark a command's output and report it starting and
// finishing; the output can be read back.
func TestCommandOutputMarks(t *testing.T) {
	s := NewScreen(20, 10, nil)
	s.Write([]byte("\x1b]133;D;0\a")) // bash's first prompt: no command yet
	if ev := s.TakeCommandEvents(); len(ev) != 0 {
		t.Fatalf("D without C reported %+v", ev)
	}
	s.Write([]byte("\x1b]133;A\a$ ls\r\n\x1b]133;C\aone\r\ntwo\r\n\x1b]133;D;2\a\x1b]133;A\a$ "))
	ev := s.TakeCommandEvents()
	if len(ev) != 2 || ev[0].Done || !ev[1].Done || !ev[1].HasExit || ev[1].Exit != 2 {
		t.Fatalf("events %+v", ev)
	}
	a, b, ok := s.LastOutput()
	if !ok || s.Text(a, b) != "one\ntwo" {
		t.Fatalf("output %v %v %v: %q", a, b, ok, s.Text(a, b))
	}
	// Reflowing keeps it on its text.
	s.Resize(10, 8)
	if a, b, ok := s.LastOutput(); !ok || s.Text(a, b) != "one\ntwo" {
		t.Fatalf("after reflow: %q", s.Text(a, b))
	}
}

// With prompt marks alone the output is what lies between the last two
// prompts, less the prompt line.
func TestCommandOutputFromPrompts(t *testing.T) {
	s := NewScreen(20, 10, nil)
	s.Write([]byte("\x1b]133;A\a$ ls\r\nalpha\r\nbeta\r\n\x1b]133;A\a$ "))
	a, b, ok := s.LastOutput()
	if !ok || s.Text(a, b) != "alpha\nbeta" {
		t.Fatalf("output %v: %q", ok, s.Text(a, b))
	}
	// A prompt with no output between: none.
	s.Write([]byte("\r\n\x1b]133;A\a$ "))
	if _, _, ok := s.LastOutput(); ok {
		t.Error("output found between adjacent prompts")
	}
}
