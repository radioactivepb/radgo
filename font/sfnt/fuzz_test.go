package sfnt

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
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
	if _, ok := base["CFF2"]; ok {
		isCFF = true
	}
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
	n := min(f.NumGlyphs(), 64)
	checkGlyphs(t, f, n)
	// Setting up an instance reads fvar, avar, the name table and the
	// variation stores: it must be capped and quick too.
	start := time.Now()
	axes := f.Axes()
	if len(axes) > maxAxes {
		t.Fatalf("%d axes", len(axes))
	}
	// The far corner of the design space, and past it.
	loc := map[string]float64{}
	for i, a := range axes {
		loc[a.Tag] = a.Max
		if i%2 == 1 {
			loc[a.Tag] = a.Min - 1
		}
	}
	inst := f.Instance(loc)
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Fatalf("Axes and Instance took %v", d)
	}
	if len(axes) > 0 {
		checkGlyphs(t, inst, n)
		for g := range n {
			if adv, _ := inst.GlyphAdvance(GlyphID(g)); adv < 0 || adv > 65535 {
				t.Fatalf("glyph %d: advance %d", g, adv)
			}
		}
	}
	if n > 0 {
		f.Subset([]GlyphID{0, GlyphID(n - 1)})
		f.SubsetRenumbered([]GlyphID{0, GlyphID(n / 2)})
	}
}

// checkGlyphs loads the first n glyphs of f and checks their outlines.
func checkGlyphs(t *testing.T, f *Font, n int) {
	var o Outline
	for g := range n {
		start := time.Now()
		if err := f.LoadGlyph(GlyphID(g), &o); err != nil && len(o.Segments) != 0 {
			t.Fatalf("glyph %d: error %v with %d segments", g, err, len(o.Segments))
		}
		if d := time.Since(start); d > testutil.Scale(2*time.Second) {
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
		f.GlyphAdvance(GlyphID(g))
		f.Kern(GlyphID(g), GlyphID(n-1-g))
		f.GlyphCID(GlyphID(g))
	}
}

func FuzzCmap(f *testing.F) { fuzzTable(f, "cmap", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzGlyf(f *testing.F) { fuzzTable(f, "glyf", "dejavu-subset.ttf") }

func FuzzLoca(f *testing.F) { fuzzTable(f, "loca", "dejavu-subset.ttf") }

// FuzzCFF2 and the variation tables: the seeds are the variable
// cff2-vf.otf and the static cantarell-cff2.otf.
func FuzzCFF2(f *testing.F) { fuzzTable(f, "CFF2", "cff2-vf.otf", "cantarell-cff2.otf") }

func FuzzFvar(f *testing.F) { fuzzTable(f, "fvar", "cff2-vf.otf") }

func FuzzAvar(f *testing.F) { fuzzTable(f, "avar", "cff2-vf.otf") }

func FuzzHVAR(f *testing.F) { fuzzTable(f, "HVAR", "cff2-vf.otf") }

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
