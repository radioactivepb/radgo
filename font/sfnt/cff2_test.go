package sfnt

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

type cff2Glyph struct {
	Name    string               `json:"name"`
	Advance int                  `json:"advance"`
	Raw     [][2]json.RawMessage `json:"outline"`
}

// TestCFF2Golden draws the CFF2 test fonts (testdata/README.md) at the
// default instance and, for the variable one, at several weights, and
// compares every point and advance with HarfBuzz 11 (uharfbuzz 0.57.0)
// and fontTools 4.69.1, which agree (gen_cff2.py checks).
func TestCFF2Golden(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "cff2.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]map[string][]cff2Glyph
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) != 2 {
		t.Fatalf("golden has %d fonts, want 2", len(golden))
	}
	for file, locs := range golden {
		fb, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		base, err := Parse(fb)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if !base.IsCFF() || !base.HasOutlines() {
			t.Errorf("%s: IsCFF %v HasOutlines %v", file, base.IsCFF(), base.HasOutlines())
		}
		for loc, glyphs := range locs {
			f := base
			if loc != "default" {
				w, err := strconv.ParseFloat(loc, 64)
				if err != nil {
					t.Fatal(err)
				}
				f = base.Instance(map[string]float64{"wght": w})
			}
			var o Outline
			for gid, g := range glyphs {
				name := fmt.Sprintf("%s@%s %s", file, loc, g.Name)
				if err := f.LoadGlyph(GlyphID(gid), &o); err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				if adv, _ := f.GlyphAdvance(GlyphID(gid)); adv != g.Advance {
					t.Errorf("%s: advance %d, want %d", name, adv, g.Advance)
				}
				want := decodeGoldenOutline(t, g.Raw)
				if len(want) != len(o.Segments) {
					t.Errorf("%s: %d segments, want %d", name, len(o.Segments), len(want))
					continue
				}
				for i, s := range o.Segments {
					w := want[i]
					if s.Op != w.Op {
						t.Errorf("%s: segment %d op %d, want %d", name, i, s.Op, w.Op)
						break
					}
					for j := range 3 {
						if math.Abs(float64(s.Args[j].X-w.Args[j].X)) > 0.01 || math.Abs(float64(s.Args[j].Y-w.Args[j].Y)) > 0.01 {
							t.Errorf("%s: segment %d %v, want %v", name, i, s.Args, w.Args)
							break
						}
					}
				}
			}
		}
	}
}

func decodeGoldenOutline(t *testing.T, raw [][2]json.RawMessage) []Segment {
	t.Helper()
	var out []Segment
	for _, r := range raw {
		var op string
		var pts [][2]float32
		if json.Unmarshal(r[0], &op) != nil || json.Unmarshal(r[1], &pts) != nil {
			t.Fatalf("bad golden segment %s", r)
		}
		s := Segment{Op: map[string]Op{"M": MoveTo, "L": LineTo, "C": CubicTo}[op]}
		for i, p := range pts {
			s.Args[i] = Point{p[0], p[1]}
		}
		out = append(out, s)
	}
	return out
}

// The CFF2 conversion of Cantarell draws exactly what its CFF original
// does, through the same local and global subroutines.
func TestCFF2MatchesCFF(t *testing.T) {
	load := func(name string) *Font {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		f, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return f
	}
	v1, v2 := load("cantarell-subset.otf"), load("cantarell-cff2.otf")
	if v1.NumGlyphs() != v2.NumGlyphs() || v2.NumGlyphs() < 10 {
		t.Fatalf("glyphs %d and %d", v1.NumGlyphs(), v2.NumGlyphs())
	}
	if v2.cff.gsubrs.count == 0 && len(v2.cff.fdSubrs) > 0 && v2.cff.fdSubrs[0].count == 0 {
		t.Error("cantarell-cff2.otf has no subroutines to test")
	}
	var a, b Outline
	for g := range v1.NumGlyphs() {
		if err := v1.LoadGlyph(GlyphID(g), &a); err != nil {
			t.Fatal(err)
		}
		if err := v2.LoadGlyph(GlyphID(g), &b); err != nil {
			t.Fatalf("glyph %d: %v", g, err)
		}
		if fmt.Sprint(a.Segments) != fmt.Sprint(b.Segments) {
			t.Errorf("glyph %d: CFF2 %v\nCFF %v", g, b.Segments, a.Segments)
		}
	}
	// A static CFF2 font has no axes, and an instance of it is the same.
	if ax := v2.Axes(); ax != nil {
		t.Errorf("Axes = %v", ax)
	}
	if err := v2.Instance(map[string]float64{"wght": 700}).LoadGlyph(5, &b); err != nil {
		t.Fatal(err)
	}
	v1.LoadGlyph(5, &a)
	if fmt.Sprint(a.Segments) != fmt.Sprint(b.Segments) {
		t.Error("instance of a static font differs")
	}
}

func TestCFF2Axes(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "cff2-vf.otf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	ax := f.Axes()
	want := []Axis{{Tag: "wght", Min: 100, Default: 100, Max: 900, Name: "Weight"}}
	if fmt.Sprint(ax) != fmt.Sprint(want) {
		t.Errorf("Axes = %+v, want %+v", ax, want)
	}
	info, _, err := ReadInfo(readerAt(b), 0)
	if err != nil || info.Family != "Test CFF2 VF" || !info.CFF {
		t.Errorf("ReadInfo = %+v, %v", info, err)
	}
	// Instance leaves f at its default, and an unknown axis or NaN changes
	// nothing.
	var o0, o1 Outline
	g := f.GlyphIndex('A')
	f.Instance(map[string]float64{"wght": 900})
	f.LoadGlyph(g, &o0)
	f.Instance(map[string]float64{"ital": 1, "wght": math.NaN()}).LoadGlyph(g, &o1)
	if fmt.Sprint(o0.Segments) != fmt.Sprint(o1.Segments) {
		t.Error("unknown axis or NaN moved the outline")
	}
	if f.cffScalars != nil || f.hvarScalars != nil {
		t.Error("Instance changed its receiver")
	}
}

type readerAt []byte

func (r readerAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r)) {
		return 0, errors.New("EOF")
	}
	n := copy(p, r[off:])
	if n < len(p) {
		return n, errors.New("EOF")
	}
	return n, nil
}

// cff2Table builds a CFF2 table around charstrings for glyphs 0 and up,
// with one Font DICT, an empty Private DICT and a variation store whose
// region list has the given regions (start, peak, end on one axis) and
// whose ItemVariationData each use the listed region indexes.
func cff2Table(charstrings [][]byte, regions [][3]int16, datas [][]uint16) []byte {
	index := func(items [][]byte) []byte {
		b := []byte{0, 0, 0, byte(len(items)), 4}
		off := uint32(1)
		put := func(v uint32) { b = append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v)) }
		put(off)
		for _, it := range items {
			off += uint32(len(it))
			put(off)
		}
		for _, it := range items {
			b = append(b, it...)
		}
		return b
	}
	u16 := func(b []byte, v int) []byte { return append(b, byte(v>>8), byte(v)) }
	u32 := func(b []byte, v int) []byte { return append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v)) }
	// ItemVariationStore.
	var vs []byte
	vs = u16(vs, 1)
	rlOff := 2 + 4 + 2 + 4*len(datas)
	vs = u32(vs, rlOff)
	vs = u16(vs, len(datas))
	var rl []byte
	rl = u16(rl, 1)
	rl = u16(rl, len(regions))
	for _, r := range regions {
		for _, v := range r {
			rl = u16(rl, int(uint16(v)))
		}
	}
	off := rlOff + len(rl)
	var ivds []byte
	for _, d := range datas {
		vs = u32(vs, off+len(ivds))
		ivds = u16(ivds, 0) // itemCount
		ivds = u16(ivds, 0)
		ivds = u16(ivds, len(d))
		for _, r := range d {
			ivds = u16(ivds, int(r))
		}
	}
	vs = append(append(vs, rl...), ivds...)

	// Layout: header(5) top DICT, global subrs, vstore, CharStrings,
	// FDArray, Private DICT (empty). DICT operands use 29 (int32).
	num := func(v int) []byte { return []byte{29, byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }
	topLen := 3*5 + 4 // three int32 operands, ops 24, 17 and 12 36
	gsubrs := []byte{0, 0, 0, 0}
	vsOff := 5 + topLen + len(gsubrs)
	csOff := vsOff + 2 + len(vs)
	cs := index(charstrings)
	fdaOff := csOff + len(cs)
	privOff := fdaOff + 0
	fd := append(append(num(0), num(0)...), 18) // Private size 0 at 0, set below
	fda := index([][]byte{fd})
	privOff = fdaOff + len(fda)
	fd = append(append(num(0), num(privOff)...), 18)
	fda = index([][]byte{fd})
	var top []byte
	top = append(append(top, num(vsOff)...), 24)
	top = append(append(top, num(csOff)...), 17)
	top = append(append(top, num(fdaOff)...), 12, 36)
	if len(top) != topLen {
		panic("top DICT length")
	}
	out := []byte{2, 0, 5, 0, byte(topLen)}
	out = append(out, top...)
	out = append(out, gsubrs...)
	out = u16(out, len(vs))
	out = append(out, vs...)
	out = append(out, cs...)
	out = append(out, fda...)
	return out
}

// t2num encodes a charstring integer operand in -107..107 or as a 16-bit
// one.
func t2num(v int) []byte {
	if v >= -107 && v <= 107 {
		return []byte{byte(v + 139)}
	}
	return []byte{28, byte(v >> 8), byte(v)}
}

func t2prog(items ...any) []byte {
	var b []byte
	for _, it := range items {
		switch v := it.(type) {
		case int:
			b = append(b, t2num(v)...)
		case byte:
			b = append(b, v)
		case []byte:
			b = append(b, v...)
		}
	}
	return b
}

const (
	opRmoveto = byte(21)
	opRlineto = byte(5)
	opVsindex = byte(15)
	opBlend   = byte(16)
)

// blend and vsindex: each ItemVariationData has its own regions, blend
// mixes in each delta times its region's scalar, and a malformed blend or
// vsindex is an error, never a panic or a wrong point.
func TestCFF2Blend(t *testing.T) {
	regions := [][3]int16{{0, 16384, 16384}, {0, 8192, 16384}}
	datas := [][]uint16{{0}, {0, 1}}
	glyphs := [][]byte{
		// vsindex 0 (one region): moveto (10+2d, 20+4d).
		t2prog(10, 20, 2, 4, 2, opBlend, opRmoveto, 100, 0, opRlineto),
		// vsindex 1 (two regions): x = 10 + 2*s0 + 6*s1.
		t2prog(1, opVsindex, 10, 2, 6, 1, opBlend, 0, opRmoveto, 100, 0, opRlineto),
		// Too few operands for the blend.
		t2prog(1, 2, 3, opBlend, opRmoveto),
		// No such ItemVariationData.
		t2prog(5, opVsindex, 10, 2, 1, opBlend, 0, opRmoveto),
		// endchar, return and arithmetic are not CFF2 operators.
		t2prog(0, 0, opRmoveto, byte(14)),
		t2prog(0, 0, opRmoveto, byte(11)),
		t2prog(1, 2, byte(12), byte(10), 0, opRmoveto),
	}
	c, err := parseCFF2(cff2Table(glyphs, regions, datas), len(glyphs), 1000)
	if err != nil {
		t.Fatal(err)
	}
	first := func(g int, sc []float32) (Point, error) {
		var o Outline
		if err := c.load(g, &o, sc); err != nil {
			return Point{}, err
		}
		return o.Segments[0].Args[0], nil
	}
	for _, tc := range []struct {
		g    int
		sc   []float32
		want Point
	}{
		{0, nil, Point{10, 20}},
		{0, []float32{0.5, 1}, Point{11, 22}},
		{0, []float32{1, 0}, Point{12, 24}},
		{1, nil, Point{10, 0}},
		{1, []float32{1, 0}, Point{12, 0}},
		{1, []float32{0.5, 1}, Point{17, 0}},
	} {
		p, err := first(tc.g, tc.sc)
		if err != nil || p != tc.want {
			t.Errorf("glyph %d at %v: %v, %v; want %v", tc.g, tc.sc, p, err, tc.want)
		}
	}
	for g := 2; g < len(glyphs); g++ {
		if _, err := first(g, []float32{1, 1}); !errors.Is(err, ErrMalformed) {
			t.Errorf("glyph %d: err %v, want ErrMalformed", g, err)
		}
	}
	// Region scalars: the tent of each region at a few coordinates.
	for _, tc := range []struct {
		c    float32
		want [2]float32
	}{{0, [2]float32{0, 0}}, {0.25, [2]float32{0.25, 0.5}}, {0.5, [2]float32{0.5, 1}}, {1, [2]float32{1, 0}}, {-0.5, [2]float32{0, 0}}} {
		got := c.vstore.regionScalars([]float32{tc.c})
		if [2]float32(got) != tc.want {
			t.Errorf("scalars at %v = %v, want %v", tc.c, got, tc.want)
		}
	}
}

// Hostile CFF2 headers and INDEX counts fail cleanly, without huge
// allocations, on 32-bit systems too.
func TestCFF2Malformed(t *testing.T) {
	good := cff2Table([][]byte{t2prog(0, 0, opRmoveto)}, nil, nil)
	if _, err := parseCFF2(good, 1, 1000); err != nil {
		t.Fatal(err)
	}
	for i := range len(good) {
		for _, v := range []byte{0, 0xFF, 0x7F} {
			b := append([]byte(nil), good...)
			b[i] = v
			c, err := parseCFF2(b, 1, 1000)
			if err == nil {
				var o Outline
				c.load(0, &o, []float32{1})
			}
		}
		parseCFF2(good[:i], 1, 1000)
	}
	if _, _, err := readIndex2(data{0xFF, 0xFF, 0xFF, 0xFF, 4, 0, 0}, 0); !errors.Is(err, ErrMalformed) {
		t.Errorf("huge count: %v", err)
	}
}

// Subsetting CFF2 is refused cleanly rather than writing a broken font.
func TestCFF2SubsetUnsupported(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "cff2-vf.otf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Subset([]GlyphID{1}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Subset: %v", err)
	}
	if _, _, err := f.SubsetRenumbered([]GlyphID{0, 1}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SubsetRenumbered: %v", err)
	}
}
