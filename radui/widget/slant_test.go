package widget

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
)

// syntheticItalic returns a font with no italic as a Catalog gives it for
// italic text.
func syntheticItalic(t *testing.T) []*text.Font {
	t.Helper()
	home := t.TempDir()
	if err := testfont.Install(home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_DATA_HOME", "")
	fonts, err := text.ScanFonts().Family("Inter Gap Test", 400, true)
	if err != nil {
		t.Fatal(err)
	}
	if fonts[0].SyntheticSlant() == 0 {
		t.Fatal("not a synthetic italic")
	}
	return fonts
}

// #267: a slanted letter reaches past its advance, so past a label or
// paragraph measured by it: repainting repaints what it painted there.
func TestDamageSyntheticItalic(t *testing.T) {
	fonts := syntheticItalic(t)
	label := NewLabel("fill")
	label.Style, label.FontSize = Italic, 40
	rich := NewRichText(Span{Text: "fill", Style: Italic, Size: 40})
	for _, c := range []struct {
		name string
		w    Widget
		set  func(string)
	}{
		{"Label", label, label.SetText},
		{"RichText", rich, func(s string) { rich.SetSpans(Span{Text: s, Style: Italic, Size: 40}) }},
	} {
		h := newAgedHost(200, 90, 1)
		r := NewRoot(h, testTheme(t, Light).WithFonts(Italic, fonts))
		r.SetContent(Row(c.w).WithPadding(Pad(10)))
		frame := func() {
			t.Helper()
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		frame()
		for _, s := range []string{"dill", ".", "bulk (d)", ""} {
			c.set(s)
			frame()
			want := gfx.NewSurface(h.shown.W, h.shown.H)
			r.Paint(want)
			if n, first := diffPixels(want, h.shown); n > 0 {
				t.Errorf("%s %q: %d stale pixels, first %s", c.name, s, n, first)
			}
		}
	}
}

// A text field does not cut the lean of its last letter.
func TestTextFieldSyntheticItalic(t *testing.T) {
	fonts := syntheticItalic(t)
	h := newAgedHost(400, 120, 1)
	r := NewRoot(h, testTheme(t, Light).WithFonts(Regular, fonts).WithTokens(Tokens{FontSize: 40}))
	f := NewTextField("")
	f.SetText(strings.Repeat("/", 40))
	r.SetContent(Column(f).WithPadding(Pad(10)))
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	r.SetFocus(f)
	f.Select(len(f.Text()), len(f.Text())) // scrolled to the end
	frame()
	in := f.inner()
	o := f.WindowRect()
	// The columns past the pixel beside the text's box, which holds the
	// background but for letters that lean out of the box.
	x0 := int(math.Ceil(o.X+in.X+in.W)) + 2
	y0, y1 := int(o.Y)+6, int(o.Y+f.boxH())-6
	ink := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x0+3; x++ {
			if h.shown.Pix[y*h.shown.Stride+4*x+1] < 160 {
				ink++
			}
		}
	}
	if ink == 0 {
		t.Errorf("the last letter is cut at the text's box")
	}
}

// Moving, hiding and removing a box repaints what a label in it leaned
// out of the box.
func TestDamageSyntheticItalicInBox(t *testing.T) {
	fonts := syntheticItalic(t)
	h := newAgedHost(400, 90, 1)
	r := NewRoot(h, testTheme(t, Light).WithFonts(Italic, fonts))
	label := NewLabel("fill")
	label.Style, label.FontSize = Italic, 40
	before, box := NewLabel("before"), Row(label)
	outer := Row(before, box).WithPadding(Pad(10))
	r.SetContent(outer)
	frame := func(what string) {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		want := gfx.NewSurface(h.shown.W, h.shown.H)
		r.Paint(want)
		if n, first := diffPixels(want, h.shown); n > 0 {
			t.Errorf("%s: %d stale pixels, first %s", what, n, first)
		}
	}
	frame("first")
	before.SetText("b")
	frame("moved left")
	before.SetText("before all")
	frame("moved right")
	box.SetHidden(true)
	frame("hidden")
	box.SetHidden(false)
	frame("shown")
	outer.SetChildren(before)
	frame("removed")
}

// A scrolled copy does not carry along what a label beside the view leans
// into it.
func TestScrollBesideSyntheticItalic(t *testing.T) {
	fonts := syntheticItalic(t)
	h := newAgedHost(400, 200, 1)
	r := NewRoot(h, testTheme(t, Light).WithFonts(Italic, fonts))
	label := NewLabel("fill")
	label.Style, label.FontSize = Italic, 60
	var ws []Widget
	for i := range 40 {
		ws = append(ws, NewLabel(strings.Repeat(" ", 12)+strings.Repeat("x", i%7)))
	}
	sv := NewScrollView(Column(ws...))
	sv.Grow = 1
	r.SetContent(Row(label, sv).WithGap(0))
	r.Frame()
	checkShown(t, r, h, "first")
	for _, y := range []float64{30, 61, 11} {
		sv.ScrollTo(gfx.Point{Y: y})
		r.Frame()
		checkShown(t, r, h, "scroll")
	}
}
