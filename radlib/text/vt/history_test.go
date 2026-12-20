package vt

import "testing"

func viewText(s *Screen, offset int) string {
	out := ""
	for y := 0; y < s.rows; y++ {
		l := s.ViewLine(y, offset)
		t := ""
		for _, c := range l {
			if c.Width > 0 {
				t += string(c.Rune)
			}
		}
		for len(t) > 0 && t[len(t)-1] == ' ' {
			t = t[:len(t)-1]
		}
		out += t
		if y < s.rows-1 {
			out += "|"
		}
	}
	return out
}

func TestScrollbackKeepsLines(t *testing.T) {
	s, _ := newTest(5, 2)
	s.SetScrollback(3)
	feed(s, "1\r\n2\r\n3\r\n4\r\n5\r\n6")
	if got := s.HistoryLen(); got != 3 {
		t.Fatalf("history len %d, want 3 (capped)", got)
	}
	if got := s.TakeScrolled(); got != 4 {
		t.Fatalf("scrolled %d, want 4", got)
	}
	if got := viewText(s, 0); got != "5|6" {
		t.Fatalf("live view %q", got)
	}
	if got := viewText(s, 2); got != "3|4" {
		t.Fatalf("scrolled view %q", got)
	}
	if got := viewText(s, 3); got != "2|3" {
		t.Fatalf("top of history %q", got)
	}
}

func TestNoScrollbackOnAltScreenOrRegion(t *testing.T) {
	s, _ := newTest(5, 3)
	s.SetScrollback(100)
	feed(s, "\x1b[2;3r\x1b[3;1H\n\n") // region not at top
	feed(s, "\x1b[r\x1b[?1049h\x1b[3;1H\n\n")
	if s.HistoryLen() != 0 {
		t.Fatalf("history grew to %d", s.HistoryLen())
	}
}

func TestClearScrollback(t *testing.T) {
	s, _ := newTest(5, 2)
	s.SetScrollback(10)
	feed(s, "1\r\n2\r\n3\x1b[3J")
	if s.HistoryLen() != 0 {
		t.Fatal("ED 3 did not clear history")
	}
}

func TestTextAcrossHistoryAndWraps(t *testing.T) {
	s, _ := newTest(5, 2)
	s.SetScrollback(10)
	feed(s, "hello world\r\nend")
	// "hello" wrapped into " worl" "d" then "end": 4 lines, 2 in history.
	first := s.ViewToPos(0, 0, s.HistoryLen())
	last := s.ViewToPos(2, 1, 0)
	if got := s.Text(first, last); got != "hello world\nend" {
		t.Fatalf("got %q", got)
	}
}

func TestWordAt(t *testing.T) {
	s, _ := newTest(20, 1)
	feed(s, "ls /usr/lib64 -la")
	a, b := s.WordAt(s.ViewToPos(6, 0, 0))
	if got := s.Text(a, b); got != "/usr/lib64" {
		t.Fatalf("got %q", got)
	}
}
