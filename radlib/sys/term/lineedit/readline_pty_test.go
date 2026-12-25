//go:build linux || darwin

// What GNU readline does (bash 5.2's "read -e"), where the editor once
// did otherwise.

package lineedit

import (
	"context"
	"strings"
	"testing"
)

// check types keys into a new ReadLine of s and compares the line.
func (s *session) check(keys, want string) {
	s.t.Helper()
	// The sign that ReadLine has the terminal in raw mode. All that the
	// last one wrote for it has been read: it got keys typed after it.
	on := func() int { return strings.Count(string(s.tm.Raw()), "\x1b[?2004h") }
	before := on()
	ch := s.read(context.Background())
	s.tm.WaitFor(wait, "the prompt", func([]string) bool {
		return on() > before
	})
	s.tm.Type(keys + "\r")
	if r := s.result(ch); r.err != nil || r.line != want {
		s.t.Errorf("%q: got %q, %v; want %q", keys, r.line, r.err, want)
	}
}

func TestKillsJoin(t *testing.T) {
	for _, tc := range []struct{ keys, want string }{
		{"one two three\x17\x17\x19", "one two three"},       // Ctrl+W twice
		{"one two\x01\x1bd\x1bd\x05\x19", "one two"},         // Alt+D twice
		{"one two\x1b[D\x1b[D\x1b[D\x0b\x15\x19", "one two"}, // Ctrl+K, Ctrl+U
		{"one two\x1b\x7f\x1b\x7f\x19", "one two"},           // Alt+Backspace twice
		{"aa bb cc\x17\x1b[D\x1b[C\x17\x19", "aa bb "},       // a move ends the run
		{"one two\x17\x17\x17\x19", "one two"},               // nothing left to kill keeps it
		{"ab cd\x17x\x17\x19", "ab x"},                       // typing ends the run
		{"one two\x17\x19\x17\x19", "one two"},               // so does Ctrl+Y
	} {
		newSession(t, 40, 6, nil, false).check(tc.keys, tc.want)
	}
}

// The killed text stays for the next line.
func TestKillOutlivesLine(t *testing.T) {
	s := newSession(t, 40, 8, nil, false)
	s.check("keep\x15", "")
	s.check("\x19", "keep")
}

// Each history entry keeps its edits and its undo while the line is
// read, and Up, Down and a search are not steps to undo.
func TestHistoryEntryEdits(t *testing.T) {
	const up, down = "\x1b[A", "\x1b[B"
	for _, tc := range []struct{ keys, want string }{
		{up + "X" + up + down, "threeX"},
		{up + "X" + down + up, "threeX"},
		{up + "X" + down + up + "\x1f", "three"}, // undo the entry's own X
		{"new" + up + "\x1f!", "three!"},         // nothing to undo in the entry
		{"new" + up + down + "\x1f!", "!"},       // the new text keeps its undo
		{up + "X" + down + "\x12eeX", "threeX"},  // a search sees the edit
		{"zz\x12two\x1b[C\x1f", "two"},           // a search is no undo step
		{"zz\x12two\x1b" + down + down, "zz"},    // and the new text is kept
		{up + "X\x12thr\x1b[C\x1f", "three"},     // a match in the entry itself
	} {
		s := histSession(t, "one", "two", "three")
		s.check(tc.keys, tc.want)
		if got := s.e.opt.History.Entries(); got[0] != "one" || got[1] != "two" || got[2] != "three" {
			t.Errorf("%q: history changed: %q", tc.keys, got)
		}
	}
}

func TestSearchAgain(t *testing.T) {
	// Ctrl+R again passes over a line like the one shown.
	s := histSession(t, "ls -a", "ls -l", "pwd", "ls -l")
	s.check("\x12ls\x12", "ls -a")
	// Ctrl+R on an empty search takes the last one, from a line before
	// too.
	s = histSession(t, "one", "find me", "last")
	s.check("\x12find", "find me")
	s.check("\x12\x12", "find me")
}

func TestCompleteBeforeText(t *testing.T) {
	opt := &Options{Prompt: "> ", Complete: func(text string, cursor int) (int, []Completion) {
		return 0, []Completion{{Value: "status"}}
	}}
	for _, tc := range []struct{ keys, want string }{
		{"sta\t", "status "},
		{"sta x\x1b[D\x1b[D\t|", "status| x"}, // readline adds the space
		{"stax\x1b[D\t|", "status|x"},         // at the end of a line only
	} {
		newSession(t, 40, 6, opt, false).check(tc.keys, tc.want)
	}
}

// Keys that have all arrived are drawn once, not one by one.
func TestTypedAheadDrawnOnce(t *testing.T) {
	s := newSession(t, 80, 40, nil, false)
	line := strings.Repeat("a", 3000)
	s.check(line, line)
	if n := len(s.tm.Raw()); n > 200_000 {
		t.Errorf("%d bytes written for %d typed", n, len(line))
	}
}
