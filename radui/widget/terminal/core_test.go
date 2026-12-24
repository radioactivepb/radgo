package terminal

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// gridW is a bare widget over a core, for testing the shared part.
type gridW struct {
	widget.Base
	c *core
}

func newGridW(opt *Options) *gridW {
	g := &gridW{}
	g.c = newCore(g, &g.Base, opt, nil)
	return g
}

func (g *gridW) Measure(c widget.Constraints) widget.Size { return g.c.measure(c) }
func (g *gridW) Arrange()                                 { g.c.arrange() }
func (g *gridW) Paint(p *widget.Painter)                  { g.c.paint(p) }
func (g *gridW) Event(e widget.Event) bool {
	if pe, ok := e.(*widget.PointerEvent); ok {
		return g.c.pointer(pe)
	}
	return false
}
func (g *gridW) Attached()             { g.c.attached() }
func (g *gridW) Cursor() window.Cursor { return g.c.cursor() }

// harness shows g in a window of w by h logical pixels.
func harness(t testing.TB, g *gridW, w, h int, s widget.Scheme) *widgettest.Harness {
	th, err := widgettest.Theme(s)
	if err != nil {
		t.Fatal(err)
	}
	hs := widgettest.New(t, g, &widgettest.Options{Width: w, Height: h, Theme: th})
	hs.Frame()
	return hs
}

// crlf converts line feeds for a screen fed directly.
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// TestGridGolden draws colours, attributes, underline styles, wide
// characters and a block cursor, in both schemes.
func TestGridGolden(t *testing.T) {
	src := "plain \x1b[1mbold\x1b[0m \x1b[2mfaint\x1b[0m \x1b[3mitalic\x1b[0m \x1b[7mreverse\x1b[0m \x1b[9mstrike\x1b[0m \x1b[53mover\x1b[0m\n" +
		"\x1b[4munder\x1b[0m \x1b[4:2mdouble\x1b[0m \x1b[4:3mcurly\x1b[0m \x1b[4:4mdotted\x1b[0m \x1b[4:5mdashed\x1b[0m \x1b[4;58;5;196mred-ul\x1b[0m\n"
	for i := range 16 {
		src += fmt.Sprintf("\x1b[48;5;%dm  ", i)
	}
	src += "\x1b[0m\n"
	for i := range 8 {
		src += fmt.Sprintf("\x1b[%dmC%d\x1b[1mB\x1b[0m ", 30+i, i)
	}
	src += "\n\x1b[38;2;255;128;0mtruecolor\x1b[0m \x1b[48;2;0;64;128m bg \x1b[0m 日本語 e\u0301 \x1b[8mhidden\x1b[0m|\n$ "
	for _, s := range []widget.Scheme{widget.Light, widget.Dark} {
		g := newGridW(nil)
		g.c.showCursor = true
		h := harness(t, g, 640, 200, s)
		g.Focus()
		g.c.write([]byte(crlf(src)))
		h.Frame()
		name := "light"
		if s == widget.Dark {
			name = "dark"
		}
		h.Golden("testdata/grid-"+name+".png", widgettest.Tolerance{Channel: 8, Pixels: 40})
	}
}

// TestGridMetrics checks the grid fits the widget and the cells are
// whole device pixels at a fractional scale.
func TestGridMetrics(t *testing.T) {
	g := newGridW(nil)
	th, _ := widgettest.Theme(widget.Light)
	widgettest.New(t, g, &widgettest.Options{Width: 500, Height: 300, Scale: 1.25, Theme: th}).Frame()
	c := g.c
	for _, v := range []float64{c.cw * 1.25, c.ch * 1.25} {
		if v != float64(int(v)) {
			t.Fatalf("cell %vx%v is not whole device pixels at 1.25", c.cw, c.ch)
		}
	}
	if want := int((500 - 2*pad) / c.cw); c.cols != want {
		t.Fatalf("cols %d, want %d", c.cols, want)
	}
	if cols, rows := c.scr.Size(); cols != c.cols || rows != c.rows {
		t.Fatalf("screen %dx%d, grid %dx%d", cols, rows, c.cols, c.rows)
	}
}

// TestGridMetricsUIScale checks that cells are whole device pixels at
// the scale the Root paints at, its UI scale included, and that the
// pixel sizes given to programs are device pixels (hunt C-3).
func TestGridMetricsUIScale(t *testing.T) {
	th, _ := widgettest.Theme(widget.Light)
	for _, host := range []float64{1, 1.25, 2} {
		for _, zoom := range []float64{0.9, 1.1, 1.25} {
			v := NewView(nil)
			h := widgettest.New(t, v, &widgettest.Options{Width: 500, Height: 300, Scale: host, Theme: th})
			h.Root().SetUIScale(zoom)
			h.Frame()
			c, s := v.c, host*zoom
			if math.Abs(c.mScale-s) > 1e-9 {
				t.Fatalf("host %v, zoom %v: metrics at scale %v, want %v", host, zoom, c.mScale, s)
			}
			for _, d := range []float64{c.cw * s, c.ch * s, c.ascent * s} {
				if math.Abs(d-math.Round(d)) > 1e-9 {
					t.Errorf("host %v, zoom %v: cell %vx%v (ascent %v) is not whole device pixels", host, zoom, c.cw, c.ch, c.ascent)
					break
				}
			}
			ws := v.winsize()
			cw, ch := int(math.Round(c.cw*s)), int(math.Round(c.ch*s))
			if int(ws.Xpixel) != c.cols*cw || int(ws.Ypixel) != c.rows*ch {
				t.Errorf("host %v, zoom %v: winsize %dx%d pixels, want %dx%d", host, zoom, ws.Xpixel, ws.Ypixel, c.cols*cw, c.rows*ch)
			}
			v.Close()
		}
	}
}

// TestGridFollowAndScroll checks following new output, stopping when
// scrolled back, staying on the same text while output arrives and the
// history is trimmed, and following again at the end.
func TestGridFollowAndScroll(t *testing.T) {
	g := newGridW(&Options{Scrollback: 50})
	h := harness(t, g, 400, 200, widget.Light)
	var follows []bool
	g.c.onFollow = func(on bool) { follows = append(follows, on) }
	c := g.c
	for i := range 40 {
		c.write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	h.Frame()
	if !c.follow {
		t.Fatal("not following")
	}
	last := c.scr.AbsLine(c.firstShown() + int64(c.rows) - 2)
	if got := lineText(c, last); got != "line 39" {
		t.Fatalf("second last row %q", got)
	}
	// Scroll back 5 lines.
	before := c.firstShown()
	c.scrollLines(-5)
	if got := c.firstShown(); got != before-5 {
		t.Fatalf("scrolled back 5 lines from %d to %d", before, got)
	}
	if c.follow || len(follows) != 1 || follows[0] {
		t.Fatalf("follow %v, events %v", c.follow, follows)
	}
	top := lineText(c, c.scr.AbsLine(c.firstShown()))
	// More output, past the scrollback, while scrolled back: the view
	// shows the same text until that text is gone.
	for i := 40; i < 45; i++ {
		c.write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	if got := lineText(c, c.scr.AbsLine(c.firstShown())); got != top || c.follow {
		t.Fatalf("top moved from %q to %q (follow %v)", top, got, c.follow)
	}
	for i := 45; i < 200; i++ {
		c.write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	if c.firstShown() < c.scr.FirstLine() {
		t.Fatal("top before the oldest line")
	}
	// Back to the end: following again.
	c.bar.SetOffset(c.bar.Max())
	if !c.follow || follows[len(follows)-1] != true {
		t.Fatalf("follow %v, events %v", c.follow, follows)
	}
	h.Frame()
}

func lineText(c *core, l []vt.Cell) string {
	var b strings.Builder
	for _, cell := range l {
		if cell.Width > 0 {
			b.WriteString(c.scr.CellText(cell))
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// TestGridSelection selects with the mouse: a drag, a double-click word,
// a triple-click line across a soft wrap, Alt for a block, and keeps the
// selection on its text as history grows, dropping it once trimmed.
func TestGridSelection(t *testing.T) {
	g := newGridW(&Options{Scrollback: 20})
	h := harness(t, g, 400, 200, widget.Light)
	c := g.c
	c.write([]byte(crlf("hello world foo\nsecond line\n")))
	h.Frame()
	px := func(col, row int) (float64, float64) {
		r := c.cellRect(c.firstShown()+int64(row), col)
		return r.X + 1, r.Y + r.H/2
	}
	// Drag from the start of "world" to the end of "second".
	x0, y0 := px(6, 0)
	x1, y1 := px(6, 1)
	h.Drag(x0-1, y0, x1-1, y1, 4)
	if got := c.selectedText(); got != "world foo\nsecond" {
		t.Fatalf("drag selected %q", got)
	}
	// Double-click a word.
	x, y := px(13, 0)
	h.DoubleClick(x, y)
	if got := c.selectedText(); got != "foo" {
		t.Fatalf("double-click selected %q", got)
	}
	// Triple-click a line that wraps.
	c.write([]byte(strings.Repeat("ab", c.cols) + "\r\n"))
	h.Frame()
	_, y = px(0, 2)
	h.Click(x, y)
	for range 2 {
		h.MouseDown(window.ButtonLeft, x, y)
		h.MouseUp(window.ButtonLeft, x, y)
	}
	if got := c.selectedText(); got != strings.Repeat("ab", c.cols) {
		t.Fatalf("triple-click selected %q", got)
	}
	// Alt+drag: a block.
	x0, y0 = px(0, 0)
	x1, y1 = px(5, 1)
	h.Send(window.KeyEvent{Key: window.KeyLeftAlt, Pressed: true, Mods: window.ModAlt})
	h.Drag(x0-1, y0, x1-1, y1, 3)
	h.Send(window.KeyEvent{Key: window.KeyLeftAlt, Pressed: false})
	if got := c.selectedText(); got != "hello\nsecon" {
		t.Fatalf("block selected %q", got)
	}
	// From past the end of a full line to the start of the next: just
	// the line break.
	c.write([]byte(strings.Repeat("Z", c.cols) + "\r\nnext\r\n"))
	full := c.scr.LastLine() - int64(c.rows) + 1
	for c.scr.AbsLine(full)[0].Rune != 'Z' {
		full++
	}
	c.sel = selection{on: true, a: vt.Pos{Line: full, Col: c.cols}, b: vt.Pos{Line: full + 1}}
	if got := c.selectedText(); got != "" && got != "\n" {
		t.Fatalf("edge-to-start selection copied %q", got)
	}
	// History grows: the selection stays on its text.
	c.selectAll()
	c.sel = selection{on: true, a: vt.Pos{Line: c.firstShown(), Col: 0}, b: vt.Pos{Line: c.firstShown(), Col: 5}}
	want := c.selectedText()
	for i := range 10 {
		c.write([]byte(fmt.Sprintf("more %d\r\n", i)))
	}
	if got := c.selectedText(); got != want {
		t.Fatalf("after output: %q, want %q", got, want)
	}
	for i := range 40 {
		c.write([]byte(fmt.Sprintf("more %d\r\n", i)))
	}
	if !c.sel.empty() {
		t.Fatalf("selection of trimmed text kept: %q", c.selectedText())
	}
}

// TestGridFeedBudget checks that queued output is written over several
// frames, at most feedBudget bytes each, and done runs once per chunk.
func TestGridFeedBudget(t *testing.T) {
	g := newGridW(nil)
	h := harness(t, g, 400, 200, widget.Light)
	c := g.c
	big := []byte(strings.Repeat("x", 3*feedBudget))
	done := 0
	c.enqueue(big, func() { done++ })
	if done != 0 {
		t.Fatal("fed at once")
	}
	frames := 0
	for done == 0 && frames < 5000 {
		h.Frame()
		frames++
	}
	if done != 1 || frames < 3 {
		t.Fatalf("done %d after %d frames", done, frames)
	}
}

// TestGridLinks checks OSC 8 links: Primary+hover underlines and shows a
// hand, Primary+click calls OnLink, a plain click selects.
func TestGridLinks(t *testing.T) {
	var opened []string
	g := newGridW(&Options{OnLink: func(u string) { opened = append(opened, u) }})
	h := harness(t, g, 400, 200, widget.Light)
	c := g.c
	c.write([]byte("see \x1b]8;;https://example.com/\x1b\\the link\x1b]8;;\x1b\\ here"))
	h.Frame()
	r := c.cellRect(c.firstShown(), 6)
	x, y := r.X+2, r.Y+r.H/2
	h.Move(x, y)
	if c.hoverLink != 0 || h.Cursor() != window.CursorText {
		t.Fatal("link hovered without Primary")
	}
	h.Send(window.KeyEvent{Key: window.KeyLeftCtrl, Pressed: true, Mods: window.ModPrimary})
	h.Send(window.PointerEvent{Kind: window.PointerMove, X: x + 1, Y: y, Mods: window.ModPrimary})
	h.Frame()
	if c.hoverLink == 0 || h.Cursor() != window.CursorPointer {
		t.Fatalf("hover %d cursor %v", c.hoverLink, h.Cursor())
	}
	h.Send(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x + 1, Y: y, Mods: window.ModPrimary})
	h.Send(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x + 1, Y: y, Mods: window.ModPrimary})
	if len(opened) != 1 || opened[0] != "https://example.com/" {
		t.Fatalf("opened %q", opened)
	}
}

// BenchmarkGridPaint measures a full repaint of a 200x60 grid of
// coloured text.
func BenchmarkGridPaint(b *testing.B) {
	g := newGridW(&Options{FontSize: 13})
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(b, g, &widgettest.Options{Width: 1, Height: 1, Theme: th})
	h.Frame()
	g.c.metrics()
	w := int(200*g.c.cw + 2*pad + 1)
	ht := int(60*g.c.ch + 2*pad + 1)
	h.Resize(w, ht)
	h.Frame()
	if g.c.cols != 200 || g.c.rows != 60 {
		b.Fatalf("grid %dx%d", g.c.cols, g.c.rows)
	}
	var sb strings.Builder
	for y := range 60 {
		for x := range 20 {
			fmt.Fprintf(&sb, "\x1b[%dmword%05d ", 31+(x+y)%7, x*y)
		}
		if y < 59 {
			sb.WriteString("\r\n")
		}
	}
	g.c.write([]byte(sb.String()))
	h.Frame()
	b.ResetTimer()
	for b.Loop() {
		g.Invalidate()
		h.Frame()
	}
}

// A wheel glide while output runs and the history is full: each new
// line drops the oldest, the bar's offset moves up a line to stay on
// its text, and the glide's target moves with it. The view comes to
// rest on the text the wheel aimed at, whatever the rate of the output.
func TestGridGlideWithFullHistory(t *testing.T) {
	const frame = 16 * time.Millisecond
	want := ""
	for _, every := range []int{0, 1, 2, 5} { // 0: no output, for what the glide aims at
		g := newGridW(&Options{Scrollback: 200})
		h := harness(t, g, 400, 200, widget.Light)
		c := g.c
		for i := range 400 {
			c.write([]byte(fmt.Sprintf("line %d\r\n", i)))
		}
		h.Frame()
		c.bar.ScrollBy(-6*c.ch, true)
		for i := range 60 {
			h.Advance(frame) // the first step leaves the end: no longer following
			if every > 0 && i%every == 0 {
				c.write([]byte(fmt.Sprintf("more %d\r\n", i)))
			}
		}
		h.Advance(time.Second) // the output has stopped: the glide ends
		got := lineText(c, c.scr.AbsLine(c.firstShown()))
		if every == 0 {
			if want = got; !strings.HasPrefix(want, "line 38") || c.follow {
				t.Fatalf("the glide alone ends at %q (follow %v)", want, c.follow)
			}
			continue
		}
		if got != want || c.follow {
			t.Errorf("a line every %d frames: top is %q, want %q (follow %v)", every, got, want, c.follow)
		}
		// Wheeling down as far as the end still heads for the end, not
		// for the line that was last then: it stays close behind the
		// output and follows again when that pauses.
		c.bar.ScrollBy(100*c.ch, true)
		for i := range 60 {
			h.Advance(frame)
			if i%every == 0 {
				c.write([]byte(fmt.Sprintf("last %d\r\n", i)))
			}
		}
		if behind := c.bar.Max() - c.bar.Offset(); behind > 5*c.ch {
			t.Errorf("a line every %d frames: %v behind the end, a line is %v", every, behind, c.ch)
		}
		h.Advance(time.Second)
		if !c.follow {
			t.Errorf("a line every %d frames: not following after a glide to the end (offset %v of %v)", every, c.bar.Offset(), c.bar.Max())
		}
	}
}

// TestGridSelectWrappedWord checks a double click on a word that wrapped,
// and a word-wise drag from and onto it (#382).
func TestGridSelectWrappedWord(t *testing.T) {
	g := newGridW(&Options{Scrollback: 20})
	h := harness(t, g, 400, 200, widget.Light)
	c := g.c
	// The word starts 3 cells before the end of the first row, leaves the
	// last cell of the second blank for a wide character, and ends on the
	// third.
	word := strings.Repeat("a", c.cols+2) + "界bc"
	c.write([]byte(strings.Repeat("x", c.cols-4) + " " + word + " end\r\n"))
	h.Frame()
	px := func(col, row int) (float64, float64) {
		r := c.cellRect(c.firstShown()+int64(row), col)
		return r.X + 2, r.Y + r.H/2
	}
	for _, at := range [][2]int{{c.cols - 2, 0}, {4, 1}, {c.cols - 1, 1}, {2, 2}} {
		c.clearSel()
		h.Advance(time.Second) // not a third click
		h.DoubleClick(px(at[0], at[1]))
		if got := c.selectedText(); got != word {
			t.Fatalf("double-click at %v selected %q", at, got)
		}
	}
	// Drag by words from its last row: over the blank inside it the word
	// stays whole, and past it the next word is added.
	for _, d := range []struct {
		col, row int
		want     string
	}{
		{c.cols - 1, 1, word},
		{c.cols - 2, 0, word},
		{6, 2, word + " end"},
		{0, 0, strings.Repeat("x", c.cols-4) + " " + word},
	} {
		h.Advance(time.Second)
		x, y := px(2, 2)
		h.Click(x, y)
		h.MouseDown(window.ButtonLeft, x, y)
		x, y = px(d.col, d.row)
		h.Move(x, y)
		h.MouseUp(window.ButtonLeft, x, y)
		if got := c.selectedText(); got != d.want {
			t.Fatalf("drag to %d,%d selected %q, want %q", d.col, d.row, got, d.want)
		}
	}
}
