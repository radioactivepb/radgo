//go:build linux || darwin

package lineedit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/termtest"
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
	s.typeWait("\x08", "(i-search)`g': git status") // ^H, as PuTTY sends
	s.tm.Type("\x1b[C\r")                           // Right leaves the search with the match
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

func TestHistoryRecallLimits(t *testing.T) {
	h := NewHistory(nil)
	h.Add("ok")
	h.Add(strings.Repeat("y", 50))
	h.Add("bad\x1b]0;title\x07")
	s := newSession(t, 40, 6, &Options{Prompt: "> ", History: h, MaxLine: 20}, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("\x1b[A\x1b[A\r") // the long entry is not offered
	if r := s.result(ch); r.line != "ok" {
		t.Errorf("got %q", r.line)
	}
	ch = s.read(context.Background())
	s.waitPromptRow(1)
	s.tm.Type("\x1b[A\x1b[A\r")
	if r := s.result(ch); r.line != "bad]0;title" {
		t.Errorf("controls: got %q", r.line)
	}
}

func TestSearchThenUp(t *testing.T) {
	s := histSession(t, "e0", "e1", "ls one", "e3", "e4")
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.typeWait("draft\x12ls", "`ls': ls one")
	s.tm.Type("\x1b") // Esc keeps the match
	s.tm.WaitText(wait, "> ls one")
	s.typeWait("\x1b[A", "> e1")
	s.typeWait("\x1b[B\x1b[B\x1b[B", "> e4")
	s.tm.Type("\x1b[B\r")
	if r := s.result(ch); r.line != "draft" {
		t.Errorf("got %q", r.line)
	}
}

func TestCompleteNeverShortens(t *testing.T) {
	opt := &Options{Prompt: "> ", Complete: func(text string, cursor int) (int, []Completion) {
		return 0, []Completion{{Value: "fob"}, {Value: "fab"}}
	}}
	s := newSession(t, 40, 6, opt, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("fb\t\r")
	if r := s.result(ch); r.line != "fb" {
		t.Errorf("got %q", r.line)
	}
}

func TestPlainTTYHistory(t *testing.T) {
	h := NewHistory(nil)
	s := newPlainSession(t, h)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("typed\x1b[31m\r")
	if r := s.result(ch); r.err != nil {
		t.Fatal(r.err)
	}
	if got := h.Entries(); len(got) != 1 || got[0] != "typed[31m" {
		t.Errorf("history %q", got)
	}
}

func newPlainSession(t *testing.T, h *History) *session {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	tm := termtest.New(t, 40, 6, nil)
	e, err := New(&Options{In: tm.TTY, Out: tm.TTY, Prompt: "> ", Plain: true, History: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return &session{t, tm, e}
}

func TestLivePasteStalls(t *testing.T) {
	old := livePasteWait
	livePasteWait = 300 * time.Millisecond
	defer func() { livePasteWait = old }()
	s := newSession(t, 40, 6, nil, false)
	ch := s.read(context.Background())
	s.tm.WaitText(wait, ">")
	s.tm.Type("\x1b[200~ab")
	s.tm.WaitText(wait, "> ab") // shown after the stall
	s.tm.Type("c\x04\rd")       // still the paste: its keys do not act
	s.tm.WaitText(wait, "  d")
	s.tm.Type("\x1b[201~\r")
	if r := s.result(ch); r.line != "abc\nd" {
		t.Errorf("got %q, %v", r.line, r.err)
	}

	// Ctrl+C alone ends a stalled paste.
	ch = s.read(context.Background())
	s.waitPromptRow(2)
	s.tm.Type("\x1b[200~xy")
	s.tm.WaitText(wait, "> xy")
	s.tm.Type("\r") // swallowed by the paste; the stall still counts
	time.Sleep(50 * time.Millisecond)
	s.tm.Type("q")
	time.Sleep(50 * time.Millisecond)
	s.tm.Type("\x03")
	if r := s.result(ch); !errors.Is(r.err, ErrInterrupted) {
		t.Errorf("Ctrl+C: %q, %v", r.line, r.err)
	}
}
