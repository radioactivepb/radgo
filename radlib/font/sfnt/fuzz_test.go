package sfnt

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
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
	return splitTables(b)
}

// splitTables splits a font file into its tables.
func splitTables(b []byte) map[string][]byte {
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
	fuzzBase(f, table, base)
}

// fuzzBase fuzzes one table of the font made of base's tables.
func fuzzBase(f *testing.F, table string, base map[string][]byte) {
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
	if info, _, err := ReadInfo(bytes.NewReader(b), 0); err == nil && (info.MaxWeight != 0 || info.MinWeight != 0) {
		if w := info.Style.Weight; !info.Variable || info.MinWeight < 1 || info.MinWeight > w || w > info.MaxWeight || info.MaxWeight > 1000 {
			t.Fatalf("weight %d with a range of %d to %d, variable %v", w, info.MinWeight, info.MaxWeight, info.Variable)
		}
	}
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
	if ni := f.NamedInstances(); len(ni) > maxNamedInstances || (ni != nil && axes == nil) {
		t.Fatalf("%d named instances, %d axes", len(ni), len(axes))
	} else {
		for _, in := range ni {
			if len([]rune(in.Name)) > maxInstanceName || len([]rune(in.PostScriptName)) > maxInstanceName {
				t.Fatalf("instance names of %d and %d characters", len([]rune(in.Name)), len([]rune(in.PostScriptName)))
			}
		}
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
		// The near corner too, so that gvar, HVAR and MVAR are
		// evaluated on both sides of every axis.
		low := map[string]float64{}
		for _, a := range axes {
			if math.IsNaN(a.Min) || a.Min > a.Default || a.Default > a.Max {
				t.Fatalf("axis %+v", a)
			}
			low[a.Tag] = a.Min
		}
		for _, in := range []*Font{inst, f.Instance(low)} {
			checkInstance(t, in, n)
		}
	}
	if n > 0 {
		f.Subset([]GlyphID{0, GlyphID(n - 1)})
		f.SubsetRenumbered([]GlyphID{0, GlyphID(n / 2)})
	}
}

// checkInstance checks a variable font's instance: its coordinates, its
// glyphs, and its advances and metrics, which must stay in the ranges
// of the tables they vary.
func checkInstance(t *testing.T, in *Font, n int) {
	for _, c := range in.NormalizedCoords() {
		if c < -1 || c > 1 || c*16384 != math.Trunc(c*16384) {
			t.Fatalf("coordinate %v", c)
		}
	}
	checkGlyphs(t, in, n)
	for g := range n {
		adv, lsb := in.GlyphAdvance(GlyphID(g))
		if adv < 0 || adv > 65535 || lsb < -32768 || lsb > 32767 {
			t.Fatalf("glyph %d: advance %d, lsb %d", g, adv, lsb)
		}
		if w := in.AdvanceWidth(GlyphID(g)); w != adv {
			t.Fatalf("glyph %d: AdvanceWidth %d, GlyphAdvance %d", g, w, adv)
		}
	}
	m := in.Metrics()
	for _, v := range []int{m.Ascent, m.Descent, m.LineGap, m.XHeight, m.CapHeight} {
		if v < -32768 || v > 32767 {
			t.Fatalf("metrics %+v", m)
		}
	}
	if s := in.Style(); s.Weight < 1 || s.Weight > 1000 {
		t.Fatalf("style %+v", s)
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
		// The glyf, gvar and CFF budgets keep a glyph to a few ms.
		if d := time.Since(start); d > testutil.Scale(500*time.Millisecond) {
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
}

func FuzzCmap(f *testing.F) { fuzzTable(f, "cmap", "dejavu-subset.ttf", "inter-subset.otf") }

func FuzzGlyf(f *testing.F) { fuzzTable(f, "glyf", "dejavu-subset.ttf") }

func FuzzLoca(f *testing.F) { fuzzTable(f, "loca", "dejavu-subset.ttf") }

// FuzzCFF2 and the variation tables: the seeds are the variable
// cff2-vf.otf and the static cantarell-cff2.otf.
func FuzzCFF2(f *testing.F) { fuzzTable(f, "CFF2", "cff2-vf.otf", "cantarell-cff2.otf") }

func FuzzFvarCFF2(f *testing.F) { fuzzTable(f, "fvar", "cff2-vf.otf") }

func FuzzAvarCFF2(f *testing.F) { fuzzTable(f, "avar", "cff2-vf.otf") }

func FuzzHVARCFF2(f *testing.F) { fuzzTable(f, "HVAR", "cff2-vf.otf") }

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

// FuzzAvar also starts from the avar version 2 table of TestAvar2.
func FuzzAvar(f *testing.F) {
	b, err := os.ReadFile(filepath.Join("testdata", "variable.golden.json"))
	if err != nil {
		f.Fatal(err)
	}
	var g struct{ Avar2 struct{ Table string } }
	if err := json.Unmarshal(b, &g); err != nil {
		f.Fatal(err)
	}
	avar2, err := hex.DecodeString(g.Avar2.Table)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(avar2)
	fuzzTable(f, "avar", varSeeds...)
}

func FuzzGvar(f *testing.F) { fuzzTable(f, "gvar", varSeeds...) }

// FuzzGvarNoHVAR fuzzes gvar in a font without HVAR, where advances come
// from the varied phantom points.
func FuzzGvarNoHVAR(f *testing.F) {
	base := fontTables(f, varSeeds[0])
	delete(base, "HVAR")
	for _, s := range varSeeds {
		f.Add(fontTables(f, s)["gvar"])
	}
	fuzzBase(f, "gvar", base)
}

func FuzzHVAR(f *testing.F) { fuzzTable(f, "HVAR", varSeeds...) }

func FuzzMVAR(f *testing.F) { fuzzTable(f, "MVAR", varSeeds...) }

var varSeeds = []string{"notosansmono-vf-subset.ttf", "jetbrainsmono-vf-subset.ttf"}
