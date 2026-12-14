package vt

import (
	"math/rand"
	"reflect"
	"testing"
)

// randomBytes is weighted towards escape sequences so the parser reaches
// its odd states, not just printable noise.
func randomBytes(r *rand.Rand, n int) []byte {
	pieces := [][]byte{
		[]byte("\x1b["), []byte("\x1b[?"), []byte("\x1b]"), []byte("\x1bP"), []byte("\x1b_G"),
		[]byte("\x1b"), []byte(";"), []byte("\x07"), []byte("\x1b\\"), []byte("é"), []byte("世"),
		[]byte("🎉"), []byte("́"), []byte("\r\n"), []byte("\x1b[?1049h"), []byte("\x1b[?1049l"),
		[]byte("\x1b[2;5r"), []byte("\x1b7"), []byte("\x1b8"), []byte("\x1b[38;2;1;2;3m"),
	}
	out := make([]byte, 0, n)
	for len(out) < n {
		switch r.Intn(4) {
		case 0:
			out = append(out, pieces[r.Intn(len(pieces))]...)
		case 1:
			out = append(out, byte('0'+r.Intn(10)))
		default:
			out = append(out, byte(r.Intn(256)))
		}
	}
	return out
}

// state is the part of a screen a program can observe after RIS.
type state struct {
	Cols, Rows   int
	Primary, Alt [][]Cell
	SavedP       cursor
	SavedA       cursor
	Cur          cursor
	Top, Bot     int
	Autowrap     bool
	Insert       bool
	Modes        Modes
	Tabs         []bool
	Title        string
	OnAlt        bool
	Images       int
}

func snapshot(s *Screen) state {
	return state{
		s.cols, s.rows, s.primary.lines, s.alt.lines, s.primary.saved, s.alt.saved,
		s.cur, s.top, s.bot, s.autowrap, s.insert, s.modes, s.tabs, s.title,
		s.buf == s.alt, len(s.Images(0)),
	}
}

func TestResetAfterRandomBytesMatchesFresh(t *testing.T) {
	for seed := int64(1); seed <= 30; seed++ {
		r := rand.New(rand.NewSource(seed))
		s := NewScreen(80, 24, func([]byte) {})
		s.Write(randomBytes(r, 200_000))
		// Finish whatever string or sequence is open, then RIS.
		s.Write([]byte("\x18\x1b\\\x1bc"))
		fresh := NewScreen(80, 24, func([]byte) {})
		a, b := snapshot(s), snapshot(fresh)
		if !reflect.DeepEqual(a, b) {
			va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
			for i := 0; i < va.NumField(); i++ {
				if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
					t.Errorf("seed %d: %s differs after RIS", seed, va.Type().Field(i).Name)
				}
			}
			return
		}
	}
}

// Random bytes interleaved with resizes must never panic or leave the
// cursor outside the grid.
func TestRandomBytesAndResizeStorm(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	s := NewScreen(80, 24, func([]byte) {})
	s.SetScrollback(500)
	for i := 0; i < 3000; i++ {
		s.Write(randomBytes(r, r.Intn(4000)))
		if r.Intn(3) == 0 {
			s.Resize(1+r.Intn(200), 1+r.Intn(80))
		}
		cols, rows := s.Size()
		x, y := s.Cursor()
		if x < 0 || x >= cols || y < 0 || y >= rows {
			t.Fatalf("step %d: cursor %d,%d outside %dx%d", i, x, y, cols, rows)
		}
		for yy := 0; yy < rows; yy++ {
			if len(s.Line(yy)) != cols {
				t.Fatalf("step %d: line %d has %d cells, want %d", i, yy, len(s.Line(yy)), cols)
			}
		}
		for off := 0; off <= s.HistoryLen(); off += 37 {
			s.Images(off)
		}
	}
}

func FuzzScreen(f *testing.F) {
	f.Add([]byte("\x1b[?1049h\x1b[5;10rhello\x1b[3S\x1bc"), uint8(80), uint8(24))
	f.Add([]byte("\x1bPq#0;2;100;0;0#0~~~~\x1b\\"), uint8(10), uint8(5))
	f.Add([]byte("\x1b_Ga=T,f=24,s=1,v=1;AAAA\x1b\\"), uint8(3), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, cols, rows uint8) {
		s := NewScreen(int(cols)%200+1, int(rows)%100+1, func([]byte) {})
		s.SetScrollback(100)
		half := len(data) / 2
		s.Write(data[:half])
		s.Resize(int(rows)%150+1, int(cols)%60+1)
		s.Write(data[half:])
		s.Images(0)
	})
}

func benchWrite(b *testing.B, data []byte) {
	s := NewScreen(200, 50, func([]byte) {})
	s.SetScrollback(10000)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Write(data)
	}
}

func BenchmarkWriteASCII(b *testing.B) {
	var d []byte
	for i := 0; len(d) < 1<<20; i++ {
		d = append(d, "the quick brown fox jumps over the lazy dog 0123456789 abcdefghijklmnopqrstuvwxyz\r\n"...)
	}
	benchWrite(b, d)
}

func BenchmarkWriteColour(b *testing.B) {
	var d []byte
	for len(d) < 1<<20 {
		d = append(d, "\x1b[1;32mgreen\x1b[0m \x1b[38;2;10;20;30mtrue\x1b[m \x1b[4munder\x1b[24m text here\r\n"...)
	}
	benchWrite(b, d)
}

func BenchmarkWriteUnicode(b *testing.B) {
	var d []byte
	for len(d) < 1<<20 {
		d = append(d, "héllo wörld 世界こんにちは 🎉🚀 ñandú é\r\n"...)
	}
	benchWrite(b, d)
}

func BenchmarkWriteRandom(b *testing.B) {
	benchWrite(b, randomBytes(rand.New(rand.NewSource(1)), 1<<20))
}
