package vt

import "testing"

func TestKeepCleared(t *testing.T) {
	s := NewScreen(10, 4, nil)
	s.Write([]byte("one\r\ntwo\r\n"))
	s.Write([]byte("\x1b[2J"))
	if s.HistoryLen() != 0 {
		t.Fatalf("history %d without keep_cleared", s.HistoryLen())
	}
	s.SetClearKeeps(true)
	s.SetScrollback(100)
	s.Write([]byte("\x1b[Hthree\r\nfour\r\nfive\x1b[2J"))
	if n := s.HistoryLen(); n != 3 {
		t.Fatalf("history %d, want 3", n)
	}
	for y := range 4 {
		for _, c := range s.Line(y) {
			if c.Rune != 0 && c.Rune != ' ' {
				t.Fatalf("row %d not cleared", y)
			}
		}
	}
	// The alternate screen's clears don't go to history.
	s.Write([]byte("\x1b[?1049hfull\x1b[2J\x1b[?1049l"))
	if n := s.HistoryLen(); n != 3 {
		t.Errorf("history %d after alt-screen clear", n)
	}
}
