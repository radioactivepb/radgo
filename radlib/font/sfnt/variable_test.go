package sfnt

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type varGolden struct {
	Loc     map[string]float64 `json:"loc"`
	Coords  []float64          `json:"coords"`
	Metrics struct {
		Ascent, Descent, LineGap, XHeight, CapHeight int
	} `json:"metrics"`
	Glyphs []struct {
		Adv       int     `json:"adv"`
		AdvNoHVAR int     `json:"advNoHVAR"`
		Segs      [][]any `json:"segs"`
	} `json:"glyphs"`
}

func loadVarGolden(t *testing.T) map[string][]varGolden {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "variable.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	g := map[string][]varGolden{}
	for k, v := range raw {
		if !strings.HasSuffix(k, ".ttf") {
			continue
		}
		var cases []varGolden
		if err := json.Unmarshal(v, &cases); err != nil {
			t.Fatal(err)
		}
		g[k] = cases
	}
	return g
}

// TestAvar2 checks normalization through an avar version 2 table
// (fontTools-built, testdata/gen_variable.py) against HarfBuzz.
func TestAvar2(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "variable.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Avar2 struct {
			Table string
			Cases []struct {
				Loc    map[string]float64
				Coords []float64
			}
		}
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	avar, err := hex.DecodeString(g.Avar2.Table)
	if err != nil {
		t.Fatal(err)
	}
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	tables["avar"] = avar
	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range g.Avar2.Cases {
		got := f.Instance(c.Loc).NormalizedCoords()
		if got == nil {
			got = make([]float64, len(c.Coords))
		}
		if !slices.Equal(got, c.Coords) {
			t.Errorf("%v: coords %v, want %v", c.Loc, got, c.Coords)
		}
	}
}

// withoutTable returns the font file name with table t removed.
func withoutTable(t *testing.T, name, table string) *Font {
	t.Helper()
	tables := fontTables(t, name)
	delete(tables, table)
	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestVariableGolden checks instances of two variable fonts against
// HarfBuzz (testdata/gen_variable.py): normalized coordinates (fvar and
// avar), every glyph's outline (gvar with IUP, composites, phantom
// points), advances from HVAR and, with HVAR removed, from phantom
// points, and MVAR metrics.
func TestVariableGolden(t *testing.T) {
	for name, cases := range loadVarGolden(t) {
		base := loadFont(t, name, 0)
		noHVAR := withoutTable(t, name, "HVAR")
		if base.Axes() == nil {
			t.Fatalf("%s: not variable", name)
		}
		var o Outline
		for _, c := range cases {
			f := base.Instance(c.Loc)
			fn := noHVAR.Instance(c.Loc)
			nc := f.NormalizedCoords()
			for i, want := range c.Coords {
				var got float64
				if nc != nil {
					got = nc[i]
				}
				if got != want {
					t.Errorf("%s %v: coord %d = %v, want %v", name, c.Loc, i, got, want)
				}
			}
			m := f.Metrics()
			got := [5]int{m.Ascent, m.Descent, m.LineGap, m.XHeight, m.CapHeight}
			want := [5]int{c.Metrics.Ascent, c.Metrics.Descent, c.Metrics.LineGap, c.Metrics.XHeight, c.Metrics.CapHeight}
			if got != want {
				t.Errorf("%s %v: metrics %v, want %v", name, c.Loc, got, want)
			}
			for g, gg := range c.Glyphs {
				if adv := f.AdvanceWidth(GlyphID(g)); adv != gg.Adv {
					t.Errorf("%s %v glyph %d: advance %d, want %d", name, c.Loc, g, adv, gg.Adv)
				}
				if adv, _ := f.GlyphAdvance(GlyphID(g)); adv != gg.Adv {
					t.Errorf("%s %v glyph %d: GlyphAdvance %d, want %d", name, c.Loc, g, adv, gg.Adv)
				}
				if adv := fn.AdvanceWidth(GlyphID(g)); adv != gg.AdvNoHVAR {
					t.Errorf("%s %v glyph %d: advance without HVAR %d, want %d", name, c.Loc, g, adv, gg.AdvNoHVAR)
				}
				if err := f.LoadGlyph(GlyphID(g), &o); err != nil {
					t.Fatalf("%s %v glyph %d: %v", name, c.Loc, g, err)
				}
				if !sameSegs(o.Segments, gg.Segs) {
					t.Errorf("%s %v glyph %d:\n got %v\nwant %v", name, c.Loc, g, o.Segments, gg.Segs)
				}
			}
		}
	}
}

// sameSegs compares an outline with HarfBuzz's segments, given as an op
// letter followed by flattened points rounded to 1/1000 unit. HarfBuzz
// closes each contour with a line back to its start where sfnt leaves
// it implicit; those lines are dropped first.
func sameSegs(got []Segment, want [][]any) bool {
	var w2 [][]any
	var start []any
	for i, w := range want {
		if w[0] == "M" {
			start = w
		}
		last := i+1 == len(want) || want[i+1][0] == "M"
		if last && w[0] == "L" && w[1] == start[1] && w[2] == start[2] {
			continue
		}
		w2 = append(w2, w)
	}
	want = w2
	if len(got) != len(want) {
		return false
	}
	ops := map[string]Op{"M": MoveTo, "L": LineTo, "Q": QuadTo, "C": CubicTo}
	for i, w := range want {
		if ops[w[0].(string)] != got[i].Op {
			return false
		}
		for k := 1; k < len(w); k++ {
			p := got[i].Args[(k-1)/2]
			v := float64(p.X)
			if k%2 == 0 {
				v = float64(p.Y)
			}
			if math.Abs(v-w[k].(float64)) > 2e-3 {
				return false
			}
		}
	}
	return true
}

// TestVariableInstancer compares an instance with the static font that
// fontTools' instancer cuts at the same place. The instancer rounds every
// point to whole units, so points may differ by up to one unit.
func TestVariableInstancer(t *testing.T) {
	f := loadFont(t, "notosansmono-vf-subset.ttf", 0).Instance(map[string]float64{"wght": 700, "wdth": 80})
	s := loadFont(t, "notosansmono-vf-w700-wd80.ttf", 0)
	if s.Axes() != nil {
		t.Fatal("instancer output is variable")
	}
	var a, b Outline
	for g := range f.NumGlyphs() {
		fa, fl := f.GlyphAdvance(GlyphID(g))
		sa, sl := s.GlyphAdvance(GlyphID(g))
		if fa != sa || abs(fl-sl) > 1 {
			t.Errorf("glyph %d: advance, lsb %d, %d; static %d, %d", g, fa, fl, sa, sl)
		}
		if err := f.LoadGlyph(GlyphID(g), &a); err != nil {
			t.Fatal(err)
		}
		if err := s.LoadGlyph(GlyphID(g), &b); err != nil {
			t.Fatal(err)
		}
		if len(a.Segments) != len(b.Segments) {
			t.Errorf("glyph %d: %d segments; static %d", g, len(a.Segments), len(b.Segments))
			continue
		}
		for i := range a.Segments {
			for k := range 3 {
				p, q := a.Segments[i].Args[k], b.Segments[i].Args[k]
				if math.Abs(float64(p.X-q.X)) > 1 || math.Abs(float64(p.Y-q.Y)) > 1 {
					t.Errorf("glyph %d segment %d: %v; static %v", g, i, a.Segments[i], b.Segments[i])
				}
			}
		}
	}
	if fs, ss := f.Style(), s.Style(); fs.Weight != ss.Weight || fs.Weight != 700 {
		t.Errorf("weight %d; static %d", fs.Weight, ss.Weight)
	}
	fm, sm := f.Metrics(), s.Metrics()
	if fm.XHeight != sm.XHeight || fm.Ascent != sm.Ascent {
		t.Errorf("metrics %+v; static %+v", fm, sm)
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func TestAxesAndInstances(t *testing.T) {
	f := loadFont(t, "notosansmono-vf-subset.ttf", 0)
	axes := f.Axes()
	if len(axes) != 2 || axes[0].Tag != "wght" || axes[0].Min != 100 || axes[0].Default != 400 || axes[0].Max != 900 ||
		axes[1].Tag != "wdth" || axes[1].Min != 62.5 || axes[1].Max != 100 {
		t.Fatalf("axes %+v", axes)
	}
	if axes[0].Name != "Weight" {
		t.Errorf("axis name %q", axes[0].Name)
	}
	b := f.Instance(map[string]float64{"wght": 700})
	if b.Style().Weight != 700 || b.Style().Italic {
		t.Errorf("bold style %+v", b.Style())
	}
	// Clamping, unknown tags, NaN ignored.
	c := f.Instance(map[string]float64{"wght": 50, "wdth": math.NaN(), "XXXX": 1})
	if nc := c.NormalizedCoords(); len(nc) != 2 || nc[0] != -1 || nc[1] != 0 {
		t.Errorf("clamped coordinates %v", nc)
	}
	if nc := f.Instance(map[string]float64{"wdth": 1e9, "wght": math.Inf(1)}).NormalizedCoords(); len(nc) != 2 || nc[0] != 1 || nc[1] != 0 {
		t.Errorf("clamped coordinates %v", nc)
	}
	// The default instance draws exactly as the font does, also when
	// asked for from an instance, and reports the tables' style.
	d := b.Instance(nil)
	if d.NormalizedCoords() != nil || f.NormalizedCoords() != nil || d.inst != nil {
		t.Error("default instance has coordinates")
	}
	if d.Style() != f.Style() || f.Instance(map[string]float64{"wght": 400}).Style() != f.Style() {
		t.Errorf("default style %+v, font %+v", d.Style(), f.Style())
	}
	s := loadFont(t, "dejavu-subset.ttf", 0)
	if s.Axes() != nil || s.NormalizedCoords() != nil {
		t.Error("static font has variations")
	}
	if si := s.Instance(map[string]float64{"wght": 700}); si.Style() != s.Style() || si.NormalizedCoords() != nil {
		t.Error("instance of a static font differs")
	}
}

// TestVariableNoAlloc checks that loading glyphs of an instance into a
// reused Outline does not allocate once the buffers have grown.
func TestVariableNoAlloc(t *testing.T) {
	f := loadFont(t, "notosansmono-vf-subset.ttf", 0).Instance(map[string]float64{"wght": 650, "wdth": 80})
	var o Outline
	for g := range f.NumGlyphs() {
		f.LoadGlyph(GlyphID(g), &o)
	}
	n := testing.AllocsPerRun(20, func() {
		for g := range f.NumGlyphs() {
			f.LoadGlyph(GlyphID(g), &o)
			f.AdvanceWidth(GlyphID(g))
		}
	})
	if n != 0 {
		t.Errorf("%v allocations per run", n)
	}
}

func BenchmarkLoadGlyphVariable(b *testing.B) {
	base := loadFont(b, "notosansmono-vf-subset.ttf", 0)
	for _, bc := range []struct {
		name string
		f    *Font
	}{{"default", base}, {"instance", base.Instance(map[string]float64{"wght": 650, "wdth": 80})}} {
		b.Run(bc.name, func(b *testing.B) {
			var o Outline
			n := bc.f.NumGlyphs()
			for i := 0; b.Loop(); i++ {
				bc.f.LoadGlyph(GlyphID(i%n), &o)
			}
		})
	}
}

// TestGvarWorkLimit builds a glyph of 60,000 points with 300 gvar tuples
// that each move every point: LoadGlyph must stop at maxGvarWork with an
// error instead of applying 18 million deltas.
func TestGvarWorkLimit(t *testing.T) {
	const nPts, nTuples = 60000, 300
	be := binary.BigEndian
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	numGlyphs := int(be.Uint16(tables["maxp"][4:]))

	glyph := be.AppendUint16(nil, 1) // one contour
	glyph = append(glyph, make([]byte, 8)...)
	glyph = be.AppendUint16(glyph, nPts-1)
	glyph = be.AppendUint16(glyph, 0) // no instructions
	const fl = flagOnCurve | flagRepeat | flagXSame | flagYSame
	for left := nPts; left > 0; left -= 256 {
		glyph = append(glyph, fl, byte(min(left, 256)-1))
	}
	glyph = append(glyph, make([]byte, nPts)...) // sfnt wants a byte per point
	loca := make([]byte, 4*(numGlyphs+1))
	for i := 1; i <= numGlyphs; i++ {
		be.PutUint32(loca[4*i:], uint32(len(glyph)))
	}
	tables["glyf"], tables["loca"] = glyph, loca
	be.PutUint16(tables["head"][50:], 1)

	n := nPts + 4
	var deltas []byte // n zero deltas, 64 to a run
	for left := n; left > 0; left -= 64 {
		deltas = append(deltas, 0x80|byte(min(left, 64)-1))
	}
	gd := be.AppendUint16(nil, gvarSharedPoints|nTuples)
	gd = be.AppendUint16(gd, uint16(4+8*nTuples))
	for range nTuples {
		gd = be.AppendUint16(gd, uint16(2*len(deltas)))
		gd = be.AppendUint16(gd, tupleEmbedded)
		gd = be.AppendUint16(gd, 1<<14) // peak at wght max
		gd = be.AppendUint16(gd, 0)
	}
	gd = append(gd, 0) // shared points: all
	for range nTuples {
		gd = append(append(gd, deltas...), deltas...)
	}
	offs := 4 * (numGlyphs + 1)
	gvar := be.AppendUint16(nil, 1)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint16(gvar, 2)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint32(gvar, uint32(20+offs))
	gvar = be.AppendUint16(gvar, uint16(numGlyphs))
	gvar = be.AppendUint16(gvar, 1)
	gvar = be.AppendUint32(gvar, uint32(20+offs))
	gvar = be.AppendUint32(gvar, 0)
	for i := 1; i <= numGlyphs; i++ {
		gvar = be.AppendUint32(gvar, uint32(len(gd)))
	}
	tables["gvar"] = append(gvar, gd...)

	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	var o Outline
	if err := f.LoadGlyph(0, &o); err != nil {
		t.Fatalf("default instance: %v", err)
	}
	start := time.Now()
	err = f.Instance(map[string]float64{"wght": 900}).LoadGlyph(0, &o)
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "too large") || len(o.Segments) != 0 {
		t.Fatalf("err %v, %d segments", err, len(o.Segments))
	}
	if d := time.Since(start); d > testutil.Scale(200*time.Millisecond) { // a few ms
		t.Errorf("took %v", d)
	}
}

// TestRoundfHalfUp checks that roundf rounds halves toward +infinity as
// HarfBuzz's does (hb-algs.hh), not away from zero.
func TestRoundfHalfUp(t *testing.T) {
	for _, tc := range [][2]float32{{-22.5, -22}, {22.5, 23}, {-0.5, 0}, {0.5, 1}, {-1.5, -1}, {-22.51, -23}, {2.49, 2}} {
		if got := roundf(tc[0]); got != tc[1] {
			t.Errorf("roundf(%v) = %v, want %v", tc[0], got, tc[1])
		}
	}
}
