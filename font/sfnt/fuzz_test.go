package sfnt

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Table-level fuzz targets. FuzzParse mutates whole fonts, so most of its
// inputs fail the table directory; these replace one table of a good font
// with the fuzzer's bytes, which reaches each table parser directly.
//
//	go test -run '^$' -fuzz '^FuzzCmap$' -fuzztime 1m

// fontTables splits a test font into its tables.
func fontTables(t testing.TB, name string) map[string][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	d := data(b)
	out := map[string][]byte{}
	for i := range int(d.u16(4)) {
		rec := 12 + 16*i
		out[tagString(d.u32(rec))] = d.slice(int(d.u32(rec+8)), int(d.u32(rec+12)))
	}
	return out
}

// fuzzTable fuzzes one table: the input replaces it in the first seed
// font, and the same table of every seed font is a seed input.
func fuzzTable(f *testing.F, table string, seeds ...string) {
	base := fontTables(f, seeds[0])
	for _, s := range seeds {
		if t := fontTables(f, s)[table]; t != nil {
			f.Add(t)
		}
	}
	_, isCFF := base["CFF "]
	f.Fuzz(func(t *testing.T, b []byte) {
		tables := map[string][]byte{}
		for k, v := range base {
			tables[k] = v
		}
		tables[table] = b
		checkFont(t, assemble(tables, isCFF))
	})
}

// checkFont exercises every entry point of a font and checks what must
// hold for any input: no panic, glyphs from GlyphIndex exist, outlines
// are finite and small, and no glyph takes long.
func checkFont(t *testing.T, b []byte) {
	ReadInfo(bytes.NewReader(b), 0)
	f, err := Parse(b)
	if err != nil {
		return
	}
	f.Metrics()
	f.Style()
	for _, id := range []NameID{NameFamily, NameSubfamily, NameFull, NamePostScript, NameTypographicFamily} {
		f.Name(id)
	}
	for _, r := range []rune{0, ' ', 'A', 'V', 'a', 'é', '€', 'ﬁ', 0xF041, 0xFFFF, 0x1F600, 0x10FFFF, -1} {
		if g := f.GlyphIndex(r); int(g) >= f.NumGlyphs() && g != 0 {
			t.Fatalf("GlyphIndex(%U) = %d of %d glyphs", r, g, f.NumGlyphs())
		}
	}
	checkGlyphs(t, f)
	if f.IsVariable() {
		checkInstances(t, f)
	}
}

// checkInstances exercises a variable font at its axis extremes and its
// named instances.
func checkInstances(t *testing.T, f *Font) {
	axes := f.Axes()
	var lo, hi []Variation
	for _, a := range axes {
		if math.IsNaN(a.Min) || a.Min > a.Default || a.Default > a.Max {
			t.Fatalf("axis %+v", a)
		}
		lo = append(lo, Variation{a.Tag, a.Min})
		hi = append(hi, Variation{a.Tag, a.Max})
	}
	insts := [][]Variation{lo, hi}
	for i, ni := range f.NamedInstances() {
		if i < 4 {
			insts = append(insts, ni.Variations)
		}
	}
	for _, vs := range insts {
		v := f.Instance(vs...)
		for _, c := range v.NormalizedCoords() {
			if c < -1 || c > 1 {
				t.Fatalf("coordinate %v", c)
			}
		}
		v.Variations()
		checkGlyphs(t, v)
	}
}

// checkGlyphs loads the first glyphs of f and checks their outlines.
func checkGlyphs(t *testing.T, f *Font) {
	var o Outline
	n := min(f.NumGlyphs(), 64)
	for g := range n {
		start := time.Now()
		if err := f.LoadGlyph(GlyphID(g), &o); err != nil && len(o.Segments) != 0 {
			t.Fatalf("glyph %d: error %v with %d segments", g, err, len(o.Segments))
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("glyph %d took %v", g, d)
		}
		if len(o.Segments) > maxGlyfSegments+1<<16 {
			t.Fatalf("glyph %d: %d segments", g, len(o.Segments))
		}
		for _, s := range o.Segments {
			for _, p := range s.Args {
				if math.IsInf(float64(p.X), 0) || math.IsNaN(float64(p.X)) || math.IsInf(float64(p.Y), 0) || math.IsNaN(float64(p.Y)) {
					t.Fatalf("glyph %d: point %v", g, p)
				}
			}
		}
		o.Area()
		o.Bounds()
		if adv, _ := f.GlyphAdvance(GlyphID(g)); adv < 0 || adv != f.AdvanceWidth(GlyphID(g)) {
			t.Fatalf("glyph %d: advance %d, AdvanceWidth %d", g, adv, f.AdvanceWidth(GlyphID(g)))
		}
		f.Kern(GlyphID(g), GlyphID(n-1-g))
		f.GlyphCID(GlyphID(g))
	}
	f.Metrics()
	f.Style()
	if n > 0 {
		f.Subset([]GlyphID{0, GlyphID(n - 1)})
		f.SubsetRenumbered([]GlyphID{0, GlyphID(n / 2)})
	}
}

func FuzzCmap(f *testing.F) { fuzzTable(f, "cmap", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzGlyf(f *testing.F) { fuzzTable(f, "glyf", "dejavu-subset.ttf") }

func FuzzLoca(f *testing.F) { fuzzTable(f, "loca", "dejavu-subset.ttf") }

func FuzzCFF(f *testing.F) {
	fuzzTable(f, "CFF ", "cantarell-subset.otf", "inter-subset.otf", "seac.otf")
}

func FuzzHmtx(f *testing.F) { fuzzTable(f, "hmtx", "dejavu-subset.ttf") }

func FuzzHhea(f *testing.F) { fuzzTable(f, "hhea", "dejavu-subset.ttf") }

func FuzzHead(f *testing.F) { fuzzTable(f, "head", "dejavu-subset.ttf") }

func FuzzKern(f *testing.F) { fuzzTable(f, "kern", "dejavu-kern.ttf") }

func FuzzGPOSKern(f *testing.F) { fuzzTable(f, "GPOS", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzName(f *testing.F) { fuzzTable(f, "name", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzOS2(f *testing.F) { fuzzTable(f, "OS/2", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzPost(f *testing.F) { fuzzTable(f, "post", "dejavu-subset.ttf") }

// FuzzComposite fuzzes the glyf table of composite.ttf, whose glyphs are
// all composites of the kinds that are easy to get wrong.
func FuzzComposite(f *testing.F) { fuzzTable(f, "glyf", "composite.ttf") }

// The variation tables, each replaced in both variable test fonts' seed
// font (Noto Sans Mono, two axes, with avar, HVAR and MVAR).
func FuzzFvar(f *testing.F) { fuzzTable(f, "fvar", varSeeds...) }

func FuzzAvar(f *testing.F) { fuzzTable(f, "avar", varSeeds...) }

func FuzzGvar(f *testing.F) { fuzzTable(f, "gvar", varSeeds...) }

func FuzzHVAR(f *testing.F) { fuzzTable(f, "HVAR", varSeeds...) }

func FuzzMVAR(f *testing.F) { fuzzTable(f, "MVAR", varSeeds...) }

var varSeeds = []string{"notosansmono-vf-subset.ttf", "jetbrainsmono-vf-subset.ttf"}
