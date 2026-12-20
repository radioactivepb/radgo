//go:build linux || darwin

package lineedit

import (
	"context"
	"strings"
	"testing"
)

func histSession(t *testing.T, entries ...string) *session {
	h := NewHistory(nil)
	for _, e := range entries {
		h.Add(e)
	}
	return newSession(t, 60, 8, &Options{Prompt: "> ", History: h}, false)
}

func TestHistoryKeys(t *testing.T) {
	tests := []struct{ keys, want string }{
		{"\x1b[A", "three"},
		{"\x1b[A\x1b[A", "two\nlines"},
		{"\x1b[A\x1b[A\x1b[A", "two\nlines"}, // Up on its second row moves a row
		{"\x1b[A\x1b[A\x1b[A\x1b[A", "one"},
		{"\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A", "one"}, // bell at the oldest
		{"new\x1b[A\x1b[B", "new"},                // back to the new text
		{"\x10\x10\x0e", "three"},                 // Ctrl+P, Ctrl+P, Ctrl+N
		{"\x1b[A\x1b[AX", "two\nlinesX"},
	}
	for _, tc := range tests {
		s := histSession(t, "one", "two\nlines", "three")
		ch := s.read(context.Background())
		s.tm.WaitText(wait, ">")
		s.tm.Type(tc.keys + "\r")
		if r := s.result(ch); r.line != tc.want {
			t.Errorf("%q: got %q, want %q", tc.keys, r.line, tc.want)
		}
		if got := s.e.opt.History.Entries(); got[len(got)-1] != tc.want {
			t.Errorf("%q: not added: %q", tc.keys, got)
		}
	}
}

func TestSearch(t *testing.T) {
	s := histSession(t, "git status", "go test ./...", "git commit", "ls")
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.typeWait("\x12gi", "(reverse-i-search)`gi': git commit")
	s.typeWait("\x12", "`gi': git status")
	s.typeWait("\x12", "(failed reverse-i-search)`gi': git status")
	s.typeWait("\x13", "(i-search)`gi': git commit")
	s.typeWait("\x7f", "(i-search)`g': git status")
	s.tm.Type("\x1b[C\r") // Right leaves the search with the match
	if r := s.result(ch); r.line != "git status" {
		t.Errorf("got %q", r.line)
	}

	// Ctrl+G restores the text from before the search.
	ch = s.read(context.Background())
	s.waitPromptRow(1)
	s.typeWait("abc\x12ls", "`ls': ls")
	s.tm.Type("\x07\r")
	if r := s.result(ch); r.line != "abc" {
		t.Errorf("Ctrl+G: got %q", r.line)
	}

	// Enter accepts the match.
	ch = s.read(context.Background())
	s.waitPromptRow(2)
	s.typeWait("\x12stat", "`stat': git status")
	s.tm.Type("\r")
	if r := s.result(ch); r.line != "git status" {
		t.Errorf("Enter: got %q", r.line)
	}
}

func TestComplete(t *testing.T) {
	words := []Completion{
		{Value: "apple", Description: "a fruit"},
		{Value: "apricot"},
		{Value: "banana", Description: "yellow\x1b[31m red\nline"},
		{Value: "dir/", NoSpace: true},
	}
	opt := &Options{Prompt: "> ", Complete: func(text string, cursor int) (int, []Completion) {
		start := strings.LastIndexByte(text[:cursor], ' ') + 1
		var cs []Completion
		for _, w := range words {
			if strings.HasPrefix(w.Value, text[start:cursor]) {
				cs = append(cs, w)
			}
		}
		return start, cs
	}}
	s := newSession(t, 40, 10, opt, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.typeWait("x b\t", "> x banana")
	s.typeWait("d\t", "> x banana dir/")
	s.typeWait(" ap\t", "dir/ ap")
	s.typeWait("\t", "apple")
	l := s.tm.Lines()
	if l[0] != "apple    a fruit" || l[1] != "apricot" || !strings.HasPrefix(l[2], "> x banana dir/ ap") {
		t.Errorf("listing:\n%s", strings.Join(l, "\n"))
	}
	s.tm.Type("r\t\r")
	if r := s.result(ch); r.line != "x banana dir/ apricot " {
		t.Errorf("got %q", r.line)
	}

	// Descriptions lose their escapes and line breaks.
	ch = s.read(context.Background())
	s.waitPromptRow(3)
	s.tm.Type("\t\t")
	s.tm.WaitText(wait, "yellow red line")
	s.tm.Type("\r")
	s.result(ch)
}

// waitPromptRow waits until row y shows the prompt.
func (s *session) waitPromptRow(y int) {
	s.t.Helper()
	s.tm.WaitFor(wait, "the prompt", func(l []string) bool { return len(l) > y && l[y] == ">" })
}
