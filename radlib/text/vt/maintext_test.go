package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// MainText is what Text gives for the same rows, and does not change while
// a program shows the alternate screen (#386).
func TestMainText(t *testing.T) {
	r := rand.New(rand.NewSource(386))
	words := []string{"one", "two", "漢字", "e\u0301", "a much longer word", "  ", "👩‍🚀", "\r\n", "\r\n", "\t", "\x1b[31m", "\x1b[3;5H", "\x1b[K", "\x1b[2P"}
	for i := range 300 {
		cols, rows := 1+r.Intn(30), 1+r.Intn(8)
		s := NewScreen(cols, rows, &Options{Scrollback: r.Intn(40)})
		for range r.Intn(80) {
			fmt.Fprint(s, words[r.Intn(len(words))])
		}
		first, last := s.FirstLine(), s.LastLine()
		all := s.Text(Pos{Line: first}, Pos{Line: last, Col: cols - 1})
		var want [10]string
		for last >= first && strings.TrimSpace(s.Text(Pos{Line: last}, Pos{Line: last, Col: cols - 1})) == "" {
			last--
		}
		for n := range want {
			if last < first {
				break
			}
			from := first
			if n > 0 {
				from = max(first, last-int64(n)+1)
			}
			want[n] = s.Text(Pos{Line: from}, Pos{Line: last, Col: cols - 1})
		}
		check := func(when string) {
			t.Helper()
			for n, w := range want {
				if got := s.MainText(n); got != w {
					t.Fatalf("screen %d, %s: MainText(%d) %q, want %q", i, when, n, got, w)
				}
			}
			if got := s.MainText(-1); got != want[0] || strings.TrimRight(all, " \n") != strings.TrimRight(got, " \n") {
				t.Fatalf("screen %d, %s: MainText(-1) %q of %q", i, when, got, all)
			}
		}
		check("main screen")
		s.Write([]byte("\x1b[?1049h\x1b[Hfull-screen program\r\nmore\r\nmore"))
		check("alternate screen")
		if got := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: cols - 1}); cols > 4 && !strings.Contains(got, "more") {
			t.Fatalf("Text gives %q", got)
		}
		s.Resize(1+r.Intn(30), 1+r.Intn(8))
		got := s.MainText(0)
		s.Write([]byte("\x1b[?1049l"))
		if now := s.MainText(0); got != now {
			t.Fatalf("screen %d, resized: MainText %q, %q on the main screen", i, got, now)
		}
	}
}

func TestMainTextRows(t *testing.T) {
	s := NewScreen(5, 4, &Options{Scrollback: 10})
	if got := s.MainText(0); got != "" {
		t.Errorf("an empty screen has %q", got)
	}
	s.Write([]byte("first\r\n\r\nabcdefgh\r\n$ ls  "))
	for n, want := range []string{"first\n\nabcdefgh\n$ ls", "$ ls", "fgh\n$ ls", "abcdefgh\n$ ls", "\nabcdefgh\n$ ls", "first\n\nabcdefgh\n$ ls", "first\n\nabcdefgh\n$ ls"} {
		if got := s.MainText(n); got != want {
			t.Errorf("MainText(%d) %q, want %q", n, got, want)
		}
	}
}

func BenchmarkMainText(b *testing.B) {
	s := NewScreen(80, 24, &Options{Scrollback: 10000})
	for i := range 10000 {
		fmt.Fprintf(s, "line %d of a program that prints a good deal of text to its terminal\r\n", i)
	}
	for b.Loop() {
		s.MainText(0)
	}
}
