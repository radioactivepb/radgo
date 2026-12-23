package widget

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

func TestLinkColor(t *testing.T) {
	accents := []gfx.Color{
		gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255), gfx.RGB(20, 40, 110), gfx.RGB(90, 30, 120),
		gfx.RGB(255, 235, 60), gfx.RGB(76, 146, 245), gfx.RGB(38, 112, 222), gfx.RGB(128, 128, 128),
	}
	contrast := func(a, b gfx.Color) float64 {
		return colorspace.Contrast(colorspace.FromColor(a), colorspace.FromColor(b))
	}
	for _, s := range []Scheme{Light, Dark} {
		base, err := NewTheme(s)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range accents {
			th := base.WithAccent(a)
			for _, bg := range []gfx.Color{th.Field, th.Window, th.Surface, codeTint(th), th.pageColor()} {
				got := th.linkColor(bg)
				if c := contrast(got, bg); c < linkContrast {
					t.Errorf("scheme %v accent %v on %v: link %v has contrast %.2f", s, a, bg, got, c)
				}
				if contrast(a, bg) >= linkContrast && got != a {
					t.Errorf("scheme %v on %v: accent %v reads and was changed to %v", s, bg, a, got)
				}
			}
		}
	}
}

// A link keeps the hue of the accent.
func TestLinkColorHue(t *testing.T) {
	th, err := NewTheme(Dark)
	if err != nil {
		t.Fatal(err)
	}
	a := gfx.RGB(90, 30, 120)
	got := th.WithAccent(a).linkColor(th.Field)
	want, have := colorspace.FromColor(a).OKLCH(), colorspace.FromColor(got).OKLCH()
	if d := want.H - have.H; d > 3 || d < -3 {
		t.Errorf("hue %.1f became %.1f (%v)", want.H, have.H, got)
	}
}

// Table cells are filled darker than the window; their links read there.
func TestLinkColorTable(t *testing.T) {
	const l = "[a](https://example.org)"
	v := NewMarkdownView("| " + l + " |\n|---|\n| " + l + " |\n| " + l + " |\n")
	r, _ := newTestRoot(t, 300, 200, v)
	th := r.Theme().WithScheme(Light)
	r.SetTheme(th)
	n := 0
	var walk func(w Widget)
	walk = func(w Widget) {
		if c, ok := w.(*docCell); ok {
			p := c.Children()[0].(*RichText)
			for _, sp := range p.layoutFor(200).Spans {
				r := sp.Style
				if r.Data == nil {
					continue
				}
				n++
				got := colorspace.Contrast(colorspace.FromColor(r.Color), colorspace.FromColor(c.fill(th)))
				if got < linkContrast {
					t.Errorf("cell filled %v: link %v has contrast %.2f", c.fill(th), r.Color, got)
				}
			}
		}
		for _, k := range w.WidgetBase().Children() {
			walk(k)
		}
	}
	walk(v)
	if n != 3 {
		t.Fatalf("found %d links in cells, want 3", n)
	}
}

// sameIn reports the pixels in the boxes of bytes [a, b) of l that
// differ between got and want: any of the old colour left there counts,
// and so does a glyph that was erased.
func sameIn(t *testing.T, what string, got, want *gfx.Surface, l *text.RichLayout, a, b int) {
	t.Helper()
	boxes := appendTextRects(nil, l, a, b, nil)
	if len(boxes) == 0 {
		t.Fatalf("%s: no boxes", what)
	}
	n, worst := 0, 0
	for _, r := range boxes {
		// The pixels that are inside for the most part, as clips round.
		for y := max(0, int(math.Round(r.Y))); y < min(got.H, int(math.Round(r.Y+r.H))); y++ {
			for x := max(0, int(math.Round(r.X))); x < min(got.W, int(math.Round(r.X+r.W))); x++ {
				g, w := got.Pixel(x, y), want.Pixel(x, y)
				d := max(int(g.R)-int(w.R), int(w.R)-int(g.R), int(g.G)-int(w.G), int(w.G)-int(g.G), int(g.B)-int(w.B), int(w.B)-int(g.B))
				if d > 8 { // edge pixels are partly fill, partly page
					n++
					worst = max(worst, d)
				}
			}
		}
	}
	if n > 0 {
		t.Errorf("%s: %d pixels differ from the link drawn in its final colour, by up to %d", what, n, worst)
	}
}

// filledCase is a RichText with find highlights and a selection.
type filledCase struct {
	spans       []Span
	lineSpacing float64
	width       int
	marks       [][2]int
	sel         [2]int
}

// paint draws the case, with the links in col if it is set.
func (c filledCase) paint(t *testing.T, th *Theme, col gfx.Color) (*gfx.Surface, *text.RichLayout) {
	t.Helper()
	spans := slices.Clone(c.spans)
	for i := range spans {
		if spans[i].Link != nil {
			spans[i].Color = col
		}
	}
	p := NewRichText(spans...)
	p.Selectable, p.LineSpacing = true, c.lineSpacing
	r, h := newTestRoot(t, cmp.Or(c.width, 400), 200, p)
	r.SetTheme(th)
	p.marks = c.marks
	p.Select(c.sel[0], c.sel[1])
	fb := h.Framebuffer()
	r.Paint(fb)
	return fb, p.layoutFor(p.rect.W)
}

// check compares bytes [a, b), where the links are on bg, with the same
// drawn with the links in the colour for bg from the start.
func (c filledCase) check(t *testing.T, what string, th *Theme, a, b int, bg gfx.Color) {
	t.Helper()
	got, l := c.paint(t, th, gfx.Color{})
	// The colour of the page stays where it reads.
	col := th.linkColor(th.pageColor())
	if colorspace.Contrast(colorspace.FromColor(col), colorspace.FromColor(bg)) < linkContrast {
		col = th.linkColor(bg)
	}
	want, _ := c.paint(t, th, col)
	sameIn(t, what, got, want, l, a, b)
}

// Links read under a selection and a find highlight (#176), with nothing
// of the old colour or of the other glyphs lost.
func TestLinkColorFilled(t *testing.T) {
	const word, he = "MMMM guide", "שלום עולם קישור"
	link := func(s string, size float64) []Span { return []Span{{Text: s, Size: size, Link: "x"}} }
	all := func(s string) [][2]int { return [][2]int{{0, len(s)}} }
	for _, s := range []Scheme{Light, Dark} {
		base := testTheme(t, s)
		trans := *base
		trans.Highlight, trans.Selection = gfx.RGBA(90, 140, 90, 160), gfx.RGBA(120, 120, 120, 160)
		thin := *base
		thin.Selection = gfx.RGBA(60, 120, 220, 50)
		for name, th := range map[string]*Theme{"default": base, "dark accent": base.WithAccent(gfx.RGB(20, 40, 110)), "translucent": &trans, "thin selection": &thin} {
			pg, hl := th.pageColor(), matchBackground(th)
			// An unfocused selection.
			sel := Mix(th.Selection, th.Window, 0.4)
			for _, size := range []float64{14, 40} {
				what := fmt.Sprintf("scheme %v, %s, size %v: ", s, name, size)
				for _, txt := range []string{word, he, "abc " + he + " def"} {
					c := filledCase{spans: link(txt, size), width: 500, marks: all(txt)}
					c.check(t, what+"find highlight on "+txt, th, 0, len(txt), over(hl, pg))
					c.marks, c.sel = nil, [2]int{0, len(txt)}
					c.check(t, what+"selection on "+txt, th, 0, len(txt), over(sel, pg))
					c.marks = all(txt)
					c.check(t, what+"selection over find highlight on "+txt, th, 0, len(txt), over(sel, over(hl, pg)))
				}
				// One link, in part under each.
				c := filledCase{spans: link(word, size), marks: [][2]int{{0, 7}}, sel: [2]int{3, len(word)}}
				c.check(t, what+"highlight beside a selection", th, 0, 3, over(hl, pg))
				c.check(t, what+"highlight under a selection", th, 3, 7, over(sel, over(hl, pg)))
				c.check(t, what+"selection beside a highlight", th, 7, len(word), over(sel, pg))
			}
		}
	}
}

// Lines closer than their font keep each other's descenders and accents.
func TestLinkColorFilledTight(t *testing.T) {
	spans := []Span{{Text: "gypsy jugglers ", Size: 30}, {Text: "gypsy jugglers ÅÉ guide", Size: 30, Link: "x"}}
	n := len(spans[0].Text) + len(spans[1].Text)
	for _, s := range []Scheme{Light, Dark} {
		th := testTheme(t, s)
		for _, ls := range []float64{0.7, 0.85} {
			c := filledCase{spans: spans, lineSpacing: ls, width: 230, marks: [][2]int{{0, n}}}
			c.check(t, fmt.Sprintf("scheme %v, line spacing %v", s, ls), th, 0, n, matchBackground(th))
		}
	}
}

// Right-to-left clusters join into one box a line, as left-to-right do.
func TestTextRectsJoin(t *testing.T) {
	for _, s := range []string{"MMMM guide", "שלום עולם קישור"} {
		p := NewRichText(Link(s, "x"))
		r, h := newTestRoot(t, 400, 80, p)
		r.Paint(h.Framebuffer())
		l := p.layoutFor(p.rect.W)
		if got := appendTextRects(nil, l, 0, len(s), nil); len(got) != 1 {
			t.Errorf("%q: %d boxes, want 1", s, len(got))
		}
	}
}

// glyphCounter counts the glyphs drawn.
type glyphCounter struct {
	*gfx.Surface
	n int
}

func (c *glyphCounter) DrawMask(m *gfx.Mask, x, y int, p gfx.Paint) {
	c.n++
	c.Surface.DrawMask(m, x, y, p)
}

// The cost of recolouring does not grow with the number of links: the
// text is drawn at most once for each colour of its background, not once
// for each link.
func TestLinkColorFilledCost(t *testing.T) {
	var spans []Span
	var marks [][2]int
	n := 0
	for range 200 {
		spans = append(spans, Link("link", "x"), Plain(" "))
		marks = append(marks, [2]int{n, n + 2})
		n += 5
	}
	p := NewRichText(spans...)
	p.Selectable = true
	r, h := newTestRoot(t, 400, 400, p)
	r.Paint(h.Framebuffer())
	count := func() int {
		c := &glyphCounter{Surface: h.Framebuffer()}
		p.Paint(&Painter{Canvas: c, Text: &text.Renderer{}, Theme: r.Theme(), Scale: 1})
		return c.n
	}
	plain := count()
	p.marks = marks
	p.Select(0, n)
	if got := count(); plain == 0 || got > 4*plain {
		t.Errorf("%d glyphs drawn for %d", got, plain)
	}
}

// A RichEditor's links are recoloured under its selection.
func TestLinkColorFilledEditor(t *testing.T) {
	const word = "MMMMMMMM"
	th := *testTheme(t, Light)
	th.Selection = gfx.RGB(120, 120, 120)
	e := NewRichEditor(nil)
	e.SetMarkdown("# [" + word + "](https://example.org)")
	e.SetReadOnly(true)
	r, h := newTestRoot(t, 400, 80, e)
	r.SetTheme(&th)
	e.Focus()
	e.Select(0, len(word))
	fb := h.Framebuffer()
	r.Paint(fb)
	old := th.linkColor(th.Field)
	x0, y0, x1, y1 := fb.W, fb.H, 0, 0
	for y := range fb.H {
		for x := range fb.W {
			if fb.Pixel(x, y) == th.Selection {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1)
			}
		}
	}
	left, ink := 0, 0
	for y := y0 + 1; y < y1-1; y++ {
		for x := x0 + 1; x < x1-1; x++ {
			switch c := fb.Pixel(x, y); c {
			case old:
				left++
			case th.linkColor(th.Selection):
				ink++
			}
		}
	}
	if left > 0 || ink == 0 {
		t.Errorf("on the selection: %d pixels of the old colour, %d of the new", left, ink)
	}
}

// A colour the app gave a link stays under a selection.
func TestLinkColorFilledOwn(t *testing.T) {
	red := gfx.RGB(200, 0, 0)
	p := NewRichText(Span{Text: "MMMM", Size: 40, Link: "x", Color: red})
	r, h := newTestRoot(t, 400, 80, p)
	p.Select(0, 4)
	fb := h.Framebuffer()
	r.Paint(fb)
	for y := range fb.H {
		for x := range fb.W {
			if fb.Pixel(x, y) == red {
				return
			}
		}
	}
	t.Error("the link lost its colour")
}
