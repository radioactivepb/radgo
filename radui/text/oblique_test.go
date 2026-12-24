package text

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radui/gfx"
)

// obliqueInter returns testdata's Inter, which has no italic, as a
// Catalog gives it upright and as italic.
func obliqueInter(t *testing.T) (up, it *Font) {
	t.Helper()
	c := testCatalog(t, "inter.otf")
	u, err := c.Family("Inter", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	i, err := c.Family("Inter", 400, true)
	if err != nil {
		t.Fatal(err)
	}
	return u[0], i[0]
}

// #267: italic of a family without one was drawn upright.
func TestSyntheticItalicFromCatalog(t *testing.T) {
	c := testCatalog(t, "inter.otf", "dejavu.ttf")
	up, err := c.Family("Inter", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	it, err := c.Family("Inter", 400, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := up[0].SyntheticSlant(); got != 0 {
		t.Errorf("upright slant %v", got)
	}
	if got := it[0].SyntheticSlant(); got != 0.2 {
		t.Errorf("italic slant %v, want 0.2", got)
	}
	if it[0] == up[0] || it[0].Sfnt() != up[0].Sfnt() || it[0].Family() != "Inter" {
		t.Errorf("italic is not a slanted copy of the upright font")
	}
	for _, f := range it[1:] {
		if f.SyntheticSlant() != 0 {
			t.Errorf("fallback %s is slanted", f.Family())
		}
	}
	again, _ := c.Family("Inter", 400, true)
	if again[0] != it[0] {
		t.Error("a second call gave another Font, and so another glyph cache")
	}
	ui, err := c.UIItalic(400)
	if err != nil {
		t.Fatal(err)
	}
	if ui[0].SyntheticSlant() == 0 {
		t.Errorf("UIItalic's %s is upright", ui[0].Family())
	}
	for _, f := range ui[1:] {
		if f.SyntheticSlant() != 0 {
			t.Errorf("UIItalic fallback %s is slanted", f.Family())
		}
	}
	plain, err := c.UI(400)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range plain {
		if f.SyntheticSlant() != 0 {
			t.Errorf("UI's %s is slanted", f.Family())
		}
	}
}

// A family that has an italic is given its own.
func TestRealItalicIsNotSlanted(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"inter-regular.otf", "inter-italic.otf"} {
		b, err := os.ReadFile(filepath.Join("..", "internal", "testfont", "testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &Catalog{all: sysfont.Scan(dir), opened: map[string]*Font{},
		parsed: map[string]*sfnt.Font{}, files: map[string]*sfnt.Collection{}}
	it, err := c.Family("Inter", 400, true)
	if err != nil {
		t.Fatal(err)
	}
	if it[0].SyntheticSlant() != 0 || !it[0].Sfnt().Style().Italic {
		t.Errorf("got slant %v, italic file %v", it[0].SyntheticSlant(), it[0].Sfnt().Style().Italic)
	}
}

// A synthetic italic measures and breaks as its upright font does.
func TestSyntheticItalicMeasuresAsUpright(t *testing.T) {
	up, it := obliqueInter(t)
	const s = "The quick brown fox: AVATAR, Tj. fjords\tand q\u0307 x\u0323 marks, over and over again."
	for _, w := range []float64{0, 60, 133} {
		for _, truncate := range []bool{false, true} {
			o := Options{MaxWidth: w, Truncate: truncate}
			a, b := NewFace(15, up).Layout(s, o), NewFace(15, it).Layout(s, o)
			if a.Text != b.Text || a.Width != b.Width || a.Height != b.Height || len(a.Lines) != len(b.Lines) {
				t.Fatalf("width %v truncate %v: %q %vx%v %d lines, italic %q %vx%v %d lines", w, truncate,
					a.Text, a.Width, a.Height, len(a.Lines), b.Text, b.Width, b.Height, len(b.Lines))
			}
			for k := range a.Lines {
				x, y := a.LineCarets(k), b.LineCarets(k)
				same := func(p, q float64) bool { return p == q || math.IsNaN(p) && math.IsNaN(q) }
				if !slices.EqualFunc(x, y, same) {
					t.Errorf("width %v line %d: carets %v, italic %v", w, k, x, y)
				}
			}
		}
	}
}

// pathPoints returns the points of p.
func pathPoints(p *gfx.Path) []gfx.Point {
	var out []gfx.Point
	p.Walk(func(_ gfx.PathOp, pts []gfx.Point) { out = append(out, pts...) })
	return out
}

// The outline is the upright one, each point moved right by 0.2 of its
// height above the baseline: unhinted, hinted, with full stems and
// emboldened alike, so hinting's work on stems is not undone.
func TestSyntheticItalicOutline(t *testing.T) {
	up, it := obliqueInter(t)
	const size, y0 = 14.0, 20.0
	for _, ch := range "Hfgloé5Q" {
		g := func(f *Font) Glyph { return Glyph{Font: f, ID: f.glyph(ch)} }
		check := func(what string, a, b []gfx.Point) {
			t.Helper()
			if len(a) == 0 || len(a) != len(b) {
				t.Fatalf("%c %s: %d points upright, %d italic", ch, what, len(a), len(b))
			}
			for i := range a {
				want := gfx.Point{X: a[i].X + 0.2*(y0-a[i].Y), Y: a[i].Y}
				if math.Abs(b[i].X-want.X) > 1e-4 || math.Abs(b[i].Y-want.Y) > 1e-4 {
					t.Fatalf("%c %s: point %d at %v, want %v (upright %v)", ch, what, i, b[i], want, a[i])
				}
			}
		}
		check("GlyphPath", pathPoints(GlyphPath(g(up), size, 0, y0)), pathPoints(GlyphPath(g(it), size, 0, y0)))
		for _, full := range []bool{false, true} {
			for _, bold := range []float64{0, 40} {
				for _, hintSize := range []uint32{0, size * 64} {
					var a, b Renderer
					a.hint.fullStems, b.hint.fullStems = full, full
					a.buildPathBold(up, up.glyph(ch), size/up.upem, 0, y0, bold, hintSize)
					b.buildPathBold(it, it.glyph(ch), size/it.upem, 0, y0, bold, hintSize)
					check("hinted", pathPoints(&a.path), pathPoints(&b.path))
				}
			}
		}
	}
}

// inkColumns returns the first and last columns of s that differ from
// white in rows [y0, y1).
func inkColumns(s *gfx.Surface, y0, y1 int) (first, last int) {
	first, last = s.W, -1
	for y := y0; y < y1; y++ {
		for x := range s.W {
			p := s.Pix[y*s.Stride+4*x:]
			if p[0] != 255 || p[1] != 255 || p[2] != 255 {
				first, last = min(first, x), max(last, x)
			}
		}
	}
	return first, last
}

// Grey, hinted and subpixel masks all lean, none is cut off, and the
// glyph cache does not mix the two styles up.
func TestSyntheticItalicRender(t *testing.T) {
	up, it := obliqueInter(t)
	draw := func(r *Renderer, f *Font, size float64) *gfx.Surface {
		s := gfx.NewSurface(120, 80)
		s.Clear(gfx.RGB(255, 255, 255))
		r.DrawString(s, NewFace(size, f), "H", 20, 60, gfx.RGB(0, 0, 0))
		return s
	}
	for _, c := range []struct {
		name string
		r    func() *Renderer
	}{
		{"grey", NewRenderer},
		{"hinted", func() *Renderer { r := NewRenderer(); r.Hinting = HintingSlight; return r }},
		{"subpixel", func() *Renderer { r := NewRenderer(); r.Subpixel = SubpixelRGB; return r }},
		{"transformed", NewRenderer},
	} {
		for _, size := range []float64{14, 60} {
			r := c.r()
			paint := draw
			if c.name == "transformed" { // fills outlines, past the masks
				paint = func(r *Renderer, f *Font, size float64) *gfx.Surface {
					s := gfx.NewSurface(120, 80)
					s.Clear(gfx.RGB(255, 255, 255))
					s.Concat(gfx.Affine{A: 1.001, D: 1})
					r.DrawString(s, NewFace(size, f), "H", 20, 60, gfx.RGB(0, 0, 0))
					return s
				}
			}
			a := paint(r, up, size)
			b := paint(r, it, size)
			capH := int(size * 0.72)
			_, aTop := inkColumns(a, 60-capH, 60-capH+2)
			_, bTop := inkColumns(b, 60-capH, 60-capH+2)
			_, aFoot := inkColumns(a, 58, 60)
			_, bFoot := inkColumns(b, 58, 60)
			lean := 0.2 * float64(capH-2)
			if d := float64(bTop - aTop); math.Abs(d-lean) > 1.5 {
				t.Errorf("%s %v px: top moved %v, want about %v", c.name, size, d, lean)
			}
			if d := bFoot - aFoot; d < 0 || d > 1 {
				t.Errorf("%s %v px: foot moved %d", c.name, size, d)
			}
			if fresh := paint(c.r(), up, size); !bytes.Equal(a.Pix, fresh.Pix) || !bytes.Equal(paint(r, up, size).Pix, a.Pix) {
				t.Errorf("%s %v px: upright text changed by italic", c.name, size)
			}
		}
	}
}

// Colour glyphs are never slanted.
func TestSyntheticItalicColorGlyphs(t *testing.T) {
	for _, name := range []string{"colr.ttf", "bitmap.ttf"} {
		f, err := Open("testdata/"+name, 0)
		if err != nil {
			t.Fatal(err)
		}
		it := f.oblique()
		var id sfnt.GlyphID
		var ch rune
		for _, cr := range f.sf.Coverage() {
			for r := cr.Lo; r <= cr.Hi && ch == 0; r++ {
				if g := f.glyph(r); f.isColorGlyph(g) {
					id, ch = g, r
				}
			}
		}
		if ch == 0 {
			t.Fatalf("%s: no colour glyph", name)
		}
		draw := func(f *Font) *gfx.Surface {
			s := gfx.NewSurface(80, 60)
			s.Clear(gfx.RGB(255, 255, 255))
			NewRenderer().DrawString(s, NewFace(32, f), string(ch), 10, 45, gfx.RGB(0, 0, 0))
			return s
		}
		a, b := draw(f), draw(it)
		if _, last := inkColumns(a, 0, a.H); last < 0 {
			t.Fatalf("%s: U+%04X draws nothing", name, ch)
		}
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: colour glyph drawn differently in italic", name)
		}
		pa := pathPoints(GlyphPath(Glyph{Font: f, ID: id}, 32, 0, 0))
		pb := pathPoints(GlyphPath(Glyph{Font: it, ID: id}, 32, 0, 0))
		if !slices.Equal(pa, pb) {
			t.Errorf("%s: colour glyph's outline slanted", name)
		}
	}
}

// Instances of a synthetic italic stay italic.
func TestSyntheticItalicInstance(t *testing.T) {
	f := openVF(t)
	it := f.oblique()
	bold := map[string]float64{"wght": 700}
	b := it.Instance(bold)
	if b.SyntheticSlant() == 0 || b != f.Instance(bold).oblique() || b.Sfnt() != f.Instance(bold).Sfnt() {
		t.Errorf("bold instance of the italic: slant %v", b.SyntheticSlant())
	}
	if b.Instance(nil) != it || it.Instance(nil) != it || it.oblique() != it {
		t.Error("the default instance of the italic is not the italic")
	}
	if NewFace(20, b).Advance("Wag") != NewFace(20, f.Instance(bold)).Advance("Wag") {
		t.Error("advances differ")
	}
}

// A mark the shaper raises over its letter is moved along the slant with
// the letter's top, and the caret stays where it was.
func TestSyntheticItalicMarks(t *testing.T) {
	c := testCatalog(t, "dejavu-shape.ttf")
	up, err := c.Family("DejaVu Sans", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	it, err := c.Family("DejaVu Sans", 400, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range []string{"l\u0301", "b\u0300", "h\u0302", "d\u0307", "l\u0307", "k\u0308", "H\u0301", "T\u030a"} {
		a := NewFace(32, up[0]).Shape(s, false).Glyphs
		b := NewFace(32, it[0]).Shape(s, false).Glyphs
		if len(a) != len(b) {
			t.Fatalf("%q: %d glyphs, italic %d", s, len(a), len(b))
		}
		for i := range a {
			want := a[i].X - 0.2*a[i].Y // Y is down
			if math.Abs(b[i].X-want) > 1e-9 || b[i].Y != a[i].Y || b[i].Advance != a[i].Advance {
				t.Errorf("%q glyph %d: at %v,%v, upright %v,%v, want x %v", s, i, b[i].X, b[i].Y, a[i].X, a[i].Y, want)
			}
			found = found || a[i].Y != 0
		}
	}
	if !found {
		t.Error("no mark was raised: the test tests nothing")
	}
}

// A variable font that has its italic on an axis is set to that, not
// slanted, and keeps the weight.
func TestItalicAxisIsUsed(t *testing.T) {
	b, err := os.ReadFile("testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	// The font's width axis (62.5 to 100, 100 by default), renamed.
	axis := func(tag string, lo, def, hi int32) []byte {
		out := bytes.Clone(b)
		i := bytes.Index(out, []byte("wdth\x00\x3e\x80\x00"))
		if i < 0 {
			t.Fatal("no wdth axis")
		}
		copy(out[i:], tag)
		for k, v := range []int32{lo, def, hi} {
			binary.BigEndian.PutUint32(out[i+4+4*k:], uint32(v)<<16)
		}
		return out
	}
	for _, c := range []struct {
		tag         string
		lo, def, hi int32
		want        float64
	}{
		{"slnt", -10, 0, 0, -10},
		{"slnt", -20, 0, 0, -14},
		{"ital", 0, 0, 1, 1},
		{"slnt", 0, 0, 10, 0}, // leans left only: slanted
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "f.ttf"), axis(c.tag, c.lo, c.def, c.hi), 0o644); err != nil {
			t.Fatal(err)
		}
		cat := &Catalog{all: sysfont.Scan(dir), opened: map[string]*Font{},
			parsed: map[string]*sfnt.Font{}, files: map[string]*sfnt.Collection{}}
		fam := cat.all[0].Family
		for _, weight := range []int{400, 700} {
			up, err := cat.Family(fam, weight, false)
			if err != nil {
				t.Fatal(err)
			}
			it, err := cat.Family(fam, weight, true)
			if err != nil {
				t.Fatal(err)
			}
			st := it[0].Sfnt().Style()
			if up[0].Sfnt().Style().Italic || up[0].SyntheticSlant() != 0 {
				t.Errorf("%v: upright leans", c)
			}
			if st.Weight != weight {
				t.Errorf("%v: weight %d, want %d", c, st.Weight, weight)
			}
			if synthetic := it[0].SyntheticSlant() != 0; synthetic != (c.want == 0) || st.Italic == synthetic {
				t.Errorf("%v: synthetic %v, italic %v", c, synthetic, st.Italic)
			}
			if c.tag == "slnt" && st.ItalicAngle != c.want {
				t.Errorf("%v: slnt %v", c, st.ItalicAngle)
			}
			if again, _ := cat.Family(fam, weight, true); again[0] != it[0] {
				t.Errorf("%v: a second call gave another Font", c)
			}
		}
	}
}
