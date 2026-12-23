package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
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

// contrastIn returns the best contrast against fill of the pixels in the
// box of those painted fill exactly, or 0 if there are none.
func contrastIn(t *testing.T, r *Root, h *testHost, fill gfx.Color) float64 {
	t.Helper()
	fb := h.Framebuffer()
	r.Paint(fb)
	x0, y0, x1, y1 := fb.W, fb.H, 0, 0
	for y := range fb.H {
		for x := range fb.W {
			if fb.Pixel(x, y) == fill {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1)
			}
		}
	}
	best := 0.0
	for y := y0 + 1; y < y1-1; y++ {
		for x := x0 + 1; x < x1-1; x++ {
			best = max(best, colorspace.Contrast(colorspace.FromColor(fb.Pixel(x, y)), colorspace.FromColor(fill)))
		}
	}
	return best
}

// Links read under a selection and a find highlight (#176).
func TestLinkColorFilled(t *testing.T) {
	const word = "MMMMMMMM"
	for _, s := range []Scheme{Light, Dark} {
		base := testTheme(t, s)
		custom := *base
		custom.Selection, custom.Highlight = gfx.RGB(120, 120, 120), gfx.RGB(90, 140, 90)
		for name, th := range map[string]*Theme{"default": base, "dark accent": base.WithAccent(gfx.RGB(20, 40, 110)), "custom": &custom} {
			check := func(what string, r *Root, h *testHost, fill gfx.Color) {
				t.Helper()
				// A little under 4.5: antialiased letters.
				if c := contrastIn(t, r, h, fill); c < linkContrast-0.2 {
					t.Errorf("scheme %v, %s, %s: link on %v has contrast %.2f", s, name, what, fill, c)
				}
			}
			p := NewRichText(Span{Text: word, Size: 40, Link: "x"})
			p.Selectable = true
			r, h := newTestRoot(t, 400, 80, p)
			r.SetTheme(th)
			p.marks = [][2]int{{0, len(word)}}
			check("find highlight", r, h, matchBackground(th))
			p.Select(0, 4)
			check("highlight beside a selection", r, h, matchBackground(th))
			p.marks = nil
			unfocused := Mix(th.Selection, th.Window, 0.4)
			check("selection", r, h, unfocused)
			p.Select(0, len(word))
			check("whole selection", r, h, unfocused)

			e := NewRichEditor(nil)
			e.SetMarkdown("# [" + word + "](https://example.org)")
			e.SetReadOnly(true)
			r, h = newTestRoot(t, 400, 80, e)
			r.SetTheme(th)
			e.Focus()
			e.Select(0, 4)
			check("RichEditor selection", r, h, th.Selection)
		}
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
