package vt

import (
	"math/rand"
	"slices"
	"testing"
)

func BenchmarkEncodeLine(b *testing.B) {
	s := NewScreen(200, 2, nil)
	s.Write([]byte("the quick brown fox jumps over the lazy dog 0123456789 abcdefghijklmnopqrstuvwxyz"))
	l := s.buf.lines[0]
	var h history
	h.setCap(1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.encode(l)
	}
}

// Encoding and decoding gives back the line, whatever it holds: runs of
// styles and links, wide and other characters, and blank tails of any
// style.
func TestHistoryEncodeRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var h history
	h.setCap(64)
	styles := []Style{{}, {FG: Indexed(2)}, {BG: RGB(1, 2, 3)}, {Attr: AttrBold}, {UL: 3}}
	for iter := 0; iter < 5000; iter++ {
		n := rng.Intn(120)
		l := make([]Cell, n)
		st, link := Style{}, uint16(0)
		for i := range l {
			if rng.Intn(6) == 0 {
				st = styles[rng.Intn(len(styles))]
			}
			if rng.Intn(10) == 0 {
				link = uint16(rng.Intn(3))
			}
			c := Cell{Rune: rune(0x20 + rng.Intn(0x5f)), Width: 1, Style: st, Link: link}
			switch rng.Intn(8) {
			case 0:
				c.Rune = rune(0x4e00 + rng.Intn(100))
			case 1:
				c = Cell{Style: st, Link: link} // half
			case 2:
				c.Rune = ' '
			}
			l[i] = c
		}
		// A blank tail, sometimes with a background.
		tail := rng.Intn(len(l) + 1)
		bt := blank(styles[rng.Intn(3)])
		for i := len(l) - tail; i < len(l); i++ {
			l[i] = bt
		}
		if n > 0 && rng.Intn(4) == 0 {
			l[n-1].Wrapped = true
		}
		h.push(slices.Clone(l))
		got := h.at(h.n - 1)
		if !slices.Equal(got, l) {
			t.Fatalf("iteration %d: line\n%v\ncame back as\n%v", iter, l, got)
		}
		// fillFrom: everything from it on equals the last cell.
		if n > 0 {
			for i := h.fillFrom; i < n; i++ {
				if l[i] != l[n-1] {
					t.Fatalf("iteration %d: fillFrom %d but cell %d differs", iter, h.fillFrom, i)
				}
			}
		}
	}
}

// A line reused after it scrolled into history is blank all the way,
// whether only its text or the whole of it needed blanking.
func TestScrolledLineReusedBlank(t *testing.T) {
	s := NewScreen(20, 3, nil)
	s.SetScrollback(10)
	for _, seq := range []string{"", "\x1b[44m", "\x1b[m"} {
		for i := 0; i < 6; i++ {
			s.Write([]byte(seq + "0123456789ab\r\n"))
		}
		line := s.ViewLine(2, 0)
		want := blank(s.cur.style)
		for x, c := range line {
			if c != want {
				t.Fatalf("after %q: cell %d of the new line is %+v", seq, x, c)
			}
		}
	}
}
