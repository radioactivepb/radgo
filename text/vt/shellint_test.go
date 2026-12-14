package vt

import (
	"fmt"
	"testing"
)

func TestOSC7WorkingDir(t *testing.T) {
	for _, c := range []struct {
		in, host, path string
		ok             bool
	}{
		{"\x1b]7;file://box/home/me/my%20dir\x07", "box", "/home/me/my dir", true},
		{"\x1b]7;file:///tmp\x1b\\", "", "/tmp", true},
		{"\x1b]7;kitty-shell-cwd://box/a%20b\x07", "box", "/a%20b", true},
		{"\x1b]7;http://box/x\x07", "", "", false},
		{"\x1b]7;file://box\x07", "", "", false},
		{"\x1b]7;file://box/a%00b\x07", "", "", false},
	} {
		s := NewScreen(20, 3, nil)
		s.Write([]byte(c.in))
		host, path, ok := s.WorkingDir()
		if host != c.host || path != c.path || ok != c.ok {
			t.Errorf("%q: got %q %q %v, want %q %q %v", c.in, host, path, ok, c.host, c.path, c.ok)
		}
	}
}

func TestPromptMarks(t *testing.T) {
	s := NewScreen(20, 5, nil)
	s.SetScrollback(100)
	prompt := func(cmd string, out int) {
		s.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07" + cmd + "\r\n\x1b]133;C\x07"))
		for i := 0; i < out; i++ {
			fmt.Fprintf(s, "out %d\r\n", i)
		}
		s.Write([]byte("\x1b]133;D;0\x07"))
	}
	prompt("one", 3) // lines 0-3
	prompt("two", 6) // lines 4-10
	prompt("three", 1)
	// Lines 0 and 4 have scrolled into history; the marks keep their
	// stable numbers.
	if s.HistoryLen() == 0 {
		t.Fatal("nothing scrolled into history")
	}
	if l, ok := s.Prompt(s.LastLine()+1, -1); !ok || l != 11 {
		t.Errorf("last prompt %d %v, want 11", l, ok)
	}
	if l, ok := s.Prompt(11, -1); !ok || l != 4 {
		t.Errorf("prompt before 11: %d %v, want 4", l, ok)
	}
	if l, ok := s.Prompt(4, -1); !ok || l != 0 {
		t.Errorf("prompt before 4: %d %v, want 0", l, ok)
	}
	if _, ok := s.Prompt(0, -1); ok {
		t.Error("found a prompt before the first")
	}
	if l, ok := s.Prompt(0, 1); !ok || l != 4 {
		t.Errorf("prompt after 0: %d %v, want 4", l, ok)
	}
	if _, ok := s.Prompt(11, 1); ok {
		t.Error("found a prompt after the last")
	}
	if got := s.Text(Pos{Line: 4}, Pos{Line: 4, Col: 19}); got != "$ two" {
		t.Errorf("line 4 is %q", got)
	}

	// The alternate screen doesn't mark; clearing history forgets marks.
	s.Write([]byte("\x1b[?1049h\x1b]133;A\x07\x1b[?1049l"))
	if l, _ := s.Prompt(s.LastLine()+1, -1); l != 11 {
		t.Errorf("alt screen prompt marked: last is %d", l)
	}
	s.Write([]byte("\x1b[3J"))
	if _, ok := s.Prompt(5, -1); ok {
		t.Error("marks in cleared history remain")
	}
	s.Write([]byte("\x1b[2J"))
	if _, ok := s.Prompt(s.LastLine()+1, -1); ok {
		t.Error("marks on a cleared screen remain")
	}
}

func TestPromptMarksExpire(t *testing.T) {
	s := NewScreen(20, 3, nil)
	s.SetScrollback(5)
	s.Write([]byte("\x1b]133;A\x07$ old\r\n"))
	for i := 0; i < 20; i++ {
		fmt.Fprintf(s, "%d\r\n", i)
	}
	if _, ok := s.Prompt(s.LastLine()+1, -1); ok {
		t.Error("a prompt that fell out of the history is still found")
	}
}

func TestLastOutputNoOutput(t *testing.T) {
	s := NewScreen(20, 5, nil)
	s.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07true\r\n\x1b]133;C\x07\x1b]133;D;0\x07\x1b]133;A\x07$ "))
	if a, b, ok := s.LastOutput(); ok {
		t.Fatalf("LastOutput = %v %v, true for a command with no output", a, b)
	}
}

func TestExitStatusRange(t *testing.T) {
	s := NewScreen(20, 5, nil)
	s.Write([]byte("\x1b]133;A\x07$ \x1b]133;B\x07x\r\n\x1b]133;C\x07out\r\n\x1b]133;D;4294967297\x07\x1b]133;A\x07$ "))
	for _, e := range s.TakeCommandEvents() {
		if e.Done && e.HasExit {
			t.Errorf("event Exit = %d, HasExit with an out-of-range status", e.Exit)
		}
	}
	for _, m := range s.PromptMarks(0, 10) {
		if m.HasExit {
			t.Errorf("mark Exit = %d, HasExit with an out-of-range status", m.Exit)
		}
	}
}

func TestTextStaleSpacer(t *testing.T) {
	s := NewScreen(10, 2, nil)
	s.Write([]byte("abcdefghi世\x1b[1;1H\x1b[P\x1b[1;10HX"))
	if got := s.Text(Pos{}, Pos{Col: 9}); got != "bcdefghi X" {
		t.Errorf("Text = %q, want %q", got, "bcdefghi X")
	}
}
