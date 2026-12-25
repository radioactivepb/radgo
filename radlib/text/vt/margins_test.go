package vt

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The cases follow esctest2, xterm's test suite, at 10 columns by 5 rows
// with the margins at columns 3 and 7.
const testMargins = "\x1b[?69h\x1b[3;7s"

// letters fills a 10 by 5 screen with a to j in each row and its number at
// the first column.
const letters = "0bcdefghij\r\n1bcdefghij\r\n2bcdefghij\r\n3bcdefghij\r\n4bcdefghij"

func TestMarginsScreen(t *testing.T) {
	full := letters + testMargins
	for _, c := range []struct{ name, in, want string }{
		{"wrap", testMargins + "\x1b[1;4Habcdefghij", "   abcd\n  efghi\n  j\n\n"},
		{"wrap from the left", testMargins + "abcdefghi", "abcdefg\n  hi\n\n\n"},
		{"wrap past the right margin", testMargins + "\x1b[1;9Habc", "        ab\n  c\n\n\n"},
		{"no autowrap", testMargins + "\x1b[?7l\x1b[1;4Habcdefghij", "   abcj\n\n\n\n"},
		{"wide character at the margin", testMargins + "\x1b[1;3Habcd日x", "  abcd\n  日x\n\n\n"},
		{"wrap scrolls the columns", full + "\x1b[5;7Hxy",
			"0bcdefghij\n1bcdefghij\n2bcdefghij\n3bcdefxhij\n4by    hij"},
		{"insert mode", full + "\x1b[4h\x1b[1;4HXY", "0bcXYdehij\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4bcdefghij"},
		{"insert mode outside", full + "\x1b[4h\x1b[1;1HX\x1b[1;8HYZ", "XbcdefgYZj\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4bcdefghij"},
		{"ICH", full + "\x1b[1;4H\x1b[2@", "0bc  dehij\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4bcdefghij"},
		{"ICH outside", full + "\x1b[1;8H\x1b[2@\x1b[2;2H\x1b[@", letters},
		{"DCH", full + "\x1b[1;4H\x1b[2P", "0bcfg  hij\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4bcdefghij"},
		{"DCH outside", full + "\x1b[1;8H\x1b[2P", letters},
		{"IL", full + "\x1b[2;4H\x1b[2L", "0bcdefghij\n1b     hij\n2b     hij\n3bcdefghij\n4bcdefghij"},
		{"DL", full + "\x1b[2;4H\x1b[3M", "0bcdefghij\n1bcdefghij\n2b     hij\n3b     hij\n4b     hij"},
		{"IL and DL outside", full + "\x1b[2;1H\x1b[L\x1b[2;9H\x1b[M", letters},
		{"SU", full + "\x1b[2;4r\x1b[2S", "0bcdefghij\n1bcdefghij\n2b     hij\n3b     hij\n4bcdefghij"},
		{"SD", full + "\x1b[2;4r\x1b[9T", "0bcdefghij\n1b     hij\n2b     hij\n3b     hij\n4bcdefghij"},
		{"IND", full + "\x1b[5;4H\x1bD", "0bcdefghij\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4b     hij"},
		{"IND outside", full + "\x1b[5;1H\x1bD\n\x1b[5;8H\n", letters},
		{"many LF", full + "\x1b[5;4H\n\n\n\n", "0bcdefghij\n1b     hij\n2b     hij\n3b     hij\n4b     hij"},
		{"RI", full + "\x1b[1;4H\x1bM", "0b     hij\n1bcdefghij\n2bcdefghij\n3bcdefghij\n4bcdefghij"},
		{"RI outside", full + "\x1b[1;2H\x1bM\x1b[1;8H\x1bM", letters},
		{"DECIC", full + "\x1b[2;4r\x1b[2;5H\x1b[2'}", "0bcdefghij\n1bcd  ehij\n2bcd  ehij\n3bcd  ehij\n4bcdefghij"},
		{"DECDC", full + "\x1b[2;4r\x1b[2;5H\x1b[2'~", "0bcdefghij\n1bcdg  hij\n2bcdg  hij\n3bcdg  hij\n4bcdefghij"},
		{"DECIC outside", full + "\x1b[2;4r\x1b[1;5H\x1b['}\x1b[2;8H\x1b['}", letters},
		{"SL", full + "\x1b[4;5r\x1b[4;5H\x1b[2 @", "0bcdefghij\n1bcdefghij\n2bcdefghij\n3befg  hij\n4befg  hij"},
		{"SR", full + "\x1b[4;5r\x1b[4;5H\x1b[2 A", "0bcdefghij\n1bcdefghij\n2bcdefghij\n3b  cdehij\n4b  cdehij"},
		{"DECBI", full + "\x1b[4;5r\x1b[4;4H\x1b6\x1b6", "0bcdefghij\n1bcdefghij\n2bcdefghij\n3b cdefhij\n4b cdefhij"},
		{"DECFI", full + "\x1b[4;5r\x1b[4;6H\x1b9\x1b9", "0bcdefghij\n1bcdefghij\n2bcdefghij\n3bdefg hij\n4bdefg hij"},
		{"DECIC over the whole screen", letters + "\x1b[1;2H\x1b[99999'}", "0\n1\n2\n3\n4"},
		{"scroll cuts wide characters", "a日日日日b\x1b[?69h\x1b[3;6s\x1b[1;4H\x1b[M", "a      日b\n\n\n\n"},
		{"DCH cuts wide characters", "a日日日日b\x1b[?69h\x1b[3;6s\x1b[1;4H\x1b[P", "a日    日b\n\n\n\n"},
		{"erasing ignores the margins", full + "\x1b[1;4H\x1b[K\x1b[2;4H\x1b[1K\x1b[3;4H\x1b[9X\x1b[4;4H\x1b[J", "0bc\n    efghij\n2bc\n3bc\n"},
		{"DECALN resets them", full + "\x1b#8\x1b[1;4H\x1b[P", "EEEEEEEEE\nEEEEEEEEEE\nEEEEEEEEEE\nEEEEEEEEEE\nEEEEEEEEEE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newTest(10, 5)
			feed(s, c.in)
			expect(t, s, strings.ReplaceAll(c.want, "\r", ""))
			if n := s.HistoryLen(); n != 0 {
				t.Errorf("%d lines in the history", n)
			}
		})
	}
}

func TestMarginsCursor(t *testing.T) {
	for _, c := range []struct {
		name, in string
		x, y     int // from 1
	}{
		{"DECSLRM homes", "\x1b[?69h\x1b[3;3H\x1b[3;7s", 1, 1},
		{"DECSLRM homes to the origin", "\x1b[?69h\x1b[2;4r\x1b[?6h\x1b[3;7s", 3, 2},
		{"left not below right", "\x1b[?69h\x1b[3;3H\x1b[7;7s", 3, 3},
		{"CR inside", testMargins + "\x1b[1;5H\r", 3, 1},
		{"CR left of them", testMargins + "\x1b[1;2H\r", 1, 1},
		{"CR right of them", testMargins + "\x1b[1;9H\r", 3, 1},
		{"NEL right of them", testMargins + "\x1b[1;9H\x1bE", 3, 2},
		{"CNL right of them", testMargins + "\x1b[1;9H\x1b[E", 3, 2},
		{"CPL right of them", testMargins + "\x1b[3;9H\x1b[F", 3, 2},
		{"NEL", testMargins + "\x1b[1;5H\x1bE", 3, 2},
		{"CNL", testMargins + "\x1b[1;5H\x1b[2E", 3, 3},
		{"CPL", testMargins + "\x1b[4;5H\x1b[2F", 3, 2},
		{"LNM", testMargins + "\x1b[20h\x1b[1;5H\n", 3, 2},
		{"BS stops at the margin", testMargins + "\x1b[1;4H\b\b\b", 3, 1},
		{"BS left of it", testMargins + "\x1b[1;2H\b\b", 1, 1},
		{"CUB stops at the margin", testMargins + "\x1b[1;9H\x1b[99D", 3, 1},
		{"CUB left of it", testMargins + "\x1b[1;2H\x1b[99D", 1, 1},
		{"CUF stops at the margin", testMargins + "\x1b[1;1H\x1b[99C", 7, 1},
		{"CUF past it", testMargins + "\x1b[1;8H\x1b[99C", 10, 1},
		{"tab stops at the margin", testMargins + "\t", 7, 1},
		{"tab past it", testMargins + "\x1b[1;8H\t\t", 10, 1},
		{"back tab", testMargins + "\x1b[1;6H\x1b[Z", 1, 1},
		{"back tab in origin mode", testMargins + "\x1b[?6h\x1b[1;4H\x1b[Z", 3, 1},
		{"CUP without origin mode", testMargins + "\x1b[2;9H", 9, 2},
		{"CUP in origin mode", testMargins + "\x1b[?6h\x1b[2;2H", 4, 2},
		{"CUP in origin mode clamps", testMargins + "\x1b[?6h\x1b[9;99H", 7, 5},
		{"CHA in origin mode", testMargins + "\x1b[?6h\x1b[2G", 4, 1},
		{"HPR in origin mode", testMargins + "\x1b[?6h\x1b[2a", 5, 1},
		{"VPA in origin mode", testMargins + "\x1b[?6h\x1b[2G\x1b[3d", 4, 3},
		{"IL", testMargins + "\x1b[2;5H\x1b[L", 3, 2},
		{"DECFI at the edge of the screen", testMargins + "\x1b[2;10H\x1b9", 10, 2},
		{"DECBI at the edge of the screen", testMargins + "\x1b[2;1H\x1b6", 1, 2},
		{"DECRC to a region set since", "\x1b[?6h\x1b7\x1b[2;4r" + testMargins + "\x1b8", 3, 2},
		{"mode 69 off", testMargins + "\x1b[?69l\x1b[1;5H\r", 1, 1},
		{"DECSTR", testMargins + "\x1b[!p\x1b[1;5H\r", 1, 1},
		{"RIS", testMargins + "\x1bc\x1b[1;5H\r", 1, 1},
		{"CSI s saves without mode 69", "\x1b[2;5H\x1b[s\x1b[H\x1b[u", 5, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newTest(10, 5)
			feed(s, c.in)
			if x, y := s.Cursor(); x+1 != c.x || y+1 != c.y {
				t.Errorf("cursor at %d,%d, want %d,%d", x+1, y+1, c.x, c.y)
			}
		})
	}
}

func TestMarginsReports(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"DECRQM off", "\x1b[?69$p", "\x1b[?69;2$y"},
		{"DECRQM on", "\x1b[?69h\x1b[?69$p", "\x1b[?69;1$y"},
		{"XTSAVE", "\x1b[?69h\x1b[?69s\x1b[?69l\x1b[?69r\x1b[?69$p", "\x1b[?69;1$y"},
		{"DECRQSS", testMargins + "\x1bP$qs\x1b\\", "\x1bP1$r3;7s\x1b\\"},
		{"DECRQSS without margins", "\x1bP$qs\x1b\\", "\x1bP1$r1;10s\x1b\\"},
		{"CPR in origin mode", testMargins + "\x1b[?6h\x1b[2;3H\x1b[6n\x1b[?6n", "\x1b[2;3R\x1b[?2;3;1R"},
		{"CPR after DECRC", "\x1b[?6h\x1b7\x1b[?69h\x1b[5;9s\x1b8\x1b[6n", "\x1b[1;1R"},
		{"CPR without it", testMargins + "\x1b[2;3H\x1b[6n", "\x1b[2;3R"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, r := newTest(10, 5)
			feed(s, c.in)
			if got := string(*r); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Text wrapped at a margin is no long line, so a resize leaves it alone, and
// the margins are gone after it.
func TestMarginsResize(t *testing.T) {
	s, _ := newTest(10, 5)
	feed(s, "\x1b[?69h\x1b[6;10s\x1b[1;6Habcdefgh")
	expect(t, s, "     abcde\n     fgh\n\n\n")
	s.Resize(20, 5)
	expect(t, s, "     abcde\n     fgh\n\n\n")
	feed(s, "\x1b[4;18H12345")
	expect(t, s, "     abcde\n     fgh\n\n                 123\n45")

	// Also when they go before the character that wraps comes.
	s, _ = newTest(10, 3)
	feed(s, "\x1b[?69h\x1b[1;5sabcde\x1b[?69lf")
	s.Resize(20, 3)
	expect(t, s, "abcde\nf\n")
}

// REP leaves off what changes nothing, and the screen is the same as after
// all of it.
func TestMarginsRepeat(t *testing.T) {
	for i, char := range []string{"a", "日", "é", "\U0001F1E9", "\U0001F1E9"} {
		mode := "\x1b[?2027h"
		if i == 4 {
			mode = "\x1b[?2027l" // each letter of a flag is one cell
		}
		for _, at := range []string{"1;1", "2;4", "4;3", "5;5", "5;9", "1;10"} {
			for right := 3; right <= 8; right++ {
				setup := mode + letters + "\x1b[2;4r\x1b[?69h\x1b[2;" + strconv.Itoa(right) + "s\x1b[" + at + "H"
				for n := 60; n < 80; n++ {
					a, _ := newTest(10, 5)
					feed(a, setup+char+"\x1b["+strconv.Itoa(n)+"b")
					b, _ := newTest(10, 5)
					feed(b, setup+strings.Repeat(char, n+1))
					if text(a) != text(b) || a.cur != b.cur {
						t.Fatalf("%s %d times at %s, right margin %d:\n%s\n%v, want\n%s\n%v", char, n, at, right, text(a), a.cur, text(b), b.cur)
					}
				}
			}
		}
	}
}

// An image that hangs below the screen scrolls away as with every character
// printed, and one beside the margins stays.
func TestMarginsRepeatImage(t *testing.T) {
	for _, col := range []string{"1", "50"} {
		for _, n := range []int{100, 1000, 2000, 3000} {
			setup := "\x1b[?69h\x1b[1;40s\x1b[23;" + col + "H\x1b_Ga=T,f=24,s=1,v=1,c=10,r=30,C=1;AAAA\x1b\\\x1b[23;1H"
			a, _ := newTest(80, 24)
			feed(a, setup+"a\x1b["+strconv.Itoa(n)+"b")
			b, _ := newTest(80, 24)
			feed(b, setup+strings.Repeat("a", n+1))
			x, y := a.Images(0), b.Images(0)
			if len(x) != len(y) || len(x) > 0 && (x[0].Row != y[0].Row || x[0].Col != y[0].Col) || a.cur != b.cur {
				t.Errorf("column %s, %d times: %+v, want %+v", col, n, x, y)
			}
		}
	}
}

// 1 KB of REP between narrow margins took seconds, as almost every
// character scrolled the region.
func TestMarginsRepeatTime(t *testing.T) {
	s, _ := newTest(200, 50)
	start := time.Now()
	feed(s, "\x1b[?69h\x1b[2;3s\x1b[2;3Ha"+strings.Repeat("\x1b[65535b", 128))
	if d := time.Since(start); d > Slowly(time.Second) {
		t.Errorf("took %v", d)
	}
}

// Images between the margins scroll with the text there, others stay.
func TestMarginsImages(t *testing.T) {
	s, _ := newTest(10, 5)
	s.SetCellPixels(10, 10)
	// A 10x10 image, so one cell, at columns 1 and 4 of row 3.
	img := "\x1b_Ga=T,f=24,s=10,v=10,C=1;" + b64(string(make([]byte, 300))) + "\x1b\\"
	feed(s, "\x1b[3;1H"+img+"\x1b[3;4H"+img+testMargins)
	at := func() (r []int) {
		for _, p := range s.gfx.placements {
			r = append(r, int(p.line-s.hist.total)*10+p.Col)
		}
		return r
	}
	check := func(step string, want ...int) {
		t.Helper()
		got := map[int]bool{}
		for _, v := range at() {
			got[v] = true
		}
		ok := len(got) == len(want)
		for _, v := range want {
			ok = ok && got[v]
		}
		if !ok {
			t.Errorf("%s: images at %v, want %v (row*10+column)", step, at(), want)
		}
	}
	check("start", 20, 23)
	feed(s, "\x1b[S")
	check("SU", 20, 13)
	feed(s, "\x1b[2;4H\x1b[2'}")
	check("DECIC", 20, 15)
	feed(s, "\x1b[2 A")
	check("SR past the margin", 20)
	feed(s, "\x1b[1;5H\x1b_Ga=T,f=24,s=50,v=10;"+b64(string(make([]byte, 1500)))+"\x1b\\")
	if x, y := s.Cursor(); x != 6 || y != 0 {
		t.Errorf("cursor at %d,%d after an image over the margin, want 6,0", x, y)
	}
}

// Whatever comes in, the cursor and the margins stay on the screen, every
// wide character keeps its other half, and nothing changes outside of the
// margins while the cursor is kept between them.
func TestMarginsRandom(t *testing.T) {
	pieces := []string{
		"hello ", "日本", "x", "\r", "\n", "\b", "\t", "\U0001F44D\U0001F3FD", "\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h",
		"\x1b[2@", "\x1b[3P", "\x1b[L", "\x1b[2M", "\x1b[S", "\x1b[2T", "\x1b[2'}", "\x1b[3'~", "\x1b[ @", "\x1b[2 A",
		"\x1b6", "\x1b9", "\x1bD", "\x1bE", "\x1bM", "\x1b[2;3H", "\x1b[9;99H", "\x1b[3G", "\x1b[C", "\x1b[9D", "\x1b[3b", "\x1b[2Z", "0123456789abcdef",
	}
	rng := rand.New(rand.NewSource(1))
	for range 400 {
		cols, rows := 6+rng.Intn(12), 4+rng.Intn(4)
		left := rng.Intn(cols - 2)
		right := left + 1 + rng.Intn(cols-left-1)
		s := NewScreen(cols, rows, nil)
		feed(s, "\x1b[?2027h\x1b[?7l")
		for y := range rows {
			s.moveTo(0, y)
			feed(s, strings.Repeat("#", cols))
		}
		feed(s, "\x1b[?7h\x1b[?69h\x1b[?6h")
		s.left, s.right = left, right
		s.moveTo(0, 0)
		var in string
		for range 40 {
			in += pieces[rng.Intn(len(pieces))]
		}
		feed(s, in)
		if s.left != left || s.right != right || s.cur.x < left || s.cur.x > right || s.HistoryLen() != 0 {
			t.Fatalf("%q: cursor %d outside of %d..%d, or margins %d..%d, or history %d", in, s.cur.x, left, right, s.left, s.right, s.HistoryLen())
		}
		for y := range rows {
			line := s.Line(y)
			for x, c := range line {
				if (x < left || x > right) && c.Rune != '#' {
					t.Fatalf("%q: %d..%d: column %d of row %d changed to %q", in, left, right, x, y, c.Rune)
				}
				if c.Width == 2 && (x+1 >= cols || line[x+1].Width != 0) || c.Width == 0 && (x == 0 || line[x-1].Width != 2) {
					t.Fatalf("%q: half a wide character at %d,%d", in, x, y)
				}
			}
		}
	}
}
