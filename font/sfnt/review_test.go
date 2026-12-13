package sfnt

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A contour with no on-curve point starts halfway between its first two
// points, and every point is the control of exactly one curve.
func TestContourAllOffCurve(t *testing.T) {
	pts := []glyfPoint{{x: 2, y: 0}, {x: 0, y: 2}, {x: -2, y: 0}, {x: 0, y: -2}}
	var o Outline
	contour(pts, &o, identityXform)
	want := []Segment{
		{Op: MoveTo, Args: [3]Point{{1, 1}}},
		{Op: QuadTo, Args: [3]Point{{0, 2}, {-1, 1}}},
		{Op: QuadTo, Args: [3]Point{{-2, 0}, {-1, -1}}},
		{Op: QuadTo, Args: [3]Point{{0, -2}, {1, -1}}},
		{Op: QuadTo, Args: [3]Point{{2, 0}, {1, 1}}},
	}
	if len(o.Segments) != len(want) {
		t.Fatalf("got %d segments, want %d: %v", len(o.Segments), len(want), o.Segments)
	}
	for i, s := range o.Segments {
		if s != want[i] {
			t.Errorf("segment %d = %v, want %v", i, s, want[i])
		}
	}
	// The inner square of midpoints (area 4) plus four parabolic caps of
	// 2/3 each.
	if a := math.Abs(o.Area()); math.Abs(a-20.0/3) > 1e-6 {
		t.Errorf("area = %v, want 20/3", a)
	}
}

// A TrueType outline sits at the left side bearing from hmtx, not at the
// xMin stored in its glyph header, when the two disagree.
func TestGlyfLeftSideBearing(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	g := f.GlyphIndex('A')
	var o Outline
	if err := f.LoadGlyph(g, &o); err != nil {
		t.Fatal(err)
	}
	x0, y0, x1, y1 := o.Bounds()
	_, lsb := f.GlyphAdvance(g)
	if float32(lsb) != x0 {
		t.Fatalf("test font: lsb %d differs from xMin %v already", lsb, x0)
	}

	// Table aliases the font data, so this edits the parsed font.
	hmtx := f.Table("hmtx")
	binary.BigEndian.PutUint16(hmtx[4*int(g)+2:], uint16(int16(lsb+25)))
	o.Segments = o.Segments[:0]
	if err := f.LoadGlyph(g, &o); err != nil {
		t.Fatal(err)
	}
	sx0, sy0, sx1, sy1 := o.Bounds()
	if sx0 != x0+25 || sx1 != x1+25 || sy0 != y0 || sy1 != y1 {
		t.Errorf("bounds = [%v %v %v %v], want [%v %v %v %v]", sx0, sy0, sx1, sy1, x0+25, y0, x1+25, y1)
	}
}

// Format 12 can name glyph IDs past 16 bits; those are not glyphs.
func TestCmap12LargeGlyphID(t *testing.T) {
	sub := make(data, 16+12)
	binary.BigEndian.PutUint16(sub[0:], 12)
	binary.BigEndian.PutUint32(sub[12:], 1)
	binary.BigEndian.PutUint32(sub[16:], 0x20)
	binary.BigEndian.PutUint32(sub[20:], 0x30)
	binary.BigEndian.PutUint32(sub[24:], 0xfffe)
	c := cmapTable{sub: sub, format: 12}
	for r, want := range map[rune]GlyphID{0x20: 0xfffe, 0x21: 0xffff, 0x22: 0, 0x30: 0, 0x31: 0} {
		if got := c.lookup(r); got != want {
			t.Errorf("U+%04X = %d, want %d", r, got, want)
		}
	}
}

// Composite glyphs that each repeat the one below them expand
// exponentially; loading must give up quickly instead of doing the work.
func TestCompositeBomb(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	// Build a private glyf/loca pair: glyph 0 is a triangle, and glyph
	// k > 0 is 64 copies of glyph k-1.
	const levels, copies = 8, 64
	tri := []byte{0, 1, 0, 0, 0, 0, 0, 10, 0, 10, // header: 1 contour, bbox
		0, 2, // endPts
		0, 0, // no instructions
		0x37, 0x37, 0x37, // flags: on-curve, short x and y, positive
		0, 10, 0, // x deltas
		0, 0, 10} // y deltas
	for len(tri)%4 != 0 {
		tri = append(tri, 0)
	}
	comp := []byte{0xff, 0xff, 0, 0, 0, 0, 0, 10, 0, 10}
	glyf := append([]byte(nil), tri...)
	loca := []uint32{0, uint32(len(glyf))}
	for k := 1; k <= levels; k++ {
		for i := 0; i < copies; i++ {
			flags := uint16(compArgsXY)
			if i < copies-1 {
				flags |= compMore
			}
			if i == 0 {
				glyf = append(glyf, comp...)
			}
			glyf = binary.BigEndian.AppendUint16(glyf, flags)
			glyf = binary.BigEndian.AppendUint16(glyf, uint16(k-1))
			glyf = append(glyf, byte(i), 0)
		}
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		loca = append(loca, uint32(len(glyf)))
	}
	var locaBytes []byte
	for _, v := range loca {
		locaBytes = binary.BigEndian.AppendUint32(locaBytes, v)
	}
	f.glyf, f.loca, f.locaLong, f.numGlyphs = glyf, locaBytes, true, levels+1

	var o Outline
	if err := f.LoadGlyph(0, &o); err != nil || len(o.Segments) != 3 {
		t.Fatalf("triangle: %v, %d segments", err, len(o.Segments))
	}
	if err := f.LoadGlyph(1, &o); err != nil || len(o.Segments) != 3*copies {
		t.Fatalf("one level: %v, %d segments", err, len(o.Segments))
	}
	if err := f.LoadGlyph(levels, &o); !errors.Is(err, ErrMalformed) {
		t.Fatalf("bomb: err = %v, want ErrMalformed", err)
	}
}

// Inter's FontMatrix is 0.00048828, its 1/2048 rounded to a short
// decimal. Outlines must come out in exact font units, as FreeType and
// HarfBuzz draw them, not scaled by 0.9999974.
func TestCFFFontMatrixNearIdentity(t *testing.T) {
	f := loadFont(t, "inter-subset.otf", 0)
	var o Outline
	for g := 0; g < f.NumGlyphs(); g++ {
		if err := f.LoadGlyph(GlyphID(g), &o); err != nil {
			t.Fatal(err)
		}
		for _, s := range o.Segments {
			for _, p := range s.Args {
				if p.X != float32(math.Round(float64(p.X))) || p.Y != float32(math.Round(float64(p.Y))) {
					t.Fatalf("glyph %d: point %v is not in font units", g, p)
				}
			}
		}
	}
	for _, tc := range []struct {
		m    []float64
		upem int
		want float32
	}{
		{[]float64{0.001, 0, 0, 0.001, 0, 0}, 1000, 0},
		{[]float64{0.00048828, 0, 0, 0.00048828, 0, 0}, 2048, 0},
		{[]float64{0.001, 0, 0, 0.001, 0, 0}, 2048, 2.048},
		{[]float64{1e300, 0, 0, 1e300, 0, 0}, 1000, 0},
		{[]float64{math.NaN(), 0, 0, 1, 0, 0}, 1000, 0},
		{[]float64{1e-300, 0, 0, 1e-300, 0, 0}, 1000, 0},
		{nil, 1000, 0},
	} {
		if got := fontMatrixScale(tc.m, tc.upem); got != tc.want {
			t.Errorf("fontMatrixScale(%v, %d) = %v, want %v", tc.m, tc.upem, got, tc.want)
		}
	}
}

// testdata/composite.ttf holds composite glyphs that the installed fonts
// rarely use: USE_MY_METRICS, point-matched components, a glyph that
// contains itself, a component outside the font and a cut-off record.
// The golden outlines come from HarfBuzz (gen_composite.py).
func TestCompositeGolden(t *testing.T) {
	checkOutlineGolden(t, "composite.ttf", "composite.golden.json")
}

// testdata/seac.otf has CFF glyphs that use endchar as seac (an accented
// character made of two Standard Encoding glyphs) and dotsection. The
// golden outlines come from HarfBuzz (gen_seac.py); where HarfBuzz draws
// nothing, an error is fine too.
func TestSeacGolden(t *testing.T) {
	checkOutlineGolden(t, "seac.otf", "seac.golden.json")
}

func checkOutlineGolden(t *testing.T, font, golden string) {
	b, err := os.ReadFile(filepath.Join("testdata", golden))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]struct {
		GID    int       `json:"gid"`
		Area   float64   `json:"area"`
		Bounds []float32 `json:"bounds"`
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	f := loadFont(t, font, 0)
	var o Outline
	for name, g := range want {
		err := f.LoadGlyph(GlyphID(g.GID), &o)
		if g.Bounds == nil {
			if len(o.Segments) != 0 {
				t.Errorf("%s: %d segments, want none", name, len(o.Segments))
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		x0, y0, x1, y1 := o.Bounds()
		if got := []float32{x0, y0, x1, y1}; !slices.Equal(got, g.Bounds) {
			t.Errorf("%s: bounds %v, want %v", name, got, g.Bounds)
		}
		if a := o.Area(); math.Abs(math.Abs(a)-math.Abs(g.Area)) > 1e-6 {
			t.Errorf("%s: area %v, want %v", name, a, g.Area)
		}
	}
}

// A subset keeps the base and accent glyphs a seac glyph draws.
func TestSubsetSeac(t *testing.T) {
	f := loadFont(t, "seac.otf", 0)
	g := f.GlyphIndex('D') // Agrave
	var want, got Outline
	if err := f.LoadGlyph(g, &want); err != nil || len(want.Segments) == 0 {
		t.Fatalf("Agrave: %v, %d segments", err, len(want.Segments))
	}
	check := func(name string, b []byte, ng GlyphID) {
		t.Helper()
		sf, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := sf.LoadGlyph(ng, &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got.Segments, want.Segments) {
			t.Errorf("%s: outline %v, want %v", name, got.Segments, want.Segments)
		}
	}
	b, err := f.Subset([]GlyphID{g})
	if err != nil {
		t.Fatal(err)
	}
	check("Subset", b, g)
	b, order, err := f.SubsetRenumbered([]GlyphID{0, g})
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 4 {
		t.Errorf("order %v, want .notdef, Agrave, A, grave", order)
	}
	check("SubsetRenumbered", b, 1)
}

// The charstring arithmetic operators can overflow float32; a glyph whose
// points are infinite or NaN is malformed rather than drawn.
func TestCharstringOverflow(t *testing.T) {
	// 32767 (dup mul)x4 0 rmoveto 10 10 rlineto endchar: 32767^16 is far
	// past float32.
	big := []byte{28, 0x7f, 0xff}
	cs := append([]byte{}, big...)
	for range 4 {
		cs = append(cs, 12, 27, 12, 24) // dup mul
	}
	cs = append(cs, 139, 21, 149, 149, 5, 14)
	nan := append([]byte{}, big...)
	for range 4 {
		nan = append(nan, 12, 27, 12, 24)
	}
	nan = append(nan, 12, 27, 12, 14, 12, 10, 139, 21, 14) // dup neg add: Inf-Inf
	idx := buildIndex([][]byte{{14}, cs, nan, {139, 139, 21, 149, 149, 5, 14}})
	x, _, err := readIndex(idx, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := &cffFont{charStrings: x, numGlyphs: x.count}
	var o Outline
	for g := 1; g <= 2; g++ {
		o.Segments = o.Segments[:0]
		if err := c.load(g, &o, nil); !errors.Is(err, ErrMalformed) || len(o.Segments) != 0 {
			t.Errorf("glyph %d: err %v, %d segments", g, err, len(o.Segments))
		}
	}
	o.Segments = o.Segments[:0]
	if err := c.load(3, &o, nil); err != nil || len(o.Segments) != 2 {
		t.Errorf("finite glyph: err %v, %v", err, o.Segments)
	}
}

// Symbol fonts (Wingdings, Webdings, Symbol) keep their names in Windows
// records with the symbol encoding, which are UTF-16 like the Unicode
// ones; fontconfig and HarfBuzz read them, and sysfont needs the family.
func TestNameSymbolEncoding(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	want := f.Name(NameFamily)
	n := f.Table("name") // aliases b
	for i := range int(binary.BigEndian.Uint16(n[2:])) {
		r := n[6+12*i:]
		if binary.BigEndian.Uint16(r) != 3 {
			t.Fatalf("test font has a platform %d name", binary.BigEndian.Uint16(r))
		}
		binary.BigEndian.PutUint16(r[2:], 0)
	}
	if got := f.Name(NameFamily); got != want || got == "" {
		t.Errorf("Name = %q, want %q", got, want)
	}
	if info, _, err := ReadInfo(bytes.NewReader(b), 0); err != nil || info.Family != want {
		t.Errorf("ReadInfo = %+v, %v", info, err)
	}
}

// A cmap that maps a character past the last glyph does not give that
// glyph out: it has no outline or advance.
func TestGlyphIndexPastNumGlyphs(t *testing.T) {
	f := loadFont(t, "dejavu-subset.ttf", 0)
	g := f.GlyphIndex('A')
	if g == 0 {
		t.Fatal("test font lacks A")
	}
	f.numGlyphs = int(g)
	if got := f.GlyphIndex('A'); got != 0 {
		t.Errorf("GlyphIndex(A) = %d with %d glyphs, want 0", got, f.numGlyphs)
	}
}

// ReadInfo is how sysfont lists fonts, so it must refuse what Parse
// refuses: a font it lists that cannot be opened hides the family's other
// faces. For TrueType fonts the two agree exactly; for CFF, Parse can
// still fail on the CFF data itself.
func TestReadInfoAgreesWithParse(t *testing.T) {
	agree := func(name string, b []byte) {
		t.Helper()
		_, perr := Parse(b)
		_, _, ierr := ReadInfo(bytes.NewReader(b), 0)
		if (perr == nil) != (ierr == nil) {
			t.Errorf("%s: Parse: %v, ReadInfo: %v", name, perr, ierr)
		}
		if perr != nil && ierr != nil && errors.Is(perr, ErrUnsupported) != errors.Is(ierr, ErrUnsupported) {
			t.Errorf("%s: Parse: %v, ReadInfo: %v", name, perr, ierr)
		}
	}
	for _, font := range []string{"dejavu-subset.ttf", "inter-subset.otf"} {
		b, err := os.ReadFile(filepath.Join("testdata", font))
		if err != nil {
			t.Fatal(err)
		}
		if font == "dejavu-subset.ttf" {
			for n := 0; n < len(b); n += 7 {
				agree(fmt.Sprintf("%s[:%d]", font, n), b[:n])
			}
		}
		// Each table renamed away, and CFF renamed to CFF2.
		nt := int(binary.BigEndian.Uint16(b[4:]))
		for i := range nt {
			c := slices.Clone(b)
			rec := c[12+16*i:]
			to := "zzzz"
			if string(rec[:4]) == "CFF " {
				to = "CFF2"
			}
			name := fmt.Sprintf("%s without %q", font, rec[:4])
			copy(rec, to)
			agree(name, c)
		}
	}
}

// A glyph whose left side bearing is missing from hmtx (numberOfHMetrics
// smaller than the glyph count and the bearings array cut short) is
// placed as if the bearing were 0, so its xMin lands on the origin.
// HarfBuzz 15.0.0 (uharfbuzz 0.57.0, draw funcs) and FreeType (the
// system libfreetype, FT_LOAD_NO_SCALE) both read the missing bearing as
// 0: they place glyph 5 of dejavu-subset.ttf at xMin 135 intact and at 0
// with hmtx cut to one long metric.
func TestGlyfMissingLeftSideBearing(t *testing.T) {
	const g = 5
	tables := fontTables(t, "dejavu-subset.ttf")
	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	var o Outline
	if err := f.LoadGlyph(g, &o); err != nil {
		t.Fatal(err)
	}
	if x0, _, _, _ := o.Bounds(); x0 != 135 {
		t.Fatalf("intact: xMin %v, want 135", x0)
	}

	hhea := append([]byte(nil), tables["hhea"]...)
	binary.BigEndian.PutUint16(hhea[34:], 1)
	tables["hhea"], tables["hmtx"] = hhea, tables["hmtx"][:4]
	if f, err = Parse(assemble(tables, false)); err != nil {
		t.Fatal(err)
	}
	o.Segments = o.Segments[:0]
	if err := f.LoadGlyph(g, &o); err != nil {
		t.Fatal(err)
	}
	if x0, _, _, _ := o.Bounds(); x0 != 0 {
		t.Errorf("no lsb: xMin %v, want 0 as in HarfBuzz", x0)
	}
}
