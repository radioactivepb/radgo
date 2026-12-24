package widget

import (
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/width"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// hintSrc has a tab, so hints must be counted on top of it.
const hintSrc = "x := add(1, 2)\n\ty := x\nplain line here\n"

// hintsFor are a type hint after x, parameter names before the two
// arguments and a type after y.
func hintsFor() []InlayHint {
	return []InlayHint{
		{Offset: 1, Text: "int", PaddingLeft: true},
		{Offset: 9, Text: "a:", PaddingRight: true, Leading: true, Tooltip: "first"},
		{Offset: 12, Text: "b:", PaddingRight: true, Leading: true},
		{Offset: 17, Text: ": int"},
	}
}

func TestCodeEditorHintGeometry(t *testing.T) {
	c, r, h := newTestCode(t, hintSrc)
	cw := c.cellW()
	before := make([]gfx.Rect, len(hintSrc)+1)
	for i := range before {
		before[i] = c.OffsetRect(i)
	}
	c.Select(0, 0)
	width0 := c.s.content.W
	c.SetInlayHints(hintsFor())
	if c.Text() != hintSrc {
		t.Fatal("the hints are in the text")
	}
	shift := func(off int) float64 { return c.OffsetRect(off).X - before[off].X }
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.01 }
	// Characters after a hint move by its cells, others stay.
	for off, cells := range map[int]float64{0: 0, 1: 4, 8: 4, 9: 7, 10: 7, 12: 10, 13: 10, 15: 0, 16: 0, 17: 5, 22: 5, 23: 0} {
		if got := shift(off); !near(got, cells*cw) {
			t.Errorf("offset %d moved %v cells, want %v", off, got/cw, cells)
		}
	}
	// The caret at a type hint is before it, at a parameter name after.
	caretX := func(off int) float64 { c.Select(off, off); return c.CaretRect().X - before[off].X }
	for off, cells := range map[int]float64{1: 0, 9: 7, 12: 10, 17: 0} {
		if got := caretX(off); !near(got, cells*cw) {
			t.Errorf("caret at %d moved %v cells, want %v", off, got/cw, cells)
		}
	}
	checkRoundTripCarets(t, c)
	// A click anywhere on a hint is the hint's offset.
	wr := c.WindowRect()
	for x := c.OffsetRect(8).X + cw*1.1; x < c.OffsetRect(9).X; x += cw / 3 {
		if got := c.OffsetAt(gfx.Point{X: x - wr.X, Y: before[0].Y - wr.Y + 2}); got != 9 {
			t.Fatalf("x %v: offset %d, want 9", x, got)
		}
		if h, ok := c.hintUnder(gfx.Point{X: x - wr.X, Y: before[0].Y - wr.Y + 2}); !ok || h.tip != "first" {
			t.Fatalf("x %v: no hint", x)
		}
		if _, ok := c.textAt(gfx.Point{X: x - wr.X, Y: before[0].Y - wr.Y + 2}); ok {
			t.Fatal("a hint is not text")
		}
		if got := c.tipAt(gfx.Point{X: x - wr.X, Y: before[0].Y - wr.Y + 2}); got != "first" {
			t.Fatalf("tip %q", got)
		}
	}
	// Selecting "1" covers the character only.
	row := c.row(0)
	if x0, x1 := c.spanX(row, 0, 9, 10); !near(x1-x0, cw) {
		t.Errorf("selection of one character is %v cells", (x1-x0)/cw)
	}
	// Column numbers leave hints out.
	if got := c.column(len("x := add(1, "), c.tabWidth()); got != 12 {
		t.Errorf("column %d", got)
	}
	c.SelectAll()
	if got := c.SelectedText(); got != hintSrc {
		t.Errorf("copy gives %q", got)
	}
	// The scroll range takes a long line's hints.
	c.SetInlayHints([]InlayHint{{Offset: 0, Text: strings.Repeat("w", 200)}})
	if got := c.s.content.W; got < width0+150*cw {
		t.Errorf("content %v wide, was %v", got, width0)
	}
	c.Select(5, 5)
	if x := c.CaretRect().X; x < wr.X || x > wr.X+wr.W || c.Offset().X == 0 {
		t.Errorf("caret at %v, not scrolled into view", x)
	}
	c.SetInlayHints(nil)
	c.ScrollTo(gfx.Point{})
	for i := range before {
		if got := c.OffsetRect(i); got != before[i] {
			t.Fatalf("offset %d: %v, was %v", i, got, before[i])
		}
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	r.Paint(h.Framebuffer())
}

// checkRoundTripCarets puts the caret at every offset in sight and clicks
// where it is drawn.
func checkRoundTripCarets(t testing.TB, c *CodeEditor) {
	t.Helper()
	a, b := c.anchor.Offset(), c.caret.Offset()
	off0 := c.Offset()
	wr := c.WindowRect()
	for ln := 0; ln < c.buf.LineCount(); ln = c.nextLine(ln) {
		for off := c.buf.LineStart(ln); ; off = c.nextGrapheme(off) {
			c.Select(off, off)
			r := c.CaretRect()
			p := gfx.Point{X: r.X - wr.X + 0.25, Y: r.Y - wr.Y + r.H/2}
			if got := c.OffsetAt(p); got != off {
				row := c.row(ln)
				xs := []float64{}
				for o := c.buf.LineStart(ln); o <= c.buf.LineEnd(ln); o++ {
					xs = append(xs, row.caretAt(c.srcToDisp(row, ln, o)))
				}
				t.Fatalf("line %d offset %d: caret at %v is offset %d; %q %q %+v %v", ln, off, p, got, c.lineText(ln), row.lay.Text, row.ins, xs)
			}
			if off >= c.buf.LineEnd(ln) {
				break
			}
		}
	}
	c.anchor.Set(a)
	c.caret.Set(b)
	c.ScrollTo(off0)
}

// Up and down keep the place on screen across lines with hints.
func TestCodeEditorHintVertical(t *testing.T) {
	c, r, _ := newTestCode(t, "abcdefghijklmnop\nabcdefghijklmnop\nabcdefghijklmnop")
	c.SetInlayHints([]InlayHint{{Offset: 17 + 2, Text: "name:", Leading: true}})
	c.Select(12, 12)
	x := c.CaretRect().X
	press(r, window.KeyDown, 0)
	if got := c.caret.Offset(); got != 17+7 || c.CaretRect().X != x {
		t.Fatalf("down to %d x %v, want %d x %v", got, c.CaretRect().X, 17+7, x)
	}
	press(r, window.KeyDown, 0)
	if got := c.caret.Offset(); got != 34+12 {
		t.Fatalf("down again to %d", got)
	}
	// Into the hint itself: at the hint.
	c.Select(4, 4)
	press(r, window.KeyDown, 0)
	if got := c.caret.Offset(); got != 17+2 {
		t.Fatalf("onto the hint: %d", got)
	}
	press(r, window.KeyUp, 0)
	if got := c.caret.Offset(); got != 4 {
		t.Fatalf("back up: %d", got)
	}
}

func TestCodeEditorHintEdits(t *testing.T) {
	c, r, _ := newTestCode(t, hintSrc)
	c.SetInlayHints(hintsFor())
	offs := func() (o []int) {
		for _, h := range c.InlayHints() {
			o = append(o, h.Offset)
		}
		return o
	}
	// Lines above move them all.
	c.Replace(0, 0, "//\n")
	if got := offs(); !slices.Equal(got, []int{4, 12, 15, 20}) {
		t.Fatalf("after an insert above: %v", got)
	}
	c.Undo()
	// Typing at a type hint pushes it, at a parameter name does not.
	c.Select(1, 1)
	typeText(r, "y")
	c.Select(10, 10)
	typeText(r, "3")
	if got := offs(); !slices.Equal(got, []int{2, 10, 14, 19}) {
		t.Fatalf("after typing: %v", got)
	}
	// Deleting around a hint drops it.
	c.Replace(9, 12, "")
	if got := offs(); len(got) != 3 {
		t.Fatalf("after deleting: %v", got)
	}
	// Hints of both kinds at one offset keep their order through typing.
	c.SetText("ab")
	c.SetInlayHints([]InlayHint{{Offset: 1, Text: "P", Leading: true}, {Offset: 1, Text: "T"}})
	c.Select(1, 1)
	typeText(r, "zz")
	got := c.InlayHints()
	if got[0].Text != "T" || got[0].Offset != 3 || got[1].Text != "P" || got[1].Offset != 3 {
		t.Fatalf("after typing before both: %+v", got)
	}
	c.SetText("x")
	if c.InlayHints() != nil {
		t.Fatal("SetText kept the hints")
	}
}

// Whatever a server sends, nothing panics and the text is unharmed.
func TestCodeEditorHintLimits(t *testing.T) {
	long := strings.Repeat("abc ", 3000)
	src := "one\r\n\ttwo é 👍🏽 עברית\r\n" + long + "\n"
	c, r, h := newTestCode(t, src)
	var hints []InlayHint
	for i := -5; i < len(src)+5; i += 1 {
		if i > 100 && i%97 != 0 {
			continue
		}
		hints = append(hints, InlayHint{Offset: i, Text: "h\nint\t\x00" + strings.Repeat("y", i&511), PaddingLeft: i&1 == 0, Leading: i&2 == 0})
	}
	for i := 0; i < 200; i++ {
		hints = append(hints, InlayHint{Offset: 1, Text: "many"})
	}
	hints = append(hints, InlayHint{Offset: 2, Text: ""}, InlayHint{Offset: math.MaxInt, Text: "end"})
	c.SetInlayHints(hints)
	r.Paint(h.Framebuffer())
	if n := len(c.row(0).ins); n != codeLineHints {
		t.Errorf("%d hints on line 0", n)
	}
	for _, x := range c.InlayHints() {
		if x.Offset < 0 || x.Offset > c.buf.Len() || x.Text == "" {
			t.Fatalf("hint %+v", x)
		}
	}
	for _, x := range c.hints {
		if width.String(x.shown) > codeHintTextLimit+1 || strings.ContainsAny(x.shown, "\r\n\t\x00") {
			t.Fatalf("shown %q", x.shown)
		}
	}
	if c.row(2).ins != nil || c.row(2).pieces == nil {
		t.Error("a long line should show no hints")
	}
	rnd := rand.New(rand.NewSource(3))
	for i := 0; i < 200; i++ {
		a := rnd.Intn(c.buf.Len() + 1)
		switch rnd.Intn(5) {
		case 0:
			c.Replace(a, a+rnd.Intn(8), []string{"", "q", "\n", "\r\n", "\r"}[rnd.Intn(5)])
		case 1:
			c.Select(a, rnd.Intn(c.buf.Len()+1))
		case 2:
			press(r, []window.Key{window.KeyUp, window.KeyDown, window.KeyLeft, window.KeyRight}[rnd.Intn(4)], 0)
		case 3:
			press(r, []window.Key{window.KeyBackspace, window.KeyDelete, window.KeyEnter}[rnd.Intn(3)], 0)
		default:
			wr := c.WindowRect()
			click(r, wr.X+rnd.Float64()*wr.W, wr.Y+rnd.Float64()*wr.H)
		}
		if i%20 == 0 {
			r.Frame()
			r.Paint(h.Framebuffer())
			c.OffsetRect(a)
			codeAccessNode(t, r)
		}
	}
}

// Decorations and colours mark the text, not the hints in it.
func TestCodeEditorHintStyles(t *testing.T) {
	c, _, _ := newTestCode(t, "abcdef")
	c.SetInlayHints([]InlayHint{{Offset: 3, Text: "HH"}})
	red := gfx.RGB(200, 0, 0)
	c.SetDecorations("d", []CodeDecoration{{Start: 1, End: 5, Style: TextStyle{Wavy: red, Background: red}}})
	r := c.row(0)
	if r.lay.Text != "abcHHdef" {
		t.Fatalf("display %q", r.lay.Text)
	}
	want := []wavyMark{{1, 3, red}, {5, 7, red}}
	if !slices.Equal(r.marks, want) {
		t.Fatalf("marks %v, want %v", r.marks, want)
	}
}

// Composing text goes between the hints of its place.
func TestCodeEditorHintCompose(t *testing.T) {
	c, r, _ := newTestCode(t, "ab")
	c.SetInlayHints([]InlayHint{{Offset: 1, Text: "T"}, {Offset: 1, Text: "P", Leading: true}})
	c.Select(1, 1)
	c.IME(window.IMEEvent{Preedit: "kk", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	if got := c.row(0).lay.Text; got != "akkTPb" {
		t.Fatalf("composing: %q", got)
	}
	c.IME(window.IMEEvent{CursorBegin: -1, CursorEnd: -1})
	// After a Leading hint alone, as the caret is.
	c.SetInlayHints([]InlayHint{{Offset: 1, Text: "P", Leading: true}})
	c.IME(window.IMEEvent{Preedit: "kk", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	if got := c.row(0).lay.Text; got != "aPkkb" {
		t.Fatalf("composing after a parameter name: %q", got)
	}
}

// A hint that goes with deleted text does not mix up those of the lines
// after it, which are not laid out again.
func TestCodeEditorHintDeleted(t *testing.T) {
	c, r, h := newTestCode(t, "aaaa bbbb\ncccc dddd\neeee ffff\n")
	c.SetInlayHints([]InlayHint{{Offset: 2, Text: "one", Tooltip: "1"}, {Offset: 12, Text: "two", Tooltip: "2"}, {Offset: 22, Text: "three", Tooltip: "3"}})
	frame := func() {
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		r.Paint(h.Framebuffer())
	}
	frame()
	c.Replace(1, 4, "")
	frame()
	if got := len(c.InlayHints()); got != 2 {
		t.Fatalf("%d hints left, want 2", got)
	}
	for ln, want := range map[int]string{1: "2", 2: "3"} {
		rc, wr := c.OffsetRect(c.buf.LineStart(ln)+2), c.WindowRect()
		p := gfx.Point{X: rc.X - wr.X - c.cellW()*1.5, Y: rc.Y - wr.Y + 3}
		if got := c.tipAt(p); got != want {
			t.Errorf("line %d: tip %q, want %q", ln, got, want)
		}
	}
	// Two hints brought together by a deletion that takes one between
	// them are in the order of codeHintOrder.
	c.SetText("abcdefgh")
	c.SetInlayHints([]InlayHint{{Offset: 2, Text: "n:", Leading: true}, {Offset: 4, Text: "gone"}, {Offset: 6, Text: "T"}})
	c.Replace(2, 6, "")
	if got := c.InlayHints(); len(got) != 2 || got[0].Text != "T" || got[1].Text != "n:" {
		t.Errorf("hints %+v", got)
	}
}
