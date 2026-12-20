package sfnt

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// nanFont builds review finding 1 of PR #162 (round 2): Noto Sans Mono
// without HVAR and with an empty gvar, whose glyphs 0..63 are each a
// composite of the next glyph under a 2x2 transform of four 0x7FFF
// (about 2.0) values, and whose glyph 64 is a triangle with negative and
// positive coordinates. The nested transforms overflow float32 to Inf,
// and Inf - Inf gives NaN.
func nanFont(t testing.TB) []byte {
	t.Helper()
	be := binary.BigEndian
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	delete(tables, "HVAR")
	const n = 65
	maxp := append([]byte(nil), tables["maxp"]...)
	be.PutUint16(maxp[4:], n)
	hhea := append([]byte(nil), tables["hhea"]...)
	be.PutUint16(hhea[34:], n)
	var hmtx []byte
	for range n {
		hmtx = be.AppendUint16(hmtx, 600)
		hmtx = be.AppendUint16(hmtx, 0)
	}
	var glyf, loca []byte
	for g := range n - 1 {
		loca = be.AppendUint32(loca, uint32(len(glyf)))
		glyf = be.AppendUint16(glyf, 0xFFFF)
		glyf = append(glyf, make([]byte, 8)...)
		glyf = be.AppendUint16(glyf, compArgsXY|compTwoByTwo)
		glyf = be.AppendUint16(glyf, uint16(g+1))
		glyf = append(glyf, 0, 0)
		for range 4 {
			glyf = be.AppendUint16(glyf, 0x7FFF)
		}
	}
	loca = be.AppendUint32(loca, uint32(len(glyf)))
	glyf = append(glyf, 0, 1, 0xFF, 0x9C, 0xFF, 0x9C, 0, 100, 0, 100, // 1 contour, bbox
		0, 2, // endPts
		0, 0, // no instructions
		1, 1, 1, // on curve, int16 x and y deltas
		0xFF, 0x9C, 0, 200, 0xFF, 0x9C, // x: -100, 100, 0
		0, 100, 0xFF, 0x9C, 0xFF, 0x9C) // y: 100, 0, -100
	loca = be.AppendUint32(loca, uint32(len(glyf)))
	head := append([]byte(nil), tables["head"]...)
	be.PutUint16(head[50:], 1)

	axes := be.Uint16(tables["fvar"][8:])
	gvar := be.AppendUint16(nil, 1)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint16(gvar, axes)
	gvar = be.AppendUint16(gvar, 0)
	gvar = be.AppendUint32(gvar, uint32(20+4*(n+1)))
	gvar = be.AppendUint16(gvar, n)
	gvar = be.AppendUint16(gvar, 1)
	gvar = be.AppendUint32(gvar, uint32(20+4*(n+1)))
	gvar = append(gvar, make([]byte, 4*(n+1))...)

	tables["maxp"], tables["hhea"], tables["hmtx"] = maxp, hhea, hmtx
	tables["glyf"], tables["loca"], tables["head"], tables["gvar"] = glyf, loca, head, gvar
	return assemble(tables, false)
}

// TestGlyfNonFinite is review finding 1 of PR #162 (round 2): at an
// instance, GlyphAdvance took the left side bearing from the outline's
// xMin, which was NaN, and returned MinInt (a different value on 386 and
// amd64). A glyf outline whose points are not finite is now malformed,
// as a CFF one already was, so the side bearing stays hmtx's.
func TestGlyfNonFinite(t *testing.T) {
	f, err := Parse(nanFont(t))
	if err != nil {
		t.Fatal(err)
	}
	in := f.Instance(map[string]float64{"wght": 700})
	if in.NormalizedCoords() == nil {
		t.Fatal("not an instance")
	}
	for name, ff := range map[string]*Font{"default": f, "wght 700": in} {
		var o Outline
		if err := ff.LoadGlyph(0, &o); !errors.Is(err, ErrMalformed) || len(o.Segments) != 0 {
			t.Errorf("%s: LoadGlyph: %v, %d segments", name, err, len(o.Segments))
		}
		if adv, lsb := ff.GlyphAdvance(0); adv != 600 || lsb != 0 {
			t.Errorf("%s: GlyphAdvance = %d, %d; want hmtx's 600, 0", name, adv, lsb)
		}
		// The triangle itself loads.
		if err := ff.LoadGlyph(64, &o); err != nil {
			t.Errorf("%s: glyph 64: %v", name, err)
		}
	}
	checkFont(t, nanFont(t))
}

func TestRoundClampNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		x      float32
		lo, hi int
		want   int
	}{
		{nan, -32768, 32767, 0},
		{nan, 0, 65535, 0},
		{nan, 10, 20, 10},
		{inf, -32768, 32767, 32767},
		{-inf, -32768, 32767, -32768},
		{-22.5, -100, 100, -22},
	} {
		if got := roundClamp(tc.x, tc.lo, tc.hi); got != tc.want {
			t.Errorf("roundClamp(%v, %d, %d) = %d, want %d", tc.x, tc.lo, tc.hi, got, tc.want)
		}
	}
	for _, d := range []float32{nan, inf, -inf} {
		if got := addDelta(600, d, 0, 65535); got < 0 || got > 65535 || (d != d && got != 600) {
			t.Errorf("addDelta(600, %v) = %d", d, got)
		}
	}
}

// TestAddDeltaRoundsDelta is review finding 2 of PR #162 (round 2):
// HarfBuzz adds roundf(delta) to the hmtx or metric value in integers.
// Rounding float32(v)+delta loses the delta's low bits first: 600 +
// 0.49998 is 600.5 in float32 and rounded to 601.
func TestAddDeltaRoundsDelta(t *testing.T) {
	for _, tc := range []struct {
		v      int
		delta  float32
		lo, hi int
		want   int
	}{
		{600, 0.49998, 0, 65535, 600},
		{40000, 0.49994, 0, 65535, 40000},
		{600, 0.5, 0, 65535, 601},
		{600, -22.5, 0, 65535, 578},
		{-300, -0.49998, -32768, 32767, -300},
		{65000, 1000, 0, 65535, 65535},
		{10, -1e12, 0, 65535, 0},
	} {
		if got := addDelta(tc.v, tc.delta, tc.lo, tc.hi); got != tc.want {
			t.Errorf("addDelta(%d, %v) = %d, want %d", tc.v, tc.delta, got, tc.want)
		}
	}
	// The old rounding of the float32 sum is off by one here.
	if got := roundClamp(float32(600)+0.49998, 0, 65535); got != 601 {
		t.Fatalf("float32 sum rounds to %d; the case no longer shows the difference", got)
	}
}

// FuzzGlyfNonFinite fuzzes the glyf table of nanFont, whose composites
// overflow float32, at the default instance and at instances.
func FuzzGlyfNonFinite(f *testing.F) {
	base := splitTables(nanFont(f))
	f.Add(base["glyf"])
	f.Add(fontTables(f, "composite.ttf")["glyf"])
	fuzzBase(f, "glyf", base)
}

// TestIUPEmptyContour is review finding 4 of PR #162 (round 2): a
// repeated end point (an empty contour, which simpleGlyph accepts)
// stopped IUP, so later contours got no inferred deltas. HarfBuzz and
// FreeType skip the empty contour: one touched point of contour 3..5
// moves the whole contour.
func TestIUPEmptyContour(t *testing.T) {
	orig := []Point{{0, 0}, {10, 0}, {0, 10}, {20, 20}, {30, 20}, {20, 30}}
	dx := make([]float32, len(orig))
	dy := make([]float32, len(orig))
	touch := make([]bool, len(orig))
	dx[3], touch[3] = 10, true
	iup(orig, dx, dy, touch, []int{2, 2, 5})
	want := []float32{0, 0, 0, 10, 10, 10}
	for i := range want {
		if dx[i] != want[i] || dy[i] != 0 {
			t.Errorf("point %d: delta (%v, %v), want (%v, 0)", i, dx[i], dy[i], want[i])
		}
	}
}
