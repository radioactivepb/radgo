package terminal

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// sizedSheet is text of many sizes, as programs write it.
const sizedSheet = "\x1b[1;34m\x1b]66;s=3;Release notes\x1b\\\x1b[m\n\n\n" +
	"\x1b]66;s=2;A heading, twice the size\x1b\\\n\n" +
	"Normal text with a superscript: E = mc\x1b]66;n=1:d=2:w=1;2\x1b\\ and a footnote\x1b]66;n=1:d=2:w=2;[12]\x1b\\, H\x1b]66;n=1:d=2:v=1:w=1;2\x1b\\O.\n" +
	"\x1b]66;w=5;hello\x1b\\ hello \x1b]66;s=2:n=1:d=2:v=2:w=8;half as large, mid\x1b\\ \x1b[4m\x1b]66;s=2;under\x1b\\\x1b[m " +
	"\x1b[4:3;31m\x1b]66;s=2;curly\x1b\\\x1b[m \x1b[9m\x1b]66;s=2;strike\x1b\\\x1b[m\n\n" +
	"\x1b[7m\x1b]66;s=2;reverse\x1b\\\x1b[m \x1b]66;s=2;┌─┐\x1b\\ \x1b]66;s=2:w=3;too wide for it\x1b\\ \x1b]66;s=2:w=4;שלום\x1b\\ " +
	"\x1b]66;s=2:w=5:n=1:d=2:v=1:h=1;end\x1b\\\n\n" +
	"find \x1b]66;s=2;me\x1b\\ select \x1b]66;s=2;this\x1b\\ cursor \x1b]66;s=2;C\x1b\\\b"

// TestSizedGolden draws text of other sizes, with a match marked, a
// selection and the cursor on it, all over whole blocks. Without the
// option the text has the normal size.
func TestSizedGolden(t *testing.T) {
	for _, on := range []bool{true, false} {
		g := newGridW(&Options{TextSizing: on})
		g.c.showCursor = true
		h := harness(t, g, 700, 260, widget.Dark)
		g.Focus()
		c := g.c
		c.write([]byte(crlf(sizedSheet)))
		f := finder{c: c}
		f.Mark(regexp.MustCompile("me$|me select"), [2]int{})
		at := strings.Index(string(c.textMap().text), "this")
		f.Show(at, at+2)
		h.Frame()
		h.Golden(fmt.Sprintf("testdata/sized-%v.png", on), widgettest.Tolerance{Channel: 8, Pixels: 40})
	}
}

// TestSizedOff checks that text sizes are off unless asked for.
func TestSizedOff(t *testing.T) {
	for _, on := range []bool{false, true} {
		c := NewView(&Options{TextSizing: on}).c
		c.write([]byte("\x1b]66;s=2;A\x1b\\"))
		if _, ok := c.scr.SizedText(c.scr.AbsLine(c.scr.FirstLine())[0]); ok != on {
			t.Errorf("TextSizing %v: sized cells %v", on, ok)
		}
	}
	if c := newGridW(nil).c; c.opt.TextSizing {
		t.Error("on by default")
	}
}

// TestSizedSelect checks that the pointer selects whole blocks, from any
// of their rows and to the nearer side, and that they are copied once.
func TestSizedSelect(t *testing.T) {
	g := newGridW(&Options{TextSizing: true})
	harness(t, g, 500, 200, widget.Dark)
	c := g.c
	c.write([]byte(crlf("x \x1b]66;s=2;ab\x1b\\ y\n\n\x1b]66;s=3:w=4;some words\x1b\\\n\n\nend")))
	// The middle of column col of the row, moved by dx cells.
	at := func(col float64, row int) gfx.Point {
		return gfx.Point{X: pad + col*c.cw, Y: pad + (float64(row)+0.5)*c.ch}
	}
	for _, tc := range []struct {
		from, to gfx.Point
		want     string
	}{
		{at(2.2, 0), at(3.8, 0), "a"},
		{at(2.2, 1), at(3.8, 1), "a"}, // the lower row
		{at(2.2, 1), at(5.9, 0), "ab"},
		{at(3.2, 0), at(5.9, 1), "b"}, // from the right half of a
		{at(2.2, 0), at(2.8, 1), ""},
		{at(0, 0), at(7.6, 0), "x ab y"},
		{at(5, 3), at(7, 4), "some words"},
		{at(7, 4), at(1, 2), "some words"},
		{at(1, 4), at(2.9, 5), "some words\n\n\nend"},
	} {
		c.startSel(tc.from, 1, 0)
		c.extendSel(tc.to)
		if s := c.selectedText(); s != tc.want {
			t.Errorf("%v to %v: %q, want %q", tc.from, tc.to, s, tc.want)
		}
	}
	c.startSel(at(4.9, 1), 2, 0)
	if s := c.selectedText(); s != "ab" {
		t.Errorf("double click: %q", s)
	}
	c.startSel(at(6.5, 4), 3, 0)
	if s := c.selectedText(); s != "some words" {
		t.Errorf("triple click: %q", s)
	}
}

// TestSizedFind checks that a match in a block's text marks and selects
// the whole block, and that offsets and positions agree.
func TestSizedFind(t *testing.T) {
	g := newGridW(&Options{TextSizing: true})
	harness(t, g, 500, 200, widget.Dark)
	c := g.c
	c.write([]byte(crlf("an \x1b]66;s=2:w=4;big words\x1b\\ and \x1b]66;s=2;ab\x1b\\\n\nend")))
	m := c.textMap()
	if s := string(m.text); s != "an big words and ab\n\nend" {
		t.Fatalf("text %q", s)
	}
	first := c.scr.FirstLine()
	f := finder{c: c}
	for _, tc := range []struct {
		find string
		a, b int
	}{{"an", 0, 2}, {"big", 3, 11}, {"g w", 3, 11}, {"words", 3, 11}, {"n big", 1, 11}, {"words a", 3, 13}, {"a", 0, 1}, {"b$", 18, 20}, {"ab", 16, 20}} {
		loc := regexp.MustCompile("(?m)" + tc.find).FindStringIndex(string(m.text))
		f.Show(loc[0], loc[1])
		if a, b := (vt.Pos{Line: first, Col: tc.a}), (vt.Pos{Line: first, Col: tc.b}); c.sel.a != a || c.sel.b != b {
			t.Errorf("%q: selected %v to %v, want %v to %v", tc.find, c.sel.a, c.sel.b, a, b)
		}
		f.Mark(regexp.MustCompile(tc.find), [2]int{})
		if n := c.findMark.markAt(vt.Pos{Line: first, Col: tc.a}); n != 1 {
			t.Errorf("%q: not marked", tc.find)
		}
	}
	for off := range m.text {
		if n := c.offsetAt(m, c.posAt(m, off, false)); n < off {
			t.Errorf("offset %d comes back as %d", off, n)
		}
	}
}

// TestSizedCursor checks which cells the cursor covers on sized text.
func TestSizedCursor(t *testing.T) {
	c := newCore(nil, &widget.Base{}, &Options{TextSizing: true}, nil)
	c.write([]byte("\n\n\x1b]66;s=3;ab\x1b\\\x1b[4;5H"))
	first := c.scr.FirstLine()
	for y := range 7 {
		a, b, top, bottom := c.cursorCells(first + int64(y))
		got := [4]any{a, b, top, bottom}
		want := [4]any{0, 0, false, false}
		if y >= 2 && y < 5 {
			want = [4]any{3, 6, y == 2, y == 4}
		}
		if got != want {
			t.Errorf("row %d: %v, want %v", y, got, want)
		}
	}
}

// TestSizedRowEnd checks that the cells left at the end of a row where a
// block did not fit are drawn as blanks and are no text.
func TestSizedRowEnd(t *testing.T) {
	g := newGridW(&Options{TextSizing: true})
	h := harness(t, g, 200, 200, widget.Dark)
	c := g.c
	c.write([]byte(strings.Repeat("x", c.cols-2) + "\x1b]66;s=3;big\x1b\\"))
	h.Frame()
	if s, want := string(c.textMap().text), strings.Repeat("x", c.cols-2)+"big"; s != want {
		t.Errorf("text %q, want %q", s, want)
	}
}

// TestSizedFit checks the width text is laid out with: that of its cells,
// or of its block when that is less.
func TestSizedFit(t *testing.T) {
	g := newGridW(&Options{TextSizing: true})
	harness(t, g, 500, 200, widget.Dark)
	c := g.c
	for _, tc := range []struct {
		s          string
		size, cols float64 // of the block
		want       float64
	}{
		{"hello", 1, 5, 5},
		{"hello", 2, 10, 10},
		{"hello", 2, 20, 10},
		{"hello", 2, 5, 5},
		{"hello", 0.5, 5, 2.5},
		{"hello", 0.2, 0.5, 1}, // smaller than the least size: never made larger
		{"12345678", 1, 1, 2},  // the least size
		{"12345678", 4, 1, 2},
	} {
		_, w := c.shapeSized(tc.s, false, tc.size, tc.cols*c.cw)
		if w /= c.cw; w < tc.want-0.01 || w > tc.want+0.01 {
			t.Errorf("%q at %v in %v cells: %.3f wide, want %v", tc.s, tc.size, tc.cols, w, tc.want)
		}
	}
}

// TestSizedCache checks that ever new blocks don't fill the memory.
func TestSizedCache(t *testing.T) {
	g := newGridW(&Options{TextSizing: true})
	h := harness(t, g, 700, 400, widget.Dark)
	c := g.c
	long := strings.Repeat("long ", 800)
	for i := range 12 {
		var b strings.Builder
		b.WriteString("\x1b[H")
		for j := range 100 {
			fmt.Fprintf(&b, "\x1b]66;w=7;%d-%d %s\x1b\\", i, j, long)
		}
		c.write([]byte(b.String()))
		h.Frame()
		if c.blockBytes > 3*maxSizedCache || len(c.blocks) == 0 {
			t.Fatalf("frame %d: %d blocks, %d bytes", i, len(c.blocks), c.blockBytes)
		}
	}
}
