package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// rectScreen is a screen of 8 by 4 cells with a letter in each.
func rectScreen() *Screen {
	s := NewScreen(8, 4, &Options{TextSizing: true})
	s.Write([]byte("abcdefgh\r\nijklmnop\r\nqrstuvwx\r\nyzABCDEF\x1b[2;3H"))
	return s
}

func TestRectangles(t *testing.T) {
	const plain = "abcdefgh|ijklmnop|qrstuvwx|yzABCDEF"
	for _, c := range []struct{ name, in, want string }{
		{"fill", "\x1b[42;2;3;3;5$x", "abcdefgh|ij***nop|qr***vwx|yzABCDEF"},
		{"fill all", "\x1b[42$x", "********|********|********|********"},
		{"fill past the edges", "\x1b[42;3;7;99;99$x", "abcdefgh|ijklmnop|qrstuv**|yzABCD**"},
		{"fill from outside", "\x1b[42;9;9;9;9$x", "abcdefgh|ijklmnop|qrstuvwx|yzABCDE*"},
		{"fill, upside down", "\x1b[42;3;3;2;5$x", plain},
		{"fill, no character", "\x1b[;1;1;2;2$x", "  cdefgh|  klmnop|qrstuvwx|yzABCDEF"},
		{"fill with line drawing", "\x1b(0\x1b[113;1;1;1;2$x", "──cdefgh|ijklmnop|qrstuvwx|yzABCDEF"},
		{"fill with a control", "\x1b[7$x\x1b[127$x\x1b[155$x", plain},
		{"fill with a wide one", "\x1b[28450$x", plain},
		{"fill with a mark", "\x1b[769$x", plain},
		{"fill with a letter", "\x1b[233;1;1;1;2$x", "éécdefgh|ijklmnop|qrstuvwx|yzABCDEF"},
		{"erase", "\x1b[2;3;3;5$z", "abcdefgh|ij   nop|qr   vwx|yzABCDEF"},
		{"erase all", "\x1b[$z", "|||"},
		{"selective", "\x1b[2;3H\x1b[1\"qXY\x1b[\"q\x1b[2;2;3;5${", "abcdefgh|i XY nop|q    vwx|yzABCDEF"},
		{"copy", "\x1b[1;1;2;2;1;3;5$v", "abcdefgh|ijklmnop|qrstabwx|yzABijEF"},
		{"copy, down and right over itself", "\x1b[1;1;3;4;1;2;2$v", "abcdefgh|iabcdnop|qijklvwx|yqrstDEF"},
		{"copy, up and left over itself", "\x1b[2;2;4;5;1;1;1$v", "jklmefgh|rstumnop|zABCuvwx|yzABCDEF"},
		{"copy past the edge", "\x1b[1;1;4;4;1;3;7$v", "abcdefgh|ijklmnop|qrstuvab|yzABCDij"},
		{"copy to outside", "\x1b[1;1;2;2;1;9;9$v", "abcdefgh|ijklmnop|qrstuvwx|yzABCDEa"},
		{"copy to the first cell", "\x1b[2;2;2;3$v", "jkcdefgh|ijklmnop|qrstuvwx|yzABCDEF"},
		{"origin mode", "\x1b[?69h\x1b[2;3r\x1b[3;6s\x1b[?6h\x1b[42;1;1;9;2$x", "abcdefgh|ij**mnop|qr**uvwx|yzABCDEF"},
		{"copy in origin mode", "\x1b[?69h\x1b[2;3r\x1b[3;6s\x1b[?6h\x1b[1;1;9;9;1;2;2$v", "abcdefgh|ijklmnop|qrsklmwx|yzABCDEF"},
		{"margins without origin mode", "\x1b[?69h\x1b[2;3r\x1b[3;6s\x1b[42;1;1;1;8$x", "********|ijklmnop|qrstuvwx|yzABCDEF"},
		{"unknown", "\x1b[1;1;2;2$w\x1b[1;1;2;2*z", plain},
	} {
		s := rectScreen()
		s.Write([]byte(c.in))
		if got := screenRows(s); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// The cursor stays, a pending wrap with it, and so does the style for text.
func TestRectanglesLeaveTheCursor(t *testing.T) {
	for _, in := range []string{"\x1b[42$x", "\x1b[$z", "\x1b[${", "\x1b[1;1;2;2;1;3;5$v", "\x1b[1;1;2;2;1$r", "\x1b[1;1;2;2;1$t"} {
		s := rectScreen()
		s.Write([]byte("\x1b[2;8H\x1b[31mX"))
		before := s.cur
		s.Write([]byte(in))
		if s.cur != before {
			t.Errorf("%q: cursor %+v, was %+v", in, s.cur, before)
		}
	}
}

func TestRectangleStyles(t *testing.T) {
	s := rectScreen()
	s.Write([]byte("\x1b[31;44;1m\x1b[42;1;1;1;2$x\x1b[2;1;2;2$z"))
	if got, want := s.Cell(1, 0).Style, s.cur.style; got != want {
		t.Errorf("filled with %+v, want %+v", got, want)
	}
	if got, want := s.Cell(1, 1).Style, (Style{BG: Indexed(4)}); got != want {
		t.Errorf("erased to %+v, want %+v", got, want)
	}
	s.Write([]byte("\x1b[1;1;1;2${"))
	if got, want := s.Cell(1, 0), (Cell{Rune: ' ', Width: 1, Style: s.cur.style}); got != want {
		t.Errorf("selective erase leaves %+v, want %+v", got, want)
	}
}

// attrs shows the attributes of a screen's cells, a letter for each cell.
func attrs(s *Screen) string {
	cols, rows := s.Size()
	var out []string
	for y := range rows {
		b := []byte(strings.Repeat(".", cols))
		for x := range cols {
			for _, a := range []struct {
				is  Attr
				say byte
			}{{AttrBold, 'b'}, {AttrUnderline, 'u'}, {AttrBlink, 'k'}, {AttrReverse, 'r'}, {AttrInvisible, 'i'}, {AttrBold | AttrReverse, 'B'}} {
				if s.Cell(x, y).Style.Attr&(a.is|AttrBold) == a.is || s.Cell(x, y).Style.Attr&a.is == a.is && a.say == 'B' {
					b[x] = a.say
				}
			}
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "|")
}

func TestRectangleAttributes(t *testing.T) {
	const none = "........|........|........|........"
	for _, c := range []struct{ name, in, want string }{
		{"rectangle", "\x1b[2*x\x1b[2;3;3;5;7$r", "........|..rrr...|..rrr...|........"},
		{"text", "\x1b[2;3;3;5;7$r", "........|..rrrrrr|rrrrr...|........"},
		{"text asked for", "\x1b[2*x\x1b[*x\x1b[2;3;3;5;7$r", "........|..rrrrrr|rrrrr...|........"},
		{"after a reset", "\x1b[2*x\x1b[!p\x1b[2;3;3;5;7$r", "........|..rrrrrr|rrrrr...|........"},
		{"several", "\x1b[2*x\x1b[1;1;1;2;1;7$r", "BB......|........|........|........"},
		{"on and off", "\x1b[1;1;1;4;7$r\x1b[1;2;1;3;27$r", "r..r....|........|........|........"},
		{"all off", "\x1b[1;1;1;4;1;7$r\x1b[1;2;1;3;0$r", "B..B....|........|........|........"},
		{"off, then on", "\x1b[1;1;1;4;1$r\x1b[1;2;1;3;0;7$r", "brrb....|........|........|........"},
		{"turned over", "\x1b[1;1;1;4;7$r\x1b[1;3;1;6;7$t", "rr..rr..|........|........|........"},
		{"turned over twice at once", "\x1b[1;1;1;4;7;7$t", none},
		{"codes that are none", "\x1b[1;1;1;4;99$r\x1b[1;1;1;4;9$t", none},
		{"colours are no attributes", "\x1b[1;1;1;4;38;5;1;48:5:7$r", none},
		{"all turned over", "\x1b[1;1;1;2;7$r\x1b[1;1;1;3;0;4;5$t", "bbB.....|........|........|........"},
		{"nothing said", "\x1b[1;1;1;4$r\x1b[1;1;1;4$t", none},
	} {
		s := rectScreen()
		s.Write([]byte(c.in))
		if got := attrs(s); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}

	// An underline turned over goes with its style.
	s := rectScreen()
	s.Write([]byte("\x1b[1;1;1;2;4:3$r"))
	s.Write([]byte("\x1b[1;1;1;2;4$t"))
	if a, b := s.Cell(0, 0).Style.Attr, s.Cell(1, 0).Style.Attr; a != 0 || b != 0 {
		t.Errorf("attributes %x, %x", a, b)
	}
}

// DECCARA takes colours, and 0 leaves them.
func TestRectangleColours(t *testing.T) {
	s := rectScreen()
	s.Write([]byte("\x1b[2*x\x1b[1;1;1;2;4:3;38:5:10;48:2:1:2:3;1$r\x1b[1;2;1;3;0;34$r"))
	for x, want := range []Style{
		{FG: Indexed(10), BG: RGB(1, 2, 3), Attr: AttrBold.WithUnderline(UnderlineCurly)},
		{FG: Indexed(4), BG: RGB(1, 2, 3)},
		{FG: Indexed(4)},
		{},
	} {
		if got := s.Cell(x, 0).Style; got != want {
			t.Errorf("cell %d: %+v, want %+v", x, got, want)
		}
	}
}

// What kitty's own test for DECCARA does.
func TestRectangleAsKitty(t *testing.T) {
	s := NewScreen(5, 5, nil)
	s.Write([]byte("\x1b[$r\x1b[;;;;4:3;38:5:10;48:2:1:2:3;1$r\x1b[1;2;2;3;22;39$r\x1b[2*x\x1b[3;2;4;3;34$r\x1b[*x"))
	for y := range 5 {
		for x := range 5 {
			want := Style{FG: Indexed(10), BG: RGB(1, 2, 3), Attr: AttrBold.WithUnderline(UnderlineCurly)}
			if y == 0 && x > 0 || y == 1 && x < 3 {
				want.FG, want.Attr = DefaultColor, want.Attr&^AttrBold
			}
			if (y == 2 || y == 3) && (x == 1 || x == 2) {
				want.FG = Indexed(4)
			}
			if got := s.Cell(x, y).Style; got != want {
				t.Errorf("cell %d, %d: %+v, want %+v", x, y, got, want)
			}
		}
	}
}

// What an edge goes through is not left in halves.
func TestRectanglesCutWide(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"fill", "漢漢漢\x1b[42;1;2;1;3$x", " ** 漢"},
		{"erase", "漢漢漢\x1b[1;4;1;4$z", "漢  漢"},
		{"copy of a right half", "漢bcd\x1b[1;2;1;3;1;2;1$v", " b"},
		{"copy of a left half", "a漢cd\x1b[1;1;1;2;1;2;1$v", "a"},
		{"copy into one", "ab漢漢\x1b[1;1;1;2;1;1;4$v", "ab ab"},
		{"copy of one", "漢bcd\x1b[1;1;1;2;1;1;4$v", "漢b漢"},
	} {
		s := NewScreen(8, 2, nil)
		s.Write([]byte(c.in))
		row := 0
		if strings.Contains(c.in, ";1;2;1$v") {
			row = 1
		}
		if got := strings.TrimRight(rowText(s, row), " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Its attributes change as a whole.
	s := NewScreen(8, 1, nil)
	s.Write([]byte("漢漢漢\x1b[2*x\x1b[1;2;1;3;7$r"))
	if got, want := attrs(s), "..rr...."; got != want {
		t.Errorf("attributes %s, want %s", got, want)
	}
}

// Text that goes on in the next row ends where a rectangle has its last cell.
func TestRectanglesEndWraps(t *testing.T) {
	for _, in := range []string{"\x1b[42;1;8;1;8$x", "\x1b[1;8;1;8$z", "\x1b[1;8;1;8${", "\x1b[3;1;3;1;1;1;8$v"} {
		s := NewScreen(8, 3, nil)
		s.Write([]byte("abcdefghijk"))
		s.Write([]byte(in))
		if s.Cell(7, 0).Wrapped {
			t.Errorf("%q: the row still goes on", in)
		}
	}
}

func TestRectangleReplies(t *testing.T) {
	var got string
	s := NewScreen(8, 3, &Options{OnReply: func(b []byte) { got += string(b) }})
	s.Write([]byte("\x1b[1*x\x1bP$q*x\x1b\\\x1b[2*x\x1bP$q*x\x1b\\\x1b[3*x\x1bP$q*x\x1b\\"))
	if want := "\x1bP1$r1*x\x1b\\\x1bP1$r2*x\x1b\\\x1bP1$r2*x\x1b\\"; got != want {
		t.Errorf("DECSACE: %q, want %q", got, want)
	}
}

// Rectangles among everything else: no half of a wide character and no part of
// a block is left over, on screens of every size.
func TestRectanglesRandom(t *testing.T) {
	pieces := []string{
		"ab漢字cd", "漢", "\r\n", "\x1b[H", "\x1b[?69h", "\x1b[2;5s", "\x1b[2;4r", "\x1b[?6h", "\x1b[?6l", "\x1b[?69l", "\x1b[r",
		"\x1b[?1049h", "\x1b[?1049l", "\x1b]66;s=2;A\x07", "\x1b]66;s=3:w=2;bc\x07", "\x1b]66;w=2;d\x07", "\x1b[1\"q", "\x1b[0\"q",
		"\x1b[44m", "\x1b[m", "\x1b[2*x", "\x1b[*x",
	}
	for seed := range int64(3000) {
		r := rand.New(rand.NewSource(seed))
		s := NewScreen(1+r.Intn(12), 1+r.Intn(6), &Options{Scrollback: 20, TextSizing: true})
		var in []string
		for range 30 {
			p := pieces[r.Intn(len(pieces))]
			if r.Intn(2) == 0 {
				n := func() int { return r.Intn(14) }
				at := fmt.Sprintf("%d;%d;%d;%d", n(), n(), n(), n())
				p = []string{"\x1b[42;" + at + "$x", "\x1b[" + at + "$z", "\x1b[" + at + "${", "\x1b[" + at + ";1;7$r", "\x1b[" + at + ";1;7$t",
					"\x1b[" + at + fmt.Sprintf(";1;%d;%d$v", n(), n())}[r.Intn(6)]
			}
			if r.Intn(20) == 0 {
				s.Resize(1+r.Intn(12), 1+r.Intn(6))
			}
			in = append(in, p)
			s.Write([]byte(p))
			for y, line := range s.buf.lines {
				for x, c := range line {
					half := c.Width == 2 && (x+1 == len(line) || line[x+1].Width != 0) || c.Width == 0 && (x == 0 || line[x-1].Width != 2)
					part := false
					if b, ok := s.SizedText(c); ok && b.Col > 0 {
						left, ok := s.SizedText(line[max(x-1, 0)])
						b.Col--
						part = !ok || left != b
					}
					if half || part {
						t.Fatalf("seed %d: cell %d of row %d is half of something after %q", seed, x, y, in)
					}
				}
			}
		}
	}
}

// What DECCARA's codes do is worked out once. It must be what they do to each
// style on its own.
func TestRectangleStyleChange(t *testing.T) {
	codes := []string{"0", "1", "2", "3", "4", "4:0", "4:3", "4:9", "5", "7", "8", "9", "21", "22", "23", "24", "25", "27", "28", "29", "31", "38;5;0",
		"38:2:1:2:3", "39", "42", "48;2;4;5;6", "49", "53", "55", "58:5:0", "58:5:7", "58:2::1:2:3", "58:2::4:5:6", "59", "95", "103", "77"}
	r := rand.New(rand.NewSource(1))
	pick := func() string {
		var c []string
		for range 1 + r.Intn(5) {
			c = append(c, codes[r.Intn(len(codes))])
		}
		return strings.Join(c, ";")
	}
	for range 5000 {
		s := NewScreen(2, 1, nil)
		before, sgr := pick(), pick()
		s.Write([]byte("\x1b[" + before + "ma\x1b[1;1;1;1;" + sgr + "$r"))
		// SGR itself, but for 0, which sets the colours too.
		want := NewScreen(2, 1, nil)
		want.Write([]byte("\x1b[" + before + "m"))
		for _, c := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(sgr, "38;5;0", "38,5,0"), "48;2;4;5;6", "48,2,4,5,6"), ";") {
			c = strings.ReplaceAll(c, ",", ";")
			if c == "0" {
				c = "22;23;24;25;27;28;29;55"
			}
			want.Write([]byte("\x1b[" + c + "m"))
		}
		want.Write([]byte("a"))
		g, w := s.Cell(0, 0).Style, want.Cell(0, 0).Style
		gu, _ := s.UnderlineColor(g)
		if wu, _ := want.UnderlineColor(w); gu != wu {
			t.Fatalf("%s, then %s: underline colour %x, want %x", before, sgr, gu, wu)
		}
		if g.UL, w.UL = 0, 0; g != w {
			t.Fatalf("%s, then %s: %+v, want %+v", before, sgr, g, w)
		}
	}
}

// A copy over itself, in every direction, is of what was there before, with
// wide characters cut by each edge.
func TestRectangleCopyOverItself(t *testing.T) {
	// The rectangle is columns 3 to 8 of rows 2 to 4: it cuts a wide character
	// at both edges of row 2, at the left of row 3 and at the right of row 4.
	lines := []string{"abcdefghijkl", "A漢B漢漢CDE", "F漢GHIJKLMN", "OPQRST漢UVW", "mnopqrstuvwx"}
	for _, d := range [][2]int{{0, -1}, {0, 1}, {-1, 0}, {1, 0}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}, {0, -2}, {0, 2}, {0, 0}} {
		s := NewScreen(12, 5, nil)
		s.Write([]byte(strings.Join(lines, "\r\n")))
		was := make([][]Cell, 5)
		for y := range was {
			was[y] = append(was[y], s.Line(y)...)
		}
		const top, left, h, w = 1, 2, 3, 6
		s.Write(fmt.Appendf(nil, "\x1b[%d;%d;%d;%d;1;%d;%d$v", top+1, left+1, top+h, left+w, top+1+d[0], left+1+d[1]))
		checkWide(t, s)
		for y := range 5 {
			for x := range 12 {
				from, in := was[y][x], false
				if fy, fx := y-d[0], x-d[1]; fy >= top && fy < top+h && fx >= left && fx < left+w {
					from, in = was[fy][fx], true
					if from.Width == 0 && fx == left || from.Width == 2 && fx == left+w-1 {
						from = Cell{Rune: ' ', Width: 1}
					}
				}
				got := s.Cell(x, y)
				if !in && got != from {
					// Only what the edge of the copy cuts goes.
					if from.Width == 1 || got.Rune != ' ' {
						t.Errorf("by %v: cell %d, %d outside is %+v, was %+v", d, x, y, got, from)
					}
				} else if got != from {
					t.Errorf("by %v: cell %d, %d is %+v, want %+v", d, x, y, got, from)
				}
			}
		}
	}
}

// One sequence costs no more than a pass or two over the screen, whatever it
// asks for and whatever is there. NewScreen has no limit of its own; this is a
// million cells, far more than any window has.
func TestRectanglesCost(t *testing.T) {
	defer func(n int) { maxULTable = n }(maxULTable)
	maxULTable = 64
	const n, all = 1000, "1;1;99999999;99999999"
	for _, c := range []struct{ name, in string }{
		{"DECCRA", "\x1b[" + all + ";1;1;2$v"},
		{"DECFRA", "\x1b[42;" + all + "$x"},
		{"DECERA", "\x1b[" + all + "$z"},
		{"DECSERA", "\x1b[" + all + "${"},
		{"DECCARA", "\x1b[" + all + strings.Repeat(";1;4:3;58:2::1:2:3", 3) + "$r"},
		{"DECRARA", "\x1b[" + all + ";1;4;5;7;8$t"},
	} {
		s := NewScreen(n, n, &Options{TextSizing: true})
		// All underline colours are in use, each cell is unlike the one before,
		// and there are wide characters and sized text.
		for u := range maxULTable {
			s.Write(fmt.Appendf(nil, "\x1b[4;58:2::9:9:%dmx", u))
		}
		s.Write([]byte("\x1b[m\x1b]66;s=7:w=7;A\x07\x1b[8;1H"))
		s.Write([]byte(strings.Repeat("\x1b[31ma\x1b[32m漢", n*(n-8)/3)))
		start := time.Now()
		s.Write([]byte(c.in))
		if d := time.Since(start); d > Slowly(500*time.Millisecond) { // it is 3 to 30 ms
			t.Errorf("%s: %v for a million cells", c.name, d)
		}
	}
}
