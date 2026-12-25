package vt

import (
	"bytes"
	"math/rand"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

// The fast paths (parser.fast, printASCII, printAlone) must leave the
// screen exactly as going byte by byte does, and answer the same.
func TestFastPathMatches(t *testing.T) {
	pieces := []string{
		"hello ", "world", "\r\n", "\n", "\r", "\t", "\b", "x", "  ", "0123456789abcdef",
		"日本", "é", "\U0001F44D\U0001F3FD", "؀", "\u200d", "️",
		"\x1b[31m", "\x1b[0m", "\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h",
		"\x1b(0", "\x1b(B", "\x0e", "\x0f", "\x1b[5G", "\x1b[3;7H", "\x1b[2K", "\x1b[@", "\x1b[2P",
		"\x1b[?2027h", "\x1b[?2027l", "\x1b]8;;http://x\x07", "\x1b]8;;\x07", "\x1b[3b",
		"qwertyuiopasdfghjklzxcvbnm", "\xe6\x97", "\xa5", "\x1b[?69h\x1b[2;4s", "\x1b[?69l",
		// Characters of the blocks printAlone knows, and what joins them.
		"ñ", "Жж", "┌─┐", "█", "⣿", "\ue0b0", "かな", "カ", "漢字漢字", "é", "か\u3099", "字\ufe0f", "한", "ᄀ", "ᅡ", "क्", "ष",
		// Control sequences, usual, odd, broken off and wrong.
		"\x1b[1;38;5;200mz", "\x1b[4:3;58:2::1:2:3mz", "\x1b[;;mz", "\x1b[38;2;1;2;3;48;5;4mz", "\x1b[1;2", ";5H", "\x1b[",
		"\x1b[1\r;2H", "\x1b[3\x18", "\x1b[2\x1b[1mz", "\x1b[1 q", "\x1b[1?2h", "\x1b[1$", "\x1b[\x7f3Cz", "\x1b[5é", "\x1b[99999999999Cz",
		"\x1b[6n", "\x1b[?6n", "\x1b[>c", "\x1b[c", "\x1b[?25$p", "\x1b[1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;1;3mz",
		"\x1b[:3m", "\x1b[A", "\x1b[2J", "\x1b[1;3r", "\x1b[r", "\x1bM", "\x1b7", "\x1b8", "\x18", "\x1a", "\x7f", "\xff", "\xc3", "\xf0\x9f",
	}
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 1500; round++ {
		var in []byte
		for range 1 + rng.Intn(60) {
			in = append(in, pieces[rng.Intn(len(pieces))]...)
		}
		cols := 5 + rng.Intn(20)
		var replies [2][]byte
		run := func(fast bool) *Screen {
			fastPath = fast
			defer func() { fastPath = true }()
			to := &replies[0]
			if fast {
				to = &replies[1]
			}
			s := NewScreen(cols, 4, &Options{OnReply: func(b []byte) { *to = append(*to, b...) }})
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
		if !bytes.Equal(replies[0], replies[1]) {
			t.Fatalf("round %d %q: answers %q, byte by byte %q", round, in, replies[1], replies[0])
		}
	}
}

// What aloneWidth says of a character is what the tables say: its width,
// and that it starts a cluster of its own and leaves nothing for the next.
func TestAloneWidth(t *testing.T) {
	known := 0
	for r := rune(0); r <= 0x10ffff; r++ {
		w := aloneWidth(r)
		if w == 0 {
			continue
		}
		known++
		if got := uw.Rune(r); got != w {
			t.Errorf("%U: width %d, the table has %d", r, w, got)
		}
		if st, boundary := segment.GraphemePlain.Next(r); !boundary || st != segment.GraphemePlain {
			t.Errorf("%U: state %#x, boundary %v after an ordinary character", r, st, boundary)
		}
	}
	if known == 0 {
		t.Error("no character is known")
	}
}

// reset leaves nothing of a sequence, however many parameters it had.
func TestParamsReset(t *testing.T) {
	for n := range maxParams + 3 {
		var p params
		for i := range n {
			p.digit(i%9 + 1)
			p.next(true)
		}
		p.digit(7)
		if p.reset(); p != (params{}) {
			t.Errorf("after %d parameters and a digit: %+v", n, p)
		}
	}
}
