package vt

import (
	"math/rand"
	"reflect"
	"testing"
)

// The ASCII fast path (printASCII) must leave the screen exactly as
// printing byte by byte does.
func TestASCIIFastPathMatches(t *testing.T) {
	pieces := []string{
		"hello ", "world", "\r\n", "\n", "\r", "\t", "\b", "x", "  ", "0123456789abcdef",
		"日本", "é", "\U0001F44D\U0001F3FD", "؀", "\u200d", "️",
		"\x1b[31m", "\x1b[0m", "\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h",
		"\x1b(0", "\x1b(B", "\x0e", "\x0f", "\x1b[5G", "\x1b[3;7H", "\x1b[2K", "\x1b[@", "\x1b[2P",
		"\x1b[?2027h", "\x1b[?2027l", "\x1b]8;;http://x\x07", "\x1b]8;;\x07", "\x1b[3b",
		"qwertyuiopasdfghjklzxcvbnm", "\xe6\x97", "\xa5", "\x1b[?69h\x1b[2;4s", "\x1b[?69l",
	}
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 300; round++ {
		var in []byte
		for range 1 + rng.Intn(60) {
			in = append(in, pieces[rng.Intn(len(pieces))]...)
		}
		cols := 5 + rng.Intn(20)
		run := func(fast bool) *Screen {
			asciiFastPath = fast
			defer func() { asciiFastPath = true }()
			s := NewScreen(cols, 4, nil)
			s.SetScrollback(20)
			// Feed in random chunks, so runs are split too.
			for b := in; len(b) > 0; {
				n := 1 + rng.Intn(len(b))
				s.Write(b[:n])
				b = b[n:]
			}
			return s
		}
		seed := rng.Int63()
		rng.Seed(seed)
		a := run(true)
		rng.Seed(seed)
		b := run(false)
		ax, ay := a.Cursor()
		bx, by := b.Cursor()
		if ax != bx || ay != by || a.cur != b.cur {
			t.Fatalf("round %d %q: cursor %d,%d vs %d,%d (%+v vs %+v)", round, in, ax, ay, bx, by, a.cur, b.cur)
		}
		for n := a.FirstLine(); n <= a.LastLine(); n++ {
			if !reflect.DeepEqual(a.AbsLine(n), b.AbsLine(n)) {
				t.Fatalf("round %d %q (cols %d): line %d differs\nfast %v\nslow %v", round, in, cols, n, a.AbsLine(n), b.AbsLine(n))
			}
		}
		if a.HistoryLen() != b.HistoryLen() || a.lastRune != b.lastRune || a.lastCell != b.lastCell || a.lastAtEdge != b.lastAtEdge || a.gb != b.gb {
			t.Fatalf("round %d %q: state differs", round, in)
		}
	}
}
