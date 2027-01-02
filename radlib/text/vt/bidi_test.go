package vt

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
)

func bidiScreen(cols, rows int) *Screen {
	s := NewScreen(cols, rows, &Options{TextSizing: true, LineSizes: true, Scrollback: 1000})
	s.SetBidi(true)
	return s
}

// drawnText shows the screen as it is to be drawn, with a + behind each row
// that has an order.
func drawnText(s *Screen) string {
	var rows []string
	for y := range s.rows {
		l, o := s.Line(y), s.Order(s.hist.total+int64(y))
		var b strings.Builder
		for col := range l {
			c := l[col]
			if o != nil {
				c = l[o.Cell[col]]
			}
			b.WriteString(s.CellText(c))
		}
		t := strings.TrimRight(b.String(), " ")
		if o != nil {
			t += "+"
		}
		rows = append(rows, t)
	}
	return strings.TrimRight(strings.Join(rows, "|"), "|")
}

func TestOrder(t *testing.T) {
	// Hebrew letters in the order of the alphabet: אבגדהוז.
	for _, c := range []struct{ name, in, want string }{
		{"plain", "abc def", "abc def"},
		{"Hebrew", "ab אבג cd", "ab גבא cd+"},
		{"alone", "אבג", "גבא+"},
		{"two words", "אב גד", "דג בא+"},
		{"numbers", "אב 12 גד", "דג 12 בא+"},
		{"a number at the end", "אב 12", "12 בא+"},
		{"brackets", "אב (ab)", "בא (ab)+"},
		{"brackets inside", "אב(ג)ד", "ד)ג(בא+"},
		{"Arabic", "a \u0627\u0628\u062a", "a \u062a\u0628\u0627+"},
		{"Arabic digits alone", "\u0661\u0662", "\u0661\u0662"},
		{"marks stay with their letter", "א\u05b8ב", "בא\u05b8+"},
		{"a wide character", "א＜ב", "ב＜א+"},
		{"line drawing separates", "אב│גד", "בא│דג+"},
		{"with blanks beside it", "אב │ גד │", "בא │ דג │+"},
		{"and from right to left", "\x1b[2 kאב │ x", "    x │ בא+|          +|          +"},
		{"line drawing as tmux sends it", "אב\x1b(0x\x1b(Bגד", "בא│דג+"},
		{"words with other text between", "אב x גד", "בא x דג+"},
		{"wrapped", "abcdefgאבגדה", "abcdefgגבא+|הד+"},
		{"a wrapped line of its own", "abcdefghijאב", "abcdefghij|בא+"},
		{"the paragraph decides", "אבגדהוזחטי12", "יטחזוהדגבא+|12"},
		{"not the line before", "אב\r\n12", "בא+|12"},
		{"erased", "אב\r\x1b[K", ""},
		{"from right to left", "\x1b[2 kab אב", "     בא ab+|          +|          +"},
		{"back again", "\x1b[2 k\x1b[1 kab", "ab"},
		{"by default", "\x1b[2 k\x1b[ kab", "ab"},
		{"the first letter decides", "\x1b[?2501hאב ab\r\nab אב\r\n12", "     ab בא+|ab בא+|12"},
		{"or what is set", "\x1b[?2501h\x1b[2 k12", "        12+|          +|          +"},
		{"the program does it", "\x1b[8lאב", "אב"},
		{"from right to left", "\x1b[8l\x1b[2 kאב12", "      21בא+|          +|          +"},
		{"no more", "\x1b[8l\x1b[8hאב", "בא+"},
		{"DECSTR", "\x1b[8l\x1b[!pאב", "בא+"},
		{"each screen", "\x1b[8lאב\x1b[?1049h\x1b[Hאב", "בא+"},
		{"and back", "אב\x1b[?1049h\x1b[8l\x1b[?1049l", "בא+"},
		{"a wide line", "\x1b#6אבab", "באab+"},
		{"from right to left", "\x1b#6\x1b[2 kab", "   ab+|          +|          +"},
		{"sized text", sizedSeq("w=3", "א") + "ב", "בא+"},
		{"over several rows", sizedSeq("s=2", "א") + "בג", "אבג"},
	} {
		s := bidiScreen(10, 3)
		s.Write([]byte(c.in))
		if strings.Contains(c.in, "\x1b]66") {
			// A block's other cells have no text.
			if got := strings.ReplaceAll(drawnText(s), " ", ""); got != c.want {
				t.Errorf("%s: %s, want %s", c.name, got, c.want)
			}
		} else if got := drawnText(s); got != strings.ReplaceAll(c.want, " +", "+") && got != trimBlank(c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		checkOrders(t, s, c.name)
	}
}

// trimBlank takes the blanks at the end of each row away.
func trimBlank(s string) string {
	rows := strings.Split(s, "|")
	for i, r := range rows {
		if r, ok := strings.CutSuffix(r, "+"); ok {
			rows[i] = strings.TrimRight(r, " ") + "+"
		}
	}
	return strings.Join(rows, "|")
}

// checkOrders checks that the orders are what they would be if they were worked
// out anew, and that each has every cell once.
func checkOrders(t *testing.T, s *Screen, what string) {
	t.Helper()
	got := map[int64]*RowOrder{}
	for n := s.LastLine(); n >= s.FirstLine(); n-- {
		if o := s.Order(n); o != nil {
			got[n] = &RowOrder{slices.Clone(o.Col), slices.Clone(o.Cell), slices.Clone(o.RTL), o.FromRight}
		}
	}
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		s.staleOrders() // each on its own
		clear(s.bidi.paras)
		o := s.Order(n)
		if (o == nil) != (got[n] == nil) || o != nil && !slices.Equal(o.Cell, got[n].Cell) {
			t.Fatalf("%s: line %d is drawn as %v, and asked for alone as %v", what, n, got[n], o)
		}
		if o == nil {
			continue
		}
		if len(o.Col) != s.cols || len(o.Cell) != s.cols || len(o.RTL) != s.cols {
			t.Fatalf("%s: line %d has an order of %d cells", what, n, len(o.Col))
		}
		l := s.AbsLine(n)
		for x, col := range o.Col {
			if o.Cell[col] != x {
				t.Fatalf("%s: line %d: cell %d is in column %d, which has cell %d", what, n, x, col, o.Cell[col])
			}
			if l[x].Width == 2 && o.Col[x+1] != col+1 {
				t.Fatalf("%s: line %d: the halves of cell %d are apart", what, n, x)
			}
		}
	}
	s.staleOrders()
}

func TestOrderOff(t *testing.T) {
	var got string
	s := NewScreen(10, 2, &Options{OnReply: func(b []byte) { got += string(b) }})
	s.Write([]byte("אב\x1b[8$p\x1b[?2501$p\x1b[2 k\x1b[?2501h\x1b[8l"))
	if s.Order(0) != nil || got != "\x1b[8;4$y\x1b[?2501;0$y" {
		t.Errorf("off: %v, %q", s.Order(0), got)
	}
	got = ""
	s.SetBidi(true) // for the text that is there too
	s.Write([]byte("\x1b[8$p\x1b[?2501$p\x1b[8l\x1b[?2501h\x1b[8$p\x1b[?2501$p\x1b[8h"))
	if want := "\x1b[8;1$y\x1b[?2501;2$y\x1b[8;2$y\x1b[?2501;1$y"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if o := s.Order(0); o == nil || o.Col[0] != 9 || !o.RTL[0] {
		t.Errorf("on: %v", o)
	}
	if s.Order(-1) != nil || s.Order(2) != nil {
		t.Error("lines that are not there have an order")
	}
	s.Write([]byte("\x1bc"))
	if s.bidi.any {
		t.Error("a reset with no history keeps looking")
	}
}

// A paragraph with more rows than are put in order together.
func TestOrderLong(t *testing.T) {
	s := bidiScreen(4, 3)
	s.Write([]byte("x\r\n" + strings.Repeat("אב12 ", 700) + "\r\nאב"))
	checkOrders(t, s, "long")
	s = bidiScreen(4, 3)
	s.SetScrollback(300) // its start is gone
	s.Write([]byte(strings.Repeat("אב12 ", 700)))
	checkOrders(t, s, "cut off")
}

// Dirty has the rows that are drawn in another way than at the last
// ClearDirty, whichever row has changed.
func TestOrderDirty(t *testing.T) {
	s := bidiScreen(6, 4)
	s.Write([]byte("אבגדהו12"))
	s.ClearDirty()
	for y := range 4 {
		if s.Dirty(y) {
			t.Errorf("row %d is dirty at once", y)
		}
	}
	s.Write([]byte("\x1b[HA\x1b[3;1H")) // the first row no longer goes on
	if !s.Dirty(0) || s.Dirty(3) {
		t.Errorf("dirty: %v", s.dirty)
	}

	pieces := []string{"אבג ", "abc ", "12 ", "(", "\r\n", "\x1b[H", "\x1b[2;3H", "\x1b[K", "\x1b[3;1H", "\x1b[L", "\x1b[M", "│", "漢", "\x1b[2J", "\x1b[S", "\x1b[T", "\x1b[3P",
		"\x1b[2@", "\x1b[?1049h", "\x1b[?1049l", "\x1b[2 k", "\x1b[ k", "\x1b[?2501h", "\x1b[?2501l", "\x1b[8l", "\x1b[8h", "\x1b[2;3r", "\x1b[r", "\x1b#6", "\x1b#3", "\x1b#5", "\x1bc", "\x1b[3J",
		sizedSeq("s=2", "אב"), sizedSeq("w=3", "ג"), "\x1b[!p", "אבגדהוזחטיכלמנס"}
	for seed := range int64(3000) {
		r := rand.New(rand.NewSource(seed))
		s := bidiScreen(2+r.Intn(8), 1+r.Intn(5))
		in, drawn := "", map[int]string{}
		for range 30 {
			for range 1 + r.Intn(3) {
				p := pieces[r.Intn(len(pieces))]
				in += p
				s.Write([]byte(p))
			}
			if r.Intn(8) == 0 {
				s.Resize(2+r.Intn(8), 1+r.Intn(5))
				in += fmt.Sprintf(" (%dx%d) ", s.cols, s.rows)
			}
			if r.Intn(20) == 0 {
				s.SetScrollback(r.Intn(10))
				in += " (scrollback) "
			}
			// As a front end does it: what it has moves up, and dirty rows are
			// drawn again.
			if n := s.Shifted(); n > 0 {
				for y := range s.rows {
					drawn[y] = drawn[y+n]
				}
			}
			for y := range s.rows {
				now := drawnRow(s, y)
				if s.Dirty(y) {
					drawn[y] = now
				} else if drawn[y] != now {
					t.Fatalf("seed %d, %q: row %d is not dirty: %q, was %q", seed, in, y, now, drawn[y])
				}
			}
			s.ClearDirty()
			if r.Intn(4) == 0 {
				checkOrders(t, s, fmt.Sprintf("seed %d, %q", seed, in))
			}
		}
	}
}

func drawnRow(s *Screen, y int) string {
	l, o := s.Line(y), s.Order(s.hist.total+int64(y))
	b := fmt.Append(nil, s.LineSize(l))
	for _, c := range l {
		b = append(b, s.CellText(c)...)
	}
	if o != nil {
		b = fmt.Append(b, o.Cell, o.RTL)
	}
	return string(b)
}

// Asking again costs nothing, also when the screen has changed elsewhere.
func TestOrderAllocs(t *testing.T) {
	s := bidiScreen(20, 10)
	s.Write([]byte(strings.Repeat("אבג abc ", 20)))
	s.Order(0)
	if n := testing.AllocsPerRun(100, func() {
		for y := range int64(10) {
			s.Order(y)
		}
	}); n > 0 {
		t.Errorf("%v allocations for orders that are known", n)
	}
	home := []byte("\x1b[H")
	s.Order(0)
	if n := testing.AllocsPerRun(100, func() { s.Write(home); s.Order(0) }); n > 0 {
		t.Errorf("%v allocations for a paragraph that is as it was", n)
	}
	s = bidiScreen(20, 10)
	s.Write([]byte("plain"))
	x := []byte("x")
	if n := testing.AllocsPerRun(100, func() { s.Write(x); s.Dirty(0); s.Order(0); s.ClearDirty() }); n > 0 {
		t.Errorf("%v allocations without right-to-left text", n)
	}
}

func BenchmarkOrder(b *testing.B) {
	for _, c := range []struct{ name, text string }{
		{"plain", "the quick brown fox jumps over the lazy dog "},
		{"Hebrew", "שלום עולם, זה טקסט בעברית עם 12 מספרים "},
		{"Hebrew, all new", "שלום עולם, זה טקסט בעברית עם 12 מספרים "},
	} {
		anew := strings.Contains(c.name, "new")
		for _, wrapped := range []bool{false, true} {
			name := c.name + "/lines"
			if wrapped {
				name = c.name + "/one_paragraph"
			}
			b.Run(name, func(b *testing.B) {
				s := bidiScreen(200, 50)
				for range 50 {
					line := []rune(strings.Repeat(c.text, 200/len([]rune(c.text))+1))[:200]
					if !wrapped {
						line = append(line[:190], '\r', '\n')
					}
					s.Write([]byte(string(line)))
				}
				s.ClearDirty()
				b.ReportAllocs()
				home := []byte("\x1b[H")
				for b.Loop() {
					s.Write(home)
					if anew {
						clear(s.bidi.paras)
					}
					for y := range 50 {
						s.Dirty(y)
						s.Order(s.hist.total + int64(y))
					}
					s.ClearDirty()
				}
			})
		}
	}
}

// Rows that SettleRedraw puts back into the history change the numbers of the
// lines, without a Write.
func TestOrderSettleRedraw(t *testing.T) {
	s := NewScreen(20, 2, &Options{Scrollback: 100})
	s.SetBidi(true)
	s.PtySized(20)
	s.SetShellEditing(true)
	s.Write([]byte("older\r\n\x1b[?2004h$ \r\nאב ab\r\nabcdefghijklmnopqrs漢xyz\r\none\r\ntwo\r\n"))
	s.ResizeAtRedraw(12, 2)
	s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r$ ")) // the shell goes up a row
	s.PtySized(12)
	if len(s.prompt.held) == 0 {
		t.Fatal("no rows are held")
	}
	order := func() (out []string) {
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			out = append(out, fmt.Sprint(s.Order(n)))
		}
		return out
	}
	order()
	s.SettleRedraw()
	got := order()
	s.staleOrders()
	if want := order(); !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// Every way into a cell notes that there is right-to-left text.
func TestOrderNoted(t *testing.T) {
	for r := rune(0); r <= 0x10ffff; r++ {
		if c := bidi.LookupClass(r); (c == bidi.R || c == bidi.AL || c == bidi.AN) && !mayBeRTL(r) && r != '\u200f' {
			t.Errorf("%U is %v", r, c)
		}
		if mayBeRTL(r) && aloneWidth(r) != 0 {
			t.Errorf("%U is printed without a look at it", r)
		}
	}
	for _, c := range []struct{ name, in string }{
		{"printed", "א"},
		{"repeated", "א\x1b[3b"},
		{"DECFRA", "\x1b[1488;1;1;1;3$x"},
		{"sized", sizedSeq("w=2", "א")},
		{"sized, then resized", sizedSeq("w=7", "aאב")},
	} {
		s := bidiScreen(8, 2)
		s.Write([]byte(c.in))
		if strings.Contains(c.name, "resized") {
			s.Resize(4, 2)
		}
		if s.Order(s.hist.total) == nil {
			t.Errorf("%s: no order for %q", c.name, rowText(s, 0))
		}
	}
}
