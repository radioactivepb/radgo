package text

import (
	"image/png"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
)

func testFonts(t testing.TB) (dejavu, inter *Font) {
	t.Helper()
	d, err := Open("testdata/dejavu.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	i, err := Open("testdata/inter.otf", 0)
	if err != nil {
		t.Fatal(err)
	}
	return d, i
}

// TestShapeHarfBuzz compares kerned advances with hb-shape (see the
// numbers' source in the comment).
func TestShapeHarfBuzz(t *testing.T) {
	dv, in := testFonts(t)
	// hb-shape --features=-liga,-clig,-dlig,-calt,-ccmp,-locl,-rlig,kern
	// --font-funcs=ot, summing ax, at 2048 units per em.
	cases := []struct {
		f    *Font
		s    string
		want int
	}{
		{dv, "AVATAR Typography", 20253},
		{in, "AVATAR Typography", 19830},
		{dv, `Wavy "quotes", To.`, 19162},
		{in, `Wavy "quotes", To.`, 18386},
	}
	for _, c := range cases {
		face := NewFace(2048, c.f) // 1 px per font unit
		if got := face.Advance(c.s); math.Abs(got-float64(c.want)) > 1e-6 {
			t.Errorf("%s %q: advance %v, want %d", c.f.Family(), c.s, got, c.want)
		}
	}
}

func TestFallback(t *testing.T) {
	dv, in := testFonts(t)
	face := NewFace(16, in, dv)
	run := face.Shape("aשé́", false)
	if len(run.Glyphs) != 4 {
		t.Fatalf("%d glyphs", len(run.Glyphs))
	}
	if run.Glyphs[0].Font != in || run.Glyphs[1].Font != dv {
		t.Errorf("fonts: %s, %s", run.Glyphs[0].Font.Family(), run.Glyphs[1].Font.Family())
	}
	// Inter lacks U+0301, so the whole cluster é+◌́ comes from DejaVu.
	if run.Glyphs[2].Font != dv || run.Glyphs[3].Font != dv {
		t.Errorf("combining cluster split across fonts")
	}
	for _, g := range run.Glyphs {
		if g.ID == 0 {
			t.Errorf("notdef at %d", g.Cluster)
		}
	}
	// ZWJ and variation selectors vanish when no font has them.
	if n := len(face.Shape("a‍b️", false).Glyphs); n != 2 && n != 3 {
		t.Errorf("ignorables: %d glyphs", n)
	}
}

func TestBidi(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	s := "abc אבג def"
	l := face.Layout(s, Options{})
	if len(l.Lines) != 1 {
		t.Fatalf("%d lines", len(l.Lines))
	}
	ln := l.Lines[0]
	if ln.RTL || len(ln.Runs) != 3 || !ln.Runs[1].RTL {
		t.Fatalf("runs = %+v", ln.Runs)
	}
	heb := ln.Runs[1]
	// Visual order: ג first, then ב, then א.
	want := []int{strings.Index(s, "ג"), strings.Index(s, "ב"), strings.Index(s, "א")}
	for i, w := range want {
		if heb.Glyphs[i].Cluster != w {
			t.Errorf("hebrew glyph %d cluster %d, want %d", i, heb.Glyphs[i].Cluster, w)
		}
	}
	// A right-to-left paragraph aligns right.
	l = face.Layout("אבג abc", Options{MaxWidth: 300})
	if ln := l.Lines[0]; !ln.RTL || math.Abs(ln.X+ln.Width-300) > 1e-9 {
		t.Errorf("rtl line x=%v w=%v", ln.X, ln.Width)
	}
	// Brackets mirror in right-to-left runs.
	r := face.Shape("(", true)
	if r.Glyphs[0].ID != dv.data().sf.GlyphIndex(')') {
		t.Error("bracket not mirrored")
	}
}

func checkCover(t *testing.T, l *Layout) {
	t.Helper()
	pos := 0
	for i, ln := range l.Lines {
		if ln.Start != pos {
			t.Fatalf("line %d starts at %d, want %d", i, ln.Start, pos)
		}
		pos = ln.End
	}
	if pos != len(l.Text) {
		t.Fatalf("lines end at %d of %d", pos, len(l.Text))
	}
}

func TestWrap(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(14, dv)
	s := "The quick brown fox jumps over the lazy dog. Pack my box with five dozen liquor jugs!\nSecond paragraph, short.\n"
	for _, w := range []float64{60, 120, 250, 1000} {
		l := face.Layout(s, Options{MaxWidth: w})
		checkCover(t, l)
		for i, ln := range l.Lines {
			if ln.Width > w+1e-9 {
				t.Errorf("w=%v line %d %q is %v wide", w, i, l.Text[ln.Start:ln.End], ln.Width)
			}
		}
		last := l.Lines[len(l.Lines)-1]
		if last.Start != len(s) {
			t.Errorf("w=%v: no empty line after the final newline", w)
		}
		for i := 1; i < len(l.Lines); i++ {
			if l.Lines[i].Y <= l.Lines[i-1].Y {
				t.Errorf("baselines not increasing")
			}
		}
	}
	// A word wider than the line breaks between graphemes.
	l := face.Layout("Supercalifragilisticexpialidocious", Options{MaxWidth: 50})
	checkCover(t, l)
	if len(l.Lines) < 3 {
		t.Errorf("long word: %d lines", len(l.Lines))
	}
	for _, ln := range l.Lines {
		if ln.Width > 50 {
			t.Errorf("long word line %v wide", ln.Width)
		}
	}
	// Empty text has one empty line.
	if l := face.Layout("", Options{}); len(l.Lines) != 1 || l.Height <= 0 {
		t.Errorf("empty: %d lines, height %v", len(l.Lines), l.Height)
	}
}

func TestTruncate(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(14, dv)
	l := face.Layout("A very long window title that will not fit", Options{MaxWidth: 120, Truncate: true})
	if len(l.Lines) != 1 || !strings.HasSuffix(l.Text, "…") || l.Lines[0].Width > 120 {
		t.Errorf("truncated to %q, width %v", l.Text, l.Lines[0].Width)
	}
	if l := face.Layout("Short", Options{MaxWidth: 120, Truncate: true}); l.Text != "Short" {
		t.Errorf("short text changed to %q", l.Text)
	}
	if l := face.Layout("two\nlines", Options{MaxWidth: 500, Truncate: true}); l.Text != "two…" {
		t.Errorf("multi-line truncated to %q", l.Text)
	}
}

func TestCaretIndex(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	for _, s := range []string{"Hello, world", "été AV", "abc אבג def", "wrap me please now", "a\nb"} {
		l := face.Layout(s, Options{MaxWidth: 80})
		prevX := -1.0
		i := 0
		for {
			x, top, bot := l.Caret(i)
			if bot <= top {
				t.Errorf("%q: caret %d has no height", s, i)
			}
			if got := l.Index(x, (top+bot)/2); got != i && !(strings.ContainsRune(s, 'א') || got == trimSpace(s, 0, i)) {
				// Ambiguous positions (bidi boundaries, wrap points) may map to
				// an equivalent offset; elsewhere the round trip is exact.
				ln := l.lineAt(i)
				if i != ln.End && i != trimSpace(s, ln.Start, ln.End) {
					t.Errorf("%q: Index(Caret(%d)) = %d", s, i, got)
				}
			}
			_ = prevX
			prevX = x
			if i >= len(s) {
				break
			}
			i += segment.FirstGrapheme(s[i:])
		}
	}
}

func TestRender(t *testing.T) {
	dv, in := testFonts(t)
	s := gfx.NewSurface(320, 120)
	s.Clear(gfx.RGB(255, 255, 255))
	r := NewRenderer()
	black := gfx.RGB(0, 0, 0)
	face := NewFace(20, dv)
	l := face.Layout("Hello, AVATAR! אבג", Options{})
	r.DrawLayout(s, l, 10, 10, black)
	r.DrawString(s, NewFace(28, in), "Typography fi", 10, 90, gfx.RGB(30, 60, 200))
	n, _ := r.CacheSize()
	if n == 0 || n > 40 {
		t.Errorf("cache holds %d glyphs", n)
	}
	// Ink lands inside the layout box and nowhere above it.
	ink := func(x0, y0, x1, y1 int) int {
		c := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if p := s.Pixel(x, y); p.R < 128 {
					c++
				}
			}
		}
		return c
	}
	if ink(10, 10, 10+int(l.Width)+1, 10+int(l.Height)+1) < 100 {
		t.Error("no ink in the layout box")
	}
	if ink(0, 0, 320, 8) != 0 {
		t.Error("ink above the text")
	}
	// Drawing again hits the cache.
	r.DrawLayout(s, l, 10, 10, black)
	if m, _ := r.CacheSize(); m != n {
		t.Errorf("redraw grew the cache from %d to %d", n, m)
	}
	if p := os.Getenv("TEXT_PNG"); p != "" {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, s)
		f.Close()
	}
}

// The cached mask path and the direct outline fill must agree.
func TestMaskMatchesFill(t *testing.T) {
	dv, _ := testFonts(t)
	run := NewFace(60, dv).Shape("Rg&@", false)
	a, b := gfx.NewSurface(300, 100), gfx.NewSurface(300, 100)
	r := NewRenderer()
	r.NoGamma = true // the fill has no coverage adjustment (60 px: no darkening)
	// Integer pen positions and a >48px size: no subpixel quantization.
	for i := range run.Glyphs {
		run.Glyphs[i].X = math.Round(run.Glyphs[i].X)
	}
	r.DrawRun(a, run, 10, 70, gfx.RGB(0, 0, 0))
	for _, g := range run.Glyphs {
		b.Fill(GlyphPath(g, run.Size, 10+g.X, 70), gfx.RGB(0, 0, 0))
	}
	var sa, sb, diff float64
	for i := 3; i < len(a.Pix); i += 4 {
		sa += float64(a.Pix[i])
		sb += float64(b.Pix[i])
		diff += math.Abs(float64(a.Pix[i]) - float64(b.Pix[i]))
	}
	if sa == 0 || diff/sa > 0.01 {
		t.Errorf("coverage %v vs %v, abs diff %v", sa, sb, diff)
	}
}

func TestEviction(t *testing.T) {
	dv, _ := testFonts(t)
	s := gfx.NewSurface(64, 64)
	r := NewRenderer()
	r.Budget = 20000
	for size := 10.0; size < 60; size++ {
		r.DrawString(s, NewFace(size, dv), "abcdefgh", 0, 40, gfx.RGB(0, 0, 0))
	}
	if _, b := r.CacheSize(); b > r.Budget {
		t.Errorf("cache %d bytes over budget %d", b, r.Budget)
	}
}

func BenchmarkDrawString(b *testing.B) {
	dv, _ := testFonts(b)
	s := gfx.NewSurface(800, 40)
	r := NewRenderer()
	face := NewFace(14, dv)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.DrawString(s, face, "The quick brown fox jumps over the lazy dog 0123456789", 4, 28, gfx.RGB(0, 0, 0))
	}
}

func BenchmarkLayoutWrap(b *testing.B) {
	dv, _ := testFonts(b)
	face := NewFace(14, dv)
	txt := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 20)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		face.Layout(txt, Options{MaxWidth: 300})
	}
}

// A caret after trailing white space (a space or tab just typed at the
// end of a line) stands past it, not at the end of the ink: radui-go
// issue #83, where the caret did not move until the next character.
func TestCaretTrailingSpace(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	for _, o := range []Options{{}, {MaxWidth: 300}} {
		for _, s := range []string{"ab", "ab ", "ab  ", "ab \t", "ab\t", "ab \nc", " ", "\t", "a\n ", "a\n\t"} {
			l := face.Layout(s, o)
			end := trimNewline(s, 0, len(s))
			if i := strings.IndexByte(s, '\n'); i >= 0 && i < end {
				end = i
			}
			// Every caret on the line, up to its end, is right of the last.
			prev := math.Inf(-1)
			start := l.lineAt(end).Start
			for i := start; i <= end; i++ {
				x, _, _ := l.Caret(i)
				if x <= prev {
					t.Errorf("%q %+v: caret %d at %v, not right of %v", s, o, i, x, prev)
				}
				prev = x
			}
			ln := l.lineAt(end)
			want := ln.X + face.Advance(s[ln.Start:end])
			if x, _, _ := l.Caret(end); math.Abs(x-want) > 1e-6 {
				t.Errorf("%q %+v: end caret %v, want %v", s, o, x, want)
			}
			if xs := l.LineCarets(0); s[0] != '\n' && len(xs) > 0 && l.Lines[0].End > 0 {
				if x, _, _ := l.Caret(trimNewline(s, 0, l.Lines[0].End)); xs[len(xs)-1] != x {
					t.Errorf("%q: LineCarets end %v, Caret %v", s, xs[len(xs)-1], x)
				}
			}
			// Index finds the end again from its caret.
			x, top, bot := l.Caret(end)
			if got := l.Index(x, (top+bot)/2); got != end {
				t.Errorf("%q %+v: Index(Caret(%d)) = %d", s, o, end, got)
			}
		}
	}
	// Width still leaves the trailing space out, so alignment is by ink.
	if a, b := face.Layout("ab", Options{}), face.Layout("ab  ", Options{}); a.Lines[0].Width != b.Lines[0].Width {
		t.Errorf("Width with trailing space %v, without %v", b.Lines[0].Width, a.Lines[0].Width)
	}
	// Right to left: trailing space hangs at the visual left, and the
	// caret after it goes there.
	l := face.Layout("אבג  ", Options{MaxWidth: 300})
	ink, _, _ := face.Layout("אבג", Options{MaxWidth: 300}).Caret(len("אבג"))
	if x, _, _ := l.Caret(len("אבג  ")); !(x < ink-1) {
		t.Errorf("rtl: caret after trailing space %v, ink edge %v", x, ink)
	}
}

// Hit testing to the right of a line wrapped where it hangs white space
// stays on that line, before the white space, in both directions: the
// line's end offset is the next line's start (issue #83 review).
func TestIndexWrappedTrailingSpace(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	for _, c := range []struct {
		s, fit string // fit is a little wider than the first line
		far    float64
	}{
		{"hello world", "hello wo", 1e4},
		{"hello   world", "hello   wo", 1e4},
		{"אבג דהו", "אבג ד", -1e4},
	} {
		l := face.Layout(c.s, Options{MaxWidth: face.Advance(c.fit)})
		if len(l.Lines) != 2 {
			t.Fatalf("%q: %d lines, want 2", c.s, len(l.Lines))
		}
		ln := l.Lines[0]
		got := l.Index(c.far, ln.Y)
		if got >= ln.End {
			t.Errorf("%q: Index past the line's end = %d, on the next line (End %d)", c.s, got, ln.End)
		}
		if _, top, _ := l.Caret(got); top != ln.Y-ln.Ascent {
			t.Errorf("%q: caret %d not drawn on the first line", c.s, got)
		}
	}
}

// ClusterAt finds the character drawn at every place in a line, also where
// the font draws one character as several clusters of glyphs, and nothing
// past its end (#145).
func TestClusterAt(t *testing.T) {
	dv, _ := testFonts(t)
	for _, s := range []string{
		"ab cd",
		"office",
		"שלום abc",
		"abc שלום def",
		"မိတ္တီ", // တ္တီ has two clusters
	} {
		l := NewFace(16, dv).Layout(s, Options{})
		ln := &l.Lines[0]
		y := ln.Y - ln.Ascent/3
		var starts []int
		for i := 0; i < len(s); i += segment.FirstGrapheme(s[i:]) {
			starts = append(starts, i)
		}
		for ri := range ln.Runs {
			r := &ln.Runs[ri]
			for _, g := range r.Glyphs {
				if g.Advance == 0 {
					continue
				}
				a, b, ok := l.ClusterAt(ln.X+r.X+g.X+g.Advance/2, y)
				if !ok || g.Cluster < a || g.Cluster >= b {
					t.Errorf("%q: the glyph of byte %d: got %d to %d, %v", s, g.Cluster, a, b, ok)
				} else if !slices.Contains(starts, a) || b < len(s) && !slices.Contains(starts, b) {
					t.Errorf("%q: %d to %d is no character", s, a, b)
				}
			}
		}
		for _, x := range []float64{ln.X - 1, ln.X + ln.Width + 1} {
			if a, b, ok := l.ClusterAt(x, y); ok {
				t.Errorf("%q: got %d to %d outside the line", s, a, b)
			}
		}
	}
}
