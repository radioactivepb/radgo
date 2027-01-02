package terminal

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// wideSheet is lines of double width and height as programs write them.
const wideSheet = "\x1b#6Double width \x1b[4munder\x1b[m \x1b[4:3;31mcurly\x1b[m\n" +
	"\x1b#3\x1b[1;34mDouble height\x1b[m \x1b[7mAB\x1b[m \x1b[4mu\x1b[9ms\x1b[m\n" +
	"\x1b#4\x1b[1;34mDouble height\x1b[m \x1b[7mAB\x1b[m \x1b[4mu\x1b[9ms\x1b[m\n" +
	"normal ┌─┬─┐ ░▒▓█ \x1b[44mblue\x1b[m\n" +
	"\x1b#6┌─┬─┐ ░▒▓█ \x1b[44mblue\x1b[m \x1b[4:4mdots\x1b[m\n" +
	"\x1b#3┌─┬─┐ ░▒▓█ \x1b[44mblue\x1b[m\n\x1b#4┌─┬─┐ ░▒▓█ \x1b[44mblue\x1b[m\n" +
	"find me\n\x1b#6find me, select this\n\x1b#6cursor C\b"

// rtlSheet is right-to-left text among other text.
const rtlSheet = "ab שלום עולם (12) cd\n" +
	"العربية (ab) بيت كتاب 123\n" +
	"\x1b[31mسلام\x1b[m \x1b[4mسلام\x1b[m \x1b[7mسلام\x1b[m لا م\u200cم بَيْت\n" +
	"│ שלום │ سلام │ x\n" +
	"\x1b#6שלום سلام ab\n" +
	"\x1b#3שלום سلام ab\n\x1b#4שלום سلام ab\n" +
	"find שלום select עולם end\n" +
	"cursor שלום\b\b"

// arabicFonts are fixed fonts that have Hebrew and Arabic, the latter
// narrower and wider than a cell.
func arabicFonts(t testing.TB) (fonts []*text.Font) {
	for _, name := range []string{"dejavu-sans-mono.ttf", "dejavu-sans.ttf", "dejavu-sans-arabic.ttf"} {
		b, err := os.ReadFile("../../internal/testfont/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := text.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		fonts = append(fonts, f)
	}
	return fonts
}

// TestLayoutGolden draws lines of double size and right-to-left text, with a
// match marked, a selection and the cursor.
func TestLayoutGolden(t *testing.T) {
	for _, tc := range []struct{ name, text, mark, sel string }{
		{"wide", wideSheet, "find me", "select"},
		{"rtl", rtlSheet, "שלו", "ולם end"},
	} {
		g := newGridW(&Options{Bidi: true, Fonts: arabicFonts(t), FontSize: 15})
		g.c.showCursor = true
		h := harness(t, g, 460, 220, widget.Dark)
		g.Focus()
		c := g.c
		c.write([]byte(crlf(tc.text)))
		f := finder{c: c}
		f.Mark(regexp.MustCompile(tc.mark), [2]int{})
		at := strings.LastIndex(string(c.textMap().text), tc.sel)
		f.Show(at, at+len(tc.sel))
		h.Frame()
		h.Golden(fmt.Sprintf("testdata/layout-%s.png", tc.name), widgettest.Tolerance{Channel: 8, Pixels: 40})
	}
}

// TestLayoutOptions checks what the options turn on.
func TestLayoutOptions(t *testing.T) {
	for _, tc := range []struct {
		opt       *Options
		wide, rtl bool
	}{{nil, true, false}, {&Options{NoLineSizes: true}, false, false}, {&Options{Bidi: true}, true, true}} {
		for _, c := range []*core{NewView(tc.opt).c, NewOutput(tc.opt).c} {
			c.write([]byte("\x1b#6א"))
			ln := c.cursorLine()
			l := c.rowLayout(ln, c.scr.AbsLine(ln))
			if (l.wide == 2) != tc.wide || l.rtl(0) != tc.rtl {
				t.Errorf("%+v: %+v", tc.opt, l)
			}
		}
	}
}

// at is the point in column col of the grid on a row.
func (c *core) at(col float64, row int) gfx.Point {
	return gfx.Point{X: pad + col*c.cw, Y: pad + (float64(row)+0.5)*c.ch}
}

// TestLayoutSelect drags over lines of double width and right-to-left text:
// what lies between the characters under the pointer, in the order of the text.
func TestLayoutSelect(t *testing.T) {
	g := newGridW(&Options{Bidi: true, TextSizing: true})
	harness(t, g, 300, 300, widget.Dark)
	c := g.c
	n := c.cols
	// Drawn as "ab דגבא cd".
	c.write([]byte(crlf("ab אבגד cd\n\x1b#6wide אבג\nplain\n"+
		"\x1b[2 k") + strings.Repeat("x", 2) + "\x1b[1 k\r\n" +
		"a \x1b]66;w=2;א\x1b\\\x1b]66;w=3;ב\x1b\\ c\r\n" +
		strings.Repeat("x", n-2) + "אב\r\n"))
	for _, tc := range []struct {
		from, to gfx.Point
		want     string
	}{
		{c.at(0, 0), c.at(3.2, 0), "ab אבגד"}, // to the left end of the word
		{c.at(0, 0), c.at(6.9, 0), "ab"},      // to its right end, where it starts
		{c.at(6.9, 0), c.at(4.9, 0), "אב"},
		{c.at(4.9, 0), c.at(6.9, 0), "אב"},
		{c.at(3.1, 0), c.at(6.9, 0), "אבגד"},
		{c.at(5.9, 0), c.at(99, 0), "בגד cd"},
		{c.at(5.9, 0), c.at(-9, 0), "ab א"},
		{c.at(0, 1), c.at(7.9, 1), "wide"}, // each character has two columns
		{c.at(15.9, 1), c.at(10.1, 1), "אבג"},
		{c.at(2.1, 1), c.at(99, 2), "ide אבג\nplain"},
		// Blocks of sized text: a, a blank, ב in three cells, א in two.
		{c.at(6.9, 4), c.at(5.1, 4), "א"},
		{c.at(4.9, 4), c.at(2.1, 4), "ב"},
		{c.at(0, 4), c.at(2.1, 4), "a אב"},
		// A row that ends with such text: beyond its end is its end.
		{c.at(float64(n-3), 5), c.at(float64(n)+2, 5), "xאב"},
	} {
		c.startSel(tc.from, 1, 0)
		c.extendSel(tc.to)
		if s := c.selectedText(); s != tc.want {
			t.Errorf("%v to %v: %q, want %q", tc.from, tc.to, s, tc.want)
		}
	}
	c.startSel(c.at(3.5, 0), 2, 0)
	if s := c.selectedText(); s != "אבגד" {
		t.Errorf("double click: %q", s)
	}
	// Each cell is where its text is: the point in the middle of what is drawn
	// of it finds it.
	for ln := c.firstShown(); ln < c.firstShown()+int64(c.rows); ln++ {
		line := c.scr.AbsLine(ln)
		l := c.rowLayout(ln, line)
		for x := range l.n {
			if _, ok := c.scr.SizedText(line[x]); ok {
				continue
			}
			r := c.cellRect(ln, x)
			if got, _, _ := c.cellAt(gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}); got != (vt.Pos{Line: ln, Col: x}) {
				t.Fatalf("cell %d of line %d: found %v", x, ln, got)
			}
		}
	}
}

// TestLayoutFromRight selects in a paragraph that goes from right to left.
func TestLayoutFromRight(t *testing.T) {
	g := newGridW(&Options{Bidi: true})
	harness(t, g, 300, 300, widget.Dark)
	c := g.c
	n := float64(c.cols)
	c.write([]byte("\x1b[2 kab אב")) // drawn as "בא ab", on the right
	for _, tc := range []struct {
		from, to float64
		want     string
	}{
		{n + 1, 0.1, "ab אב"},
		{n + 1, n - 1.9, ""}, // where ab starts
		{n - 1.9, n - 0.1, "ab"},
		{n - 4.9, n - 3.1, "אב"},
		{n + 1, -3, "ab אב"},
	} {
		c.startSel(c.at(tc.from, 0), 1, 0)
		c.extendSel(c.at(tc.to, 0))
		if s := c.selectedText(); s != tc.want {
			t.Errorf("%v to %v: %q, want %q", tc.from, tc.to, s, tc.want)
		}
	}
}

// TestLayoutBlock selects a block: what is drawn in it, on each row.
func TestLayoutBlock(t *testing.T) {
	g := newGridW(&Options{Bidi: true})
	harness(t, g, 300, 300, widget.Dark)
	c := g.c
	c.write([]byte(crlf("ab אבגד cd\n0123456789\n\x1b#6abcdef")))
	for _, tc := range []struct {
		from, to gfx.Point
		clicks   int
		want     string
	}{
		{c.at(4.1, 0), c.at(5.9, 2), 1, "בג\n45\nc"}, // ג, then ב
		{c.at(5.9, 2), c.at(4.1, 0), 1, "בג\n45\nc"},
		{c.at(1.1, 0), c.at(3.9, 1), 1, "b ד\n123"},
		{c.at(3.1, 1), c.at(7.1, 2), 1, "34567\nbcd"}, // the half of b too
		{c.at(4.1, 0), c.at(4.1, 0), 2, "אבגד"},
	} {
		c.startSel(tc.from, tc.clicks, window.ModAlt)
		c.extendSel(tc.to)
		if s := c.selectedText(); s != tc.want {
			t.Errorf("%v to %v: %q, want %q", tc.from, tc.to, s, tc.want)
		}
	}
}

// TestLayoutPointer checks links, mouse reports, the cursor's place and what a
// screen reader gets on lines laid out in another way.
func TestLayoutPointer(t *testing.T) {
	v := NewView(&Options{Bidi: true, OnLink: func(string) {}})
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: 500, Height: 300, Theme: th})
	p := newPipeRW()
	v.Attach(p)
	c := v.c
	feed(t, h, p, v, "ab אב\x1b]8;;http://x/\x1b\\גד\x1b]8;;\x1b\\ cd\r\n\x1b#6wide\r\n\x1b#6אבג")
	for col, want := range []bool{3: true, 4: true, 5: false, 7: false} {
		if got := c.linkAt(c.at(float64(col)+0.5, 0)) != 0; got != want {
			t.Errorf("column %d: a link: %v", col, got)
		}
	}
	// The cursor is after the last letter, which is on the left.
	w := v.WindowRect()
	if s := v.TextInputSpec(); math.Abs(s.CaretX-w.X-pad-6*c.cw) > 1e-6 {
		t.Errorf("the input method is at %v", (s.CaretX-w.X-pad)/c.cw)
	}
	feed(t, h, p, v, "\x1b[1;4H")
	if s := v.TextInputSpec(); math.Abs(s.CaretX-w.X-pad-7*c.cw+1) > 1e-6 {
		t.Errorf("on a letter from right to left the input method is at %v", (s.CaretX-w.X-pad)/c.cw)
	}
	e := h.Find(a11y.RoleTerminal, "Terminal")
	if got, want := e.Text(), "ab אבגד cd\nwide\nאבג"; strings.TrimRight(got, "\n") != want {
		t.Errorf("a screen reader gets %q, want %q", got, want)
	}
	if got := e.Caret(); got != 3 {
		t.Errorf("caret %d", got)
	}
	p.take(t, 0)
	feed(t, h, p, v, "\x1b[?1000h\x1b[?1006h")
	for _, tc := range []struct {
		at   gfx.Point
		want string
	}{
		{c.at(6.5, 0), "4;1"}, // the first Hebrew letter
		{c.at(3.5, 0), "7;1"},
		{c.at(8.5, 0), "9;1"},
		{c.at(5.5, 1), "6;2"}, // the screen's column, as in xterm
		{c.at(5.5, 2), "2;3"}, // right half of the first letter, in columns 0 and 1
		{c.at(4.5, 2), "1;3"},
	} {
		q := gfx.Point{X: w.X + tc.at.X, Y: w.Y + tc.at.Y}
		for _, down := range []bool{true, false} {
			h.Root().Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: down, X: q.X, Y: q.Y})
		}
		want := "\x1b[<0;" + tc.want + "M\x1b[<0;" + tc.want + "m"
		if got := p.take(t, len(want)); got != want {
			t.Errorf("%v: %q, want %q", tc.at, got, want)
		}
	}
}

// TestJoinedLetters checks that the line between joined Arabic letters goes on
// over the edges of their cells, whose letters are narrower, and that there is
// none where letters are not joined.
func TestJoinedLetters(t *testing.T) {
	for _, size := range []float64{11, 14, 15.5, 23} {
		for _, scale := range []float64{1, 1.25, 2} {
			g := newGridW(&Options{Bidi: true, Fonts: arabicFonts(t), FontSize: size})
			th, _ := widgettest.Theme(widget.Dark)
			h := widgettest.New(t, g, &widgettest.Options{Width: 400, Height: 200, Scale: scale, Theme: th})
			c := g.c
			c.write([]byte(crlf("\u0628\u062a\u0628\u0646 \u0628\u200c\u062a\u0627\u0628\n\x1b#6\u0628\u062a\u0628\u0646")))
			h.Frame()
			img, bg := h.Image(), c.pal.Background
			w, ht := c.cellPx[0], c.cellPx[1]
			x0, y0 := int(math.Round(pad*scale)), int(math.Round(pad*scale))
			// ink is the most ink that a pixel of the column has.
			ink := func(x, row int) (most int) {
				for y := y0 + row*ht; y < y0+(row+1)*ht; y++ {
					most = max(most, int(img.RGBAAt(x0+x, y).R)-int(bg.R))
				}
				return most
			}
			for k := range c.runs {
				if strings.HasSuffix(k.s, "\u200c") && k.form != formRTL {
					t.Errorf("%q is joined: %d", k.s, k.form)
				}
			}
			// Drawn from the left: beh alef | teh | beh, a blank, noon beh
			// teh beh, each letter in a cell.
			for _, tc := range []struct {
				col, row int
				joined   bool
			}{
				{6, 0, true}, {7, 0, true}, {8, 0, true}, // noon to the first beh
				{1, 0, false}, // alef and the last beh
				{2, 0, true},  // teh and alef
				{2, 1, true}, {4, 1, true}, {6, 1, true},
			} {
				for _, dx := range []int{-1, 0} {
					if got := ink(tc.col*w+dx, tc.row); (got > 100) != tc.joined && (tc.joined || dx == 0) {
						t.Errorf("size %v at %v: row %d, edge %d%+d: ink %d, joined %v", size, scale, tc.row, tc.col, dx, got, tc.joined)
					}
				}
			}
		}
	}
}

// TestDamageHistoryOrder changes the end of a wrapped paragraph whose start is
// in the history, in view: that is then drawn in another order, though none of
// its cells has changed.
func TestDamageHistoryOrder(t *testing.T) {
	v := NewView(&Options{Bidi: true, Scrollback: 100})
	c := v.c
	r := newDirtyRig(t, v, c, &bufHost{w: 200, h: 80, scale: 1, bufs: make([]*gfx.Surface, 1)}, widget.Dark)
	c.write([]byte("אב" + strings.Repeat("!", c.cols-2) + "x\x1b7" + strings.Repeat("\r\n", c.rows-1)))
	c.setFollow(false)
	c.scrollLines(-5)
	r.frame()
	r.check("start")
	first := c.scr.FirstLine()
	if first != 0 || c.firstShown() != 0 || c.scr.LastLine()-int64(c.rows)+1 != 1 {
		t.Fatalf("the paragraph starts at line %d, in view from %d", first, c.firstShown())
	}
	if c.scr.Order(0).Col[2] != 2 {
		t.Fatal("the line is in another order already")
	}
	c.write([]byte("\x1b[H\u05d2"))
	r.frame()
	r.check("writing a letter from right to left")
	if c.scr.Order(0).Col[2] == 2 {
		t.Error("the line has the same order")
	}
}

// TestBidiLater turns the order of right-to-left text on and off while there is
// some.
func TestBidiLater(t *testing.T) {
	v := NewView(nil)
	c := v.c
	r := newDirtyRig(t, v, c, &bufHost{w: 200, h: 80, scale: 1, bufs: make([]*gfx.Surface, 2), keep: true}, widget.Dark)
	c.write([]byte("אבג abc"))
	r.frame()
	for _, on := range []bool{true, false} {
		v.Screen().SetBidi(on)
		v.Invalidate()
		r.frame()
		r.check(fmt.Sprint("turning it ", on))
		c.write([]byte("x"))
		r.frame()
		r.check("more")
		if l := c.rowLayout(c.cursorLine(), c.scr.AbsLine(c.cursorLine())); l.rtl(0) != on {
			t.Errorf("turned %v: %v", on, l)
		}
	}
}
