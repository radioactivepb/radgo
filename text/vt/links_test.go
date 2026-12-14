package vt

import (
	"strings"
	"testing"
)

func TestOSC8Links(t *testing.T) {
	s := NewScreen(10, 3, nil)
	s.SetScrollback(100)
	s.Write([]byte("a\x1b]8;;https://example.com/x\x1b\\link\x1b]8;;\x1b\\b"))
	l := s.Line(0)
	if l[0].Link != 0 || l[5].Link != 0 {
		t.Error("text outside the link has one")
	}
	id := l[1].Link
	if id == 0 || s.LinkURI(id) != "https://example.com/x" {
		t.Fatalf("link id %d uri %q", id, s.LinkURI(id))
	}
	for x := 1; x <= 4; x++ {
		if l[x].Link != id {
			t.Errorf("cell %d: link %d, want %d", x, l[x].Link, id)
		}
	}
	// BEL terminator, id= parameter: the same URI with another id is a
	// different link, with the same id the same one.
	s.Write([]byte("\r\n\x1b]8;id=1;https://example.com/x\alk\x1b]8;;\a \x1b]8;id=1;https://example.com/x\aZ\x1b]8;;\a"))
	l = s.Line(1)
	if l[0].Link == 0 || l[0].Link == id || l[3].Link != l[0].Link {
		t.Errorf("id= links: %d %d (plain link %d)", l[0].Link, l[3].Link, id)
	}
	// Wide characters carry it in both cells.
	s.Write([]byte("\r\n\x1b]8;;file:///tmp\x1b\\世\x1b]8;;\x1b\\"))
	l = s.Line(2)
	if l[0].Link == 0 || l[1].Link != l[0].Link {
		t.Error("wide character's second cell has no link")
	}
	// Scrolled into history, the link is still there.
	s.Write([]byte("\r\n\r\n\r\n\r\n"))
	if got := s.ViewLine(0, s.HistoryLen()); s.LinkURI(got[1].Link) != "https://example.com/x" {
		t.Error("link lost in history")
	}
}

func TestOSC8Rejects(t *testing.T) {
	for _, seq := range []string{
		"\x1b]8;;\x1b\\",            // empty: no link
		"\x1b]8;;https://a b\x1b\\", // space
		"\x1b]8;;" + strings.Repeat("x", maxLinkURI+1) + "\x1b\\", // too long
	} {
		s := NewScreen(10, 1, nil)
		s.Write([]byte("\x1b]8;;https://ok\x1b\\" + seq + "x"))
		if l := s.Line(0); l[0].Link != 0 {
			t.Errorf("%q: text got link %q", seq, s.LinkURI(l[0].Link))
		}
	}
}
