package text

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
	"weak"

	"git.radon.win/radon/radgo/internal/fontfile"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radui/gfx"
)

func equal(a, b any) bool { return reflect.DeepEqual(a, b) }

// collected returns whether p has been collected.
func collected[T any](p *T) func() bool {
	w := weak.Make(p)
	return func() bool { return w.Value() == nil }
}

// again is another Catalog of the fonts of c, as another theme makes it.
func again(c *Catalog) *Catalog {
	return &Catalog{all: slices.Clone(c.all), opened: map[string]*Font{}, pingFang: c.pingFang}
}

func loadDejaVu(t *testing.T, c *Catalog, weight int) []*Font {
	t.Helper()
	fonts, err := c.load([]string{"DejaVu Sans"}, weight)
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// A fallback is not read before text needs one of its characters.
func TestFallbackReadWhenNeeded(t *testing.T) {
	c := testCatalog(t, "dejavu.ttf", "cjk-vf.ttc", "colr.ttf")
	color, err := c.open(filepath.Join(filepath.Dir(c.all[0].Path), "colr.ttf"), 0, 400)
	if err != nil {
		t.Fatal(err)
	}
	fonts := loadDejaVu(t, c, 400)
	if len(fonts) != 2 {
		t.Fatalf("%d fonts, want 2", len(fonts))
	}
	fonts = append(fonts, color)
	cjk := fonts[1]
	unread := func(what string) {
		t.Helper()
		for _, f := range fonts[1:] {
			if f.loaded.Load() != nil {
				t.Errorf("%s read %q", what, f.Family())
			}
		}
	}
	unread("loading the list")
	face := NewFace(14, fonts...)
	l := face.Layout("Latin text, é and 1", Options{})
	NewRenderer().DrawLayout(gfx.NewSurface(100, 20), l, 0, 0, gfx.RGB(0, 0, 0))
	unread("Latin text")
	if cjk.Has('é') || cjk.Family() != "Noto Sans CJK JP" || cjk.IsColor() || cjk.SyntheticSlant() != 0 {
		t.Error("wrong about a font not read")
	}
	if cjk.Instance(map[string]float64{"wght": 700}) == cjk || cjk.Instance(map[string]float64{"wght": 400}) != cjk {
		t.Error("wrong instances of a font not read")
	}
	unread("asking about the fonts")
	if g := face.Shape("日", false).Glyphs[0]; g.Font != cjk || g.ID == 0 {
		t.Errorf("日 is drawn with %q, glyph %d", g.Font.Family(), g.ID)
	}
	if cjk.loaded.Load() == nil || color.loaded.Load() != nil {
		t.Error("日 did not read the font that has it, and no other")
	}
}

// A Font that is read late is in everything as one that was read at once,
// whatever it is asked first.
func TestFontReadLate(t *testing.T) {
	type answers struct {
		of     func(f *Font) any
		always bool // also without reading the file
	}
	points := func(f *Font) (out []any) {
		var o sfnt.Outline
		for _, r := range f.Sfnt().Coverage() {
			if f.Sfnt().LoadGlyph(f.Sfnt().GlyphIndex(r.Lo), &o) == nil {
				out = append(out, r.Lo, o.Segments)
			}
		}
		return out
	}
	asks := map[string]answers{
		"Family":  {func(f *Font) any { return f.Family() }, true},
		"IsColor": {func(f *Font) any { return f.IsColor() }, false},
		"Has": {func(f *Font) any {
			var out []rune
			for r := range rune(0x11000) {
				if f.Has(r) {
					out = append(out, r)
				}
			}
			return string(out)
		}, false},
		"covers": {func(f *Font) any {
			var out []rune
			for r := range rune(0x11000) {
				if f.covers(r) {
					out = append(out, r)
				}
			}
			return string(out)
		}, true},
		"tellsApart": {func(f *Font) any {
			var out []bool
			for _, sc := range slices.Concat(fallbackScripts, hanScripts) {
				out = append(out, f.tellsApart(sc.letters), hasScript([]*Font{f}, sc.letters))
			}
			return out
		}, true},
		"Sfnt":       {func(f *Font) any { return points(f) }, false},
		"Metrics":    {func(f *Font) any { return NewFace(13, f).Metrics() }, false},
		"scripts":    {func(f *Font) any { return f.data().script }, false},
		"fixedWidth": {func(f *Font) any { return f.fixedWidth() }, false},
		"stemWidth":  {func(f *Font) any { return f.stemWidth() }, false},
		"hint":       {func(f *Font) any { return []any{f.hintScripts(), *f.hintData()} }, false},
		"kern":       {func(f *Font) any { return f.kern('A', 'V', f.glyph('A'), f.glyph('V')) }, false},
		"italicize":  {func(f *Font) any { return f.italicize().SyntheticSlant() }, false},
		"oblique":    {func(f *Font) any { return points(f.oblique()) }, false},
		"tracking":   {func(f *Font) any { return f.tracking(9) }, true},
		"Shape": {func(f *Font) any {
			run := NewFace(16, f).Shape("AVAV fi 日本", false)
			for i := range run.Glyphs {
				run.Glyphs[i].Font = nil
			}
			return run
		}, false},
		"pixels": {func(f *Font) any {
			s := gfx.NewSurface(80, 24)
			r := NewRenderer()
			r.Hinting = HintingSlight
			r.DrawString(s, NewFace(16, f), "AVg日G", 2, 18, gfx.RGB(200, 0, 0))
			return s.Pix
		}, false},
		"color": {func(f *Font) any {
			s := gfx.NewSurface(40, 40)
			b, ok := f.ColorGlyphBounds(f.glyph('G'), 20)
			return []any{f.IsColorGlyph(f.glyph('G')), b, ok, f.DrawColorGlyph(s, f.glyph('G'), 20, 5, 30, gfx.RGB(0, 0, 0)), s.Pix}
		}, false},
	}
	for _, name := range []string{"dejavu.ttf", "cjk-vf.ttc", "colr.ttf", "bitmap.ttf", "inter.otf", "notosansmono-vf-subset.ttf"} {
		p := filepath.Join("testdata", name)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for ask, a := range asks {
			for _, axes := range []map[string]float64{nil, {"wght": 700}, {"wght": 1}} {
				whole, err := ParseCollection(b, 0)
				if err != nil {
					t.Fatal(err)
				}
				h, err := readHead(bytes.NewReader(b), p, 0)
				if err != nil {
					t.Fatal(err)
				}
				late := &Font{head: h}
				if axes != nil {
					late, whole = late.Instance(axes), whole.Instance(axes)
					if (late.def == nil) != (whole.def == nil) {
						t.Errorf("%s at %v: another instance", name, axes)
					}
				}
				if late.loaded.Load() != nil {
					t.Fatal("read too early")
				}
				got := a.of(late)
				if a.always && late.loaded.Load() != nil {
					t.Errorf("%s of %s read the file", ask, name)
				}
				if want := a.of(whole); !equal(got, want) {
					t.Errorf("%s of %s at %v: not as of a font read at once", ask, name, axes)
				}
			}
		}
	}
}

// Catalogs, and so themes, have the same Fonts, also those made at once on
// several goroutines and drawn with there.
func TestCatalogsShareFonts(t *testing.T) {
	c := testCatalog(t, "dejavu.ttf", "cjk-vf.ttc")
	const n = 8
	var fonts [n][]*Font
	var runs [n]Run
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if fonts[i], err = again(c).load([]string{"DejaVu Sans"}, 700); err != nil {
				t.Error(err)
				return
			}
			face := NewFace(14, fonts[i]...)
			runs[i] = face.Shape("a日é", false)
			NewRenderer().DrawString(gfx.NewSurface(60, 20), face, "a日é", 0, 15, gfx.RGB(0, 0, 0))
		}()
	}
	wg.Wait()
	for i := range n {
		if len(fonts[i]) != 2 || !slices.Equal(fonts[i], fonts[0]) {
			t.Fatalf("Catalog %d has other Fonts", i)
		}
		if !equal(runs[i], runs[0]) {
			t.Errorf("Catalog %d shapes in another way", i)
		}
	}
	if regular := loadDejaVu(t, again(c), 400); regular[0] != fonts[0][0] || regular[1].def != fonts[0][1].def {
		t.Error("another weight has the file anew")
	}
}

// Fonts that nothing holds are collected, and their file with them.
func TestFontsCollected(t *testing.T) {
	c := testCatalog(t, "dejavu.ttf", "cjk-vf.ttc")
	var gone [3]func() bool
	func() {
		fonts := loadDejaVu(t, c, 700)
		face := NewFace(14, fonts...)
		face.Shape("a日", false)
		p := filepath.Join(filepath.Dir(c.all[0].Path), "cjk-vf.ttc")
		for i, f := range []*Font{fonts[0], fonts[1].def} {
			slot := fontSlots[fontKey{path: f.head.path, index: f.head.index}]
			if slot.font.Value() != f {
				t.Fatal("not the shared Font")
			}
			gone[i] = func() bool { return slot.font.Value() == nil }
		}
		file, err := fontfile.Read(p)
		if err != nil || file != fonts[1].def.data().file {
			t.Fatalf("not the shared file (%v)", err)
		}
		gone[2] = collected(file)
	}()
	c.opened = nil
	for range 200 {
		runtime.GC()
		if gone[0]() && gone[1]() && gone[2]() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Errorf("collected: %v %v, the file %v", gone[0](), gone[1](), gone[2]())
}

// A fallback whose file is deleted before it is needed has no characters:
// the text goes to the next font that has them, or shows boxes.
func TestFallbackDeleted(t *testing.T) {
	han := lettersOf(t, "zh-cn")
	c := lettersCatalog(t, lettersFamily{"Noto Sans CJK SC", han, false}, lettersFamily{"WenQuanYi Zen Hei", han, false})
	fonts := loadDejaVu(t, c, 400)
	if len(fonts) != 3 {
		t.Fatalf("%d fonts, want 3", len(fonts))
	}
	face := NewFace(14, fonts...)
	if err := os.Remove(fonts[1].head.path); err != nil {
		t.Fatal(err)
	}
	if g := face.Shape("们", false).Glyphs[0]; g.Font != fonts[2] || g.ID == 0 {
		t.Errorf("drawn with font %d, glyph %d", slices.Index(fonts, g.Font), g.ID)
	}
	// Nothing goes wrong with the font whose file is gone.
	f := fonts[1]
	if f.Has('们') || f.Has('A') || f.IsColor() || f.Sfnt() == nil || f.Sfnt().NumGlyphs() != 0 {
		t.Error("a font without its file has something")
	}
	if f.Instance(map[string]float64{"wght": 700}) != f || f.fixedWidth() || f.Family() == "" {
		t.Error("wrong about a font without its file")
	}
	for _, f := range []*Font{f, f.oblique()} {
		alone := NewFace(14, f)
		r := NewRenderer()
		r.Hinting = HintingSlight
		r.DrawLayout(gfx.NewSurface(60, 20), alone.Layout("A们\t🌞 b", Options{MaxWidth: 30}), 0, 0, gfx.RGB(0, 0, 0))
		alone.Metrics()
		GlyphPath(Glyph{Font: f}, 14, 0, 0)
	}
	// With the file back, a new theme has the font.
	if err := os.WriteFile(f.head.path, lettersFont(t, "testdata/dejavu.ttf", han, false), 0o644); err != nil {
		t.Fatal(err)
	}
	if back := loadDejaVu(t, again(c), 400); back[1] == f || !back[1].Has('们') {
		t.Error("the font does not come back with its file")
	}
}

// A font that is replaced while the app runs is of one version: the new one
// where it was not read yet, else the old one until a new Catalog is made.
func TestFontReplaced(t *testing.T) {
	c := lettersCatalog(t, lettersFamily{"Noto Sans CJK SC", lettersOf(t, "zh-cn"), false})
	fonts := loadDejaVu(t, c, 400)
	f := fonts[1]
	replace := func(letters string) {
		t.Helper()
		p := f.head.path
		if err := os.WriteFile(p+".new", lettersFont(t, "testdata/dejavu.ttf", letters, false), 0o644); err != nil {
			t.Fatal(err)
		}
		// Of another time, however coarse the clock is.
		at := time.Now().Add(-time.Duration(len(letters)) * time.Hour)
		if err := os.Chtimes(p+".new", at, at); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p+".new", p); err != nil {
			t.Fatal(err)
		}
	}
	replace("X们")
	if !f.Has('们') || !f.Has('X') || f.Has('国') {
		t.Error("not the file that was there when it was needed")
	}
	if want := f.Sfnt().GlyphIndex('X'); f.glyph('X') != want || want == 0 {
		t.Error("a glyph of another version")
	}
	old := f.Sfnt()
	replace("XYZ")
	if f.Sfnt() != old || !f.Has('们') || f.Has('Y') {
		t.Error("a font that was read changed with its file")
	}
	if n, err := again(c).open(f.head.path, 0, 400); err != nil || n == f || !n.Has('Y') || n.Has('们') {
		t.Errorf("a new Catalog does not have the new file (%v)", err)
	}
	if o, err := c.open(f.head.path, 0, 400); err != nil || o != f {
		t.Errorf("a Catalog changed its font (%v)", err)
	}
}

// A first font that cannot be parsed is passed over as before, though its
// head can be read; as a fallback it has no characters.
func TestDamagedOutlines(t *testing.T) {
	b, err := os.ReadFile("testdata/inter.otf")
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	for i := range int(be.Uint16(b[4:])) {
		if rec := b[12+16*i:]; string(rec[:4]) == "CFF " {
			clear(b[be.Uint32(rec[8:]):][:be.Uint32(rec[12:])])
		}
	}
	if _, err := Parse(b); err == nil {
		t.Fatal("the font can be parsed")
	}
	c := testCatalog(t, "dejavu.ttf")
	p := filepath.Join(t.TempDir(), "bad.otf")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	bad := c.all[0]
	bad.Path, bad.Family = p, "Damaged"
	c.all = append(c.all, bad)
	fonts, err := c.load([]string{"Damaged"}, 400)
	if err != nil || len(fonts) != 1 || fonts[0].head.path == p {
		t.Errorf("%d fonts, %v", len(fonts), err)
	}
	if _, err := again(c).Family("Damaged", 400, false); err == nil {
		t.Error("Family gave no error")
	}
	f, err := again(c).open(p, 0, 400)
	if err != nil {
		t.Fatal(err)
	}
	if f.Has('a') {
		t.Error("a damaged font has characters")
	}
}

// A Font that was not made by this package has nothing.
func TestZeroFont(t *testing.T) {
	f := new(Font)
	if f.Has('a') || f.Has('é') || f.Family() != "" || f.IsColor() || f.Sfnt().NumGlyphs() != 0 {
		t.Error("a zero Font has something")
	}
}

// A head has one bit for each script.
func TestHeadScripts(t *testing.T) {
	if n := len(fallbackScripts); n > 64 {
		t.Errorf("%d scripts do not fit head.apart", n)
	}
}

// The real fonts of this system are in their heads as in their files.
func TestSystemFontHeads(t *testing.T) {
	n := 0
	for _, s := range sysfont.Scan() {
		if n++; n > 200 {
			break
		}
		fi, err := os.Stat(s.Path)
		if err != nil || fi.Size() > 30<<20 {
			continue
		}
		f, err := sharedFont(fontKey{path: s.Path, index: s.Index})
		if err != nil || f.head == nil {
			t.Logf("%s %d: %v", s.Path, s.Index, err)
			continue
		}
		fam, cover, color := f.Family(), f.head.cover, f.mayColor()
		var apart []bool
		for _, sc := range fallbackScripts {
			apart = append(apart, f.tellsApart(sc.letters))
		}
		if f.loaded.Load() != nil {
			continue // another test uses it
		}
		d := f.data()
		if d.err != nil {
			t.Logf("%s %d: %v", s.Path, s.Index, d.err)
			continue
		}
		if fam != d.family || !slices.Equal(cover, d.sf.Coverage()) || d.col != nil && !color {
			t.Errorf("%s %d: head and file differ", s.Path, s.Index)
		}
		for i, sc := range fallbackScripts {
			if tellsApart(d.sf, sc.letters) != apart[i] {
				t.Errorf("%s %d: %s", s.Path, s.Index, sc.lang)
			}
		}
	}
}
