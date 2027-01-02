package vt

import (
	"fmt"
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
		s := NewScreen(80, 24, &Options{OnReply: func([]byte) {}})
		s.Write(randomBytes(r, 200_000))
		// Finish whatever string or sequence is open, then RIS.
		s.Write([]byte("\x18\x1b\\\x1bc"))
		fresh := NewScreen(80, 24, &Options{OnReply: func([]byte) {}})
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
	s := NewScreen(80, 24, &Options{OnReply: func([]byte) {}})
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
	f.Add([]byte("\x1b_Ga=T,f=24,s=1,v=1,r=2000000000;AAAA\x1b\\\x1b_Ga=p,i=1,U=1,c=300\x1b\\"), uint8(5), uint8(5))
	f.Add([]byte("\x1b[    !p\x1b(((((B\x1b[1;2;3;4;5;6;7;8;9;10;11;12;13;14;15;16;17;18;19;20;21;22;23;24;25;26;27;28;29;30;31;32;33;34m"), uint8(20), uint8(4))
	f.Add([]byte("\x1b]8;id=a;http://x\x1b\\link\x1b]8;;\x1b\\e\u0301\u0302 \U0001F468\u200d\U0001F469 a\x1b[999999b"), uint8(8), uint8(3))
	f.Add([]byte("\x1b]133;A\x07$ \x1b]133;B\x07ls\x1b]133;C\x07out\r\n\x1b]133;D;0\x07\x1b[?2027h\x1b[6n\x1bP+q544e\x1b\\"), uint8(10), uint8(4))
	f.Add([]byte("\x1b]52;c;aGVsbG8=\x07\x1b]99;i=1:d=0;hi\x1b\\\x1b]1337;SetUserVar=a=Yg==\x07\x1b[22;0t\x1b[#P\x1b[#Q"), uint8(10), uint8(4))
	f.Add([]byte("\x1b]66;s=3:w=2:n=1:d=2;abc\a\x1b]66;s=2;de\a\x1b[2;2Hx\x1b[L\x1b]66;w=3;f\a\x1b[P"), uint8(20), uint8(4))
	f.Add([]byte("\x1b[?69h\x1b[3;9s日本語 wide text\x1b[2;6r\x1b[?6h\x1b[S\x1b[2'}\x1b[3'~\x1b[ @\x1b[2 A\x1b6\x1b9\x1b[4hx\x1b[2;4H\x1bM"), uint8(12), uint8(8))
	f.Add([]byte("\x1b_Ga=T,f=24,s=1,v=1,i=1,p=1,U=1;AAAA\x1b\\\x1b_Ga=p,i=1,p=2,P=1,H=-1\x1b\\\x1b_Ga=p,i=1,p=3,P=1,Q=2,V=2000000000\x1b\\\x1b[38;5;1m\U0010eeee\u0305\x1b[2;4r\x1b[S"), uint8(5), uint8(5))
	f.Add([]byte("abc\x1b#3\r\nabc\x1b#4\x1b[@\x1b[2P日本語\x1b[1;9Hx\x1b#6\n\n\x1b[2L\x1b[J"), uint8(12), uint8(5))
	f.Add([]byte("ab אב (גד) 12│ج\x1b[2 kאב\x1b#6漢א\x1b[?2501h\x1b]66;w=3;ab\aאבגדהוזחט\x1b[8l\x1b[1488;1;1;3;9$xא"), uint8(7), uint8(4))
	// Each over the fuzz targets' image budget (B1 of the v2-219-vt review).
	f.Add([]byte("\x1bPq\"1;1;300;300#1!300~-!300~\x1b\\"), uint8(20), uint8(10))
	f.Add([]byte("\x1b_Ga=T,f=32,s=200,v=200,o=z;eNrtwYEAAAAAw6D5U1/hAFUBAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAHwGcR4AAQ==\x1b\\"), uint8(20), uint8(10))
	f.Fuzz(func(t *testing.T, data []byte, cols, rows uint8) {
		s := NewScreen(int(cols)%200+1, int(rows)%100+1, &Options{OnReply: func([]byte) {}, Scrollback: 100, MaxImageBytes: fuzzImageBytes, TextSizing: true, LineSizes: true})
		s.SetCellPixels(int(cols)%20, int(rows)%40)
		s.SetBidi(true)
		orders := func() {
			for y := range s.rows {
				s.Dirty(y)
			}
			for n := s.FirstLine() - 1; n <= s.LastLine()+1; n++ {
				if o := s.Order(n); o != nil && len(o.Cell) != s.cols {
					t.Fatalf("an order of %d cells in %d columns", len(o.Cell), s.cols)
				}
			}
			s.ClearDirty()
		}
		half := len(data) / 2
		s.Write(data[:half])
		orders()
		s.Resize(int(rows)%150+1, int(cols)%60+1)
		orders()
		s.Write(data[half:])
		orders()
		if n := len(s.parser.inter); n > maxInter {
			t.Fatalf("%d intermediates", n)
		}
		checkImageBytes(t, s, fuzzImageBytes)
		if len(s.gfx.images) > maxImages ||
			len(s.gfx.placements) > maxPlacements || len(s.gfx.virtual) > maxPlacements || len(s.gfx.relative) > maxPlacements {
			t.Fatalf("images: %d bytes, %d images, %d+%d placements",
				s.gfx.bytes, len(s.gfx.images), len(s.gfx.placements), len(s.gfx.virtual))
		}
		_, r := s.Size()
		for off := 0; off <= s.HistoryLen(); off += 7 {
			for y := range r {
				s.Placeholders(s.ViewLine(y, off))
			}
			s.Images(off)
		}
		s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 1 << 20})
		s.LastOutput()
	})
}

func benchWrite(b *testing.B, data []byte) {
	s := NewScreen(200, 50, &Options{OnReply: func([]byte) {}})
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

// As a full-screen program draws: short coloured pieces all over.
func BenchmarkWriteMoves(b *testing.B) {
	var d []byte
	for i := 0; len(d) < 1<<20; i++ {
		d = fmt.Appendf(d, "\x1b[%d;%dH\x1b[3%dm%c\x1b[m", i*7%50+1, i*13%150+1, i%8, 'a'+i%26)
	}
	benchWrite(b, d)
}

func BenchmarkWriteRandom(b *testing.B) {
	benchWrite(b, randomBytes(rand.New(rand.NewSource(1)), 1<<20))
}
