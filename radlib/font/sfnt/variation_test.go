package sfnt

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
)

func app16(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
func app32(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }

// variedFont returns cff2-vf.otf with the given tables replaced (nil
// values remove them).
func variedFont(t *testing.T, replace map[string][]byte) *Font {
	t.Helper()
	tables := fontTables(t, "cff2-vf.otf")
	for k, v := range replace {
		if v == nil {
			delete(tables, k)
		} else {
			tables[k] = v
		}
	}
	f, err := Parse(assemble(tables, true))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// fvarTable builds an fvar table of n wght axes (100, 100, 900) whose
// names are name ID 256.
func fvarTable(n int) []byte {
	var b []byte
	b = app32(b, 0x10000)
	b = app16(b, 16) // axes offset
	b = app16(b, 2)
	b = app16(b, n)
	b = app16(b, 20)
	b = app16(b, 0) // instances
	b = app16(b, 4)
	for range n {
		b = append(b, 'w', 'g', 'h', 't')
		b = app32(b, 100<<16)
		b = app32(b, 100<<16)
		b = app32(b, 900<<16)
		b = app16(b, 0)
		b = app16(b, 256)
	}
	return b
}

// nameTable builds a name table of n records, none of them ID 256.
func nameTable(n int) []byte {
	var b []byte
	b = app16(b, 0)
	b = app16(b, n)
	b = app16(b, 6+12*n)
	for range n {
		for _, v := range []int{3, 1, 0x409, 300, 0, 0} {
			b = app16(b, v)
		}
	}
	return b
}

// B1 (review of fix/89): fvar may declare 65,535 axes and name 65,535
// records; Axes looked each axis name up in the whole name table, so a
// 2 MB font took 15 s per Axes or Instance call. Past 64 axes the font
// is treated as not variable, and Instance never reads names.
func TestAxesCapped(t *testing.T) {
	f := variedFont(t, map[string][]byte{
		"fvar": fvarTable(65535),
		"name": nameTable(65535),
		"avar": nil,
	})
	if ax := f.Axes(); ax != nil {
		t.Errorf("Axes of a 65,535-axis font = %d axes, want nil", len(ax))
	}
	if g := f.Instance(map[string]float64{"wght": 900}); g.inst != nil {
		t.Error("Instance of a 65,535-axis font is not the default instance")
	}

	f = variedFont(t, map[string][]byte{"fvar": fvarTable(maxAxes), "avar": nil})
	if ax := f.Axes(); len(ax) != maxAxes || ax[0].Tag != "wght" || ax[maxAxes-1].Max != 900 {
		t.Errorf("Axes of a %d-axis font = %d axes", maxAxes, len(f.Axes()))
	}
	if g := f.Instance(map[string]float64{"wght": 900}); g.inst == nil || g.inst.cff == nil {
		t.Errorf("Instance of a %d-axis font is the default instance", maxAxes)
	}
}

// varStoreBytes builds an ItemVariationStore whose region list declares
// axes axes and regions regions over n bytes of zeros, with one
// ItemVariationData of one item using region 0 twice; long selects
// 32-bit deltas, set to d.
func varStoreBytes(axes, regions, n int, long bool, d int32) []byte {
	var b []byte
	b = app16(b, 1)
	b = app32(b, 12) // region list
	b = app16(b, 1)
	b = app32(b, 12+4+n)
	b = app16(b, axes)
	b = app16(b, regions)
	b = append(b, make([]byte, n)...)
	b = app16(b, 1) // itemCount
	if long {
		b = app16(b, 0x8002)
	} else {
		b = app16(b, 2)
	}
	b = app16(b, 2)
	b = app16(b, 0)
	b = app16(b, 0)
	if long {
		b = app32(b, int(d))
		b = app32(b, int(d))
	} else {
		b = app16(b, int(d))
		b = app16(b, int(d))
	}
	return b
}

// B2: 6*axisCount*regionCount reached 2.6e10 and wrapped on 32-bit
// systems, so a 65 KB HVAR made Instance compute 1.4e9 region scalars.
// The counts are compared with the data before multiplying; this test
// matters on GOARCH=386.
func TestVarStoreRegionCountOverflow(t *testing.T) {
	// 6*32768*43691 = 65536 mod 2^32.
	for _, tc := range []struct{ axes, regions, n int }{
		{32768, 43691, 65536},
		{65535, 65535, 65536},
		{0, 1, 64},
	} {
		_, err := parseVarStore(varStoreBytes(tc.axes, tc.regions, tc.n, false, 1))
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("%d axes, %d regions over %d bytes: err %v, want ErrMalformed", tc.axes, tc.regions, tc.n, err)
		} else if want := ErrMalformed.Error() + ": VariationRegionList"; err.Error() != want {
			// main's text, without the internal package's prefix.
			t.Errorf("error text %q, want %q", err, want)
		}
	}
	for _, tc := range []struct{ axes, regions, n int }{{1, 2, 12}, {0, 0, 0}, {3, 0, 0}} {
		if _, err := parseVarStore(varStoreBytes(tc.axes, tc.regions, tc.n, false, 1)); err != nil {
			t.Errorf("%d axes, %d regions over %d bytes: %v", tc.axes, tc.regions, tc.n, err)
		}
	}
}

// hvarBytes wraps an ItemVariationStore in an HVAR table without index
// maps (glyph g is item g of the first ItemVariationData).
func hvarBytes(store []byte) []byte {
	var h []byte
	h = app16(h, 1)
	h = app16(h, 0)
	h = app32(h, 20)
	h = app32(h, 0)
	h = app32(h, 0)
	h = app32(h, 0)
	return append(h, store...)
}

// B3: 32-bit deltas could move an advance to 4,294,967,796 on amd64 and
// to 0 on 386 (an out-of-range float conversion). The varied advance is
// clamped to 0..65535, the range of an hmtx advance, on every platform.
func TestInstanceAdvanceClamped(t *testing.T) {
	for _, tc := range []struct {
		d    int32
		long bool
		want int
	}{
		{0x7FFFFFFF, true, 65535},
		{-0x80000000, true, 0},
		{0x7FFF, false, 65535},
		{-0x8000, false, 0},
		{25, false, 0}, // 2*25 above the default, filled in below
	} {
		store := varStoreBytes(1, 1, 6, tc.long, tc.d)
		// The region: start 0, peak 1, end 1 on wght.
		store[18], store[20] = 0x40, 0x40
		f := variedFont(t, map[string][]byte{"HVAR": hvarBytes(store)})
		base, _ := f.GlyphAdvance(0)
		want := tc.want
		if tc.d == 25 {
			want = base + 50
		}
		if adv, _ := f.Instance(map[string]float64{"wght": 900}).GlyphAdvance(0); adv != want {
			t.Errorf("delta 2*%d: advance %d, want %d (default %d)", tc.d, adv, want, base)
		}
	}
}

// N3: two Font DICTs selected through FDSelect formats 3 and 4, each
// with its own local subroutines and its own default vsindex (Noto Sans
// CJK has 19 Font DICTs).
func TestCFF2TwoFontDicts(t *testing.T) {
	for _, format := range []int{3, 4} {
		c, err := parseCFF2(cff2TwoFD(format), 2, 1000)
		if err != nil {
			t.Fatalf("format %d: %v", format, err)
		}
		for _, tc := range []struct {
			g    int
			sc   []float32
			want Point
		}{
			{0, nil, Point{10, 0}},
			{0, []float32{1, 0}, Point{12, 0}},
			{1, nil, Point{20, 0}},
			{1, []float32{1, 0}, Point{22, 0}},
			{1, []float32{0.5, 1}, Point{27, 0}},
		} {
			var o Outline
			err := c.load(tc.g, &o, tc.sc)
			if err != nil || len(o.Segments) == 0 || o.Segments[0].Args[0] != tc.want {
				t.Errorf("format %d glyph %d at %v: %v, %v; want %v", format, tc.g, tc.sc, o.Segments, err, tc.want)
			}
		}
	}
}

// cff2TwoFD builds a CFF2 table of two glyphs, both "callsubr 0; 100 0
// rlineto", where glyph 0 uses Font DICT 0 (vsindex 0, one region; its
// subr moves to 10 + 2*s0) and glyph 1 uses Font DICT 1 (Private vsindex
// 1, two regions; its subr moves to 20 + 2*s0 + 6*s1).
func cff2TwoFD(fdFormat int) []byte {
	index := func(items [][]byte) []byte {
		b := app32(nil, len(items))
		b = append(b, 4)
		off := 1
		b = app32(b, off)
		for _, it := range items {
			off += len(it)
			b = app32(b, off)
		}
		for _, it := range items {
			b = append(b, it...)
		}
		return b
	}
	num := func(v int) []byte { return app32([]byte{29}, v) }
	var vs []byte
	vs = app16(vs, 1)
	vs = app32(vs, 2+4+2+4*2)
	vs = app16(vs, 2)
	rl := app16(app16(nil, 1), 2)
	for _, r := range [][3]int{{0, 16384, 16384}, {0, 8192, 16384}} {
		for _, v := range r {
			rl = app16(rl, v)
		}
	}
	ivd0 := app16(app16(app16(app16(nil, 0), 0), 1), 0)
	ivd1 := app16(app16(app16(app16(app16(nil, 0), 0), 2), 0), 1)
	vs = app32(vs, 16+len(rl))
	vs = app32(vs, 16+len(rl)+len(ivd0))
	vs = append(append(append(vs, rl...), ivd0...), ivd1...)

	glyph := t2prog(-107, byte(10), 100, 0, opRlineto)
	subrs := [2][]byte{
		index([][]byte{t2prog(10, 2, 1, opBlend, 0, opRmoveto)}),
		index([][]byte{t2prog(20, 2, 6, 1, opBlend, 0, opRmoveto)}),
	}
	var fdsel []byte
	switch fdFormat {
	case 3:
		fdsel = []byte{3}
		fdsel = app16(fdsel, 2)
		fdsel = append(app16(fdsel, 0), 0)
		fdsel = append(app16(fdsel, 1), 1)
		fdsel = app16(fdsel, 2)
	case 4:
		fdsel = []byte{4}
		fdsel = app32(fdsel, 2)
		fdsel = app16(app32(fdsel, 0), 0)
		fdsel = app16(app32(fdsel, 1), 1)
		fdsel = app32(fdsel, 2)
	}

	// Layout: header, top DICT, global subrs, vstore, CharStrings,
	// FDSelect, FDArray, Private DICT 0, its subrs, Private DICT 1,
	// its subrs. Every DICT operand is a 5-byte int32, so sizes are
	// known before offsets.
	topLen := 4*5 + 1 + 1 + 2 + 2
	gsubrs := app32(nil, 0)
	vsOff := 5 + topLen + len(gsubrs)
	csOff := vsOff + 2 + len(vs)
	cs := index([][]byte{glyph, glyph})
	fdsOff := csOff + len(cs)
	fdaOff := fdsOff + len(fdsel)
	fdLen := 2*5 + 1
	fdaLen := len(index([][]byte{make([]byte, fdLen), make([]byte, fdLen)}))
	privLen := 5 + 1 + 5 + 1 // Subrs, vsindex
	priv0 := fdaOff + fdaLen
	priv1 := priv0 + privLen + len(subrs[0])
	private := func(vsindex int) []byte {
		return append(append(append(num(privLen), 19), num(vsindex)...), 22)
	}
	fd := func(off int) []byte { return append(append(num(privLen), num(off)...), 18) }

	var top []byte
	top = append(append(top, num(vsOff)...), 24)
	top = append(append(top, num(csOff)...), 17)
	top = append(append(top, num(fdaOff)...), 12, 36)
	top = append(append(top, num(fdsOff)...), 12, 37)
	if len(top) != topLen {
		panic("top DICT length")
	}
	out := []byte{2, 0, 5, 0, byte(topLen)}
	out = append(out, top...)
	out = append(out, gsubrs...)
	out = app16(out, len(vs))
	out = append(out, vs...)
	out = append(out, cs...)
	out = append(out, fdsel...)
	out = append(out, index([][]byte{fd(priv0), fd(priv1)})...)
	out = append(out, private(0)...)
	out = append(out, subrs[0]...)
	out = append(out, private(1)...)
	out = append(out, subrs[1]...)
	if len(out) != priv1+privLen+len(subrs[1]) {
		panic("layout")
	}
	return out
}

// wghtStore returns an ItemVariationStore of one region, peaking at 1 on
// wght, whose item (0, 0) has the delta 2*d there.
func wghtStore(long bool, d int32) []byte {
	store := varStoreBytes(1, 1, 6, long, d)
	store[18], store[20] = 0x40, 0x40 // start 0, peak 1, end 1
	return store
}

// Review finding 3 of PR #162: MVAR, HVAR and phantom-point deltas can
// sum past 2^31; varied metrics are clamped to the 16-bit range of the
// table they vary, on every platform (this matters on GOARCH=386).
func TestVariedMetricsClamped(t *testing.T) {
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	for _, tc := range []struct {
		d    int32
		want int
	}{{0x7FFFFFFF, 32767}, {-0x80000000, -32768}} {
		var mvar []byte
		mvar = app16(mvar, 1)
		mvar = app16(mvar, 0)
		mvar = app16(mvar, 0)
		mvar = app16(mvar, 8) // record size
		mvar = app16(mvar, 1) // one record
		mvar = app16(mvar, 20)
		mvar = append(mvar, "hasc"...)
		mvar = app32(mvar, 0) // item (0, 0)
		tables["MVAR"] = append(mvar, wghtStore(true, tc.d)...)

		var hvar []byte
		hvar = app16(hvar, 1)
		hvar = app16(hvar, 0)
		hvar = app32(hvar, 20)
		hvar = app32(hvar, 0)
		hvar = app32(hvar, 20+len(wghtStore(true, 0))) // lsb map
		hvar = app32(hvar, 0)
		hvar = append(hvar, wghtStore(true, tc.d)...)
		hvar = append(hvar, 0, 0) // format 0, 1-byte entries of 1 inner bit
		hvar = app16(hvar, 1)
		hvar = append(hvar, 0) // every glyph: item (0, 0)
		tables["HVAR"] = hvar

		f, err := Parse(assemble(tables, false))
		if err != nil {
			t.Fatal(err)
		}
		in := f.Instance(map[string]float64{"wght": 900})
		if m := in.Metrics(); m.Ascent != tc.want {
			t.Errorf("delta 2*%d: ascent %d, want %d", tc.d, m.Ascent, tc.want)
		}
		adv, lsb := in.GlyphAdvance(0) // glyph 0 is item (0, 0) without an advance map
		wantAdv := 65535
		if tc.d < 0 {
			wantAdv = 0
		}
		if adv != wantAdv || lsb != tc.want || in.AdvanceWidth(0) != wantAdv {
			t.Errorf("delta 2*%d: advance %d, lsb %d; want %d, %d", tc.d, adv, lsb, wantAdv, tc.want)
		}
	}
}

// Review finding 5 of PR #162: Style at an instance reports the wght,
// ital and slnt axes. The test font's wdth axis is renamed to each of
// ital and slnt.
func TestInstanceStyle(t *testing.T) {
	for _, tc := range []struct {
		tag        string
		loc        map[string]float64
		weight     int
		italic     bool
		angle      float64
		defaultIns bool
	}{
		{"wdth", map[string]float64{"wght": 700}, 700, false, 0, false},
		{"wdth", map[string]float64{"wght": 400}, 400, false, 0, true},
		{"ital", map[string]float64{"ital": 80}, 400, true, 0, false},
		{"ital", map[string]float64{"wght": 300}, 300, true, 0, false}, // ital stays at its default, 100
		{"slnt", map[string]float64{"slnt": 70, "wght": 900}, 900, true, 70, false},
	} {
		tables := fontTables(t, "notosansmono-vf-subset.ttf")
		fv := append([]byte(nil), tables["fvar"]...)
		off := int(data(fv).u16(4)) + 20 // axis 1
		if string(fv[off:off+4]) != "wdth" {
			t.Fatalf("axis 1 is %q", fv[off:off+4])
		}
		copy(fv[off:], tc.tag)
		tables["fvar"] = fv
		f, err := Parse(assemble(tables, false))
		if err != nil {
			t.Fatal(err)
		}
		in := f.Instance(tc.loc)
		want := Style{Weight: tc.weight, Italic: tc.italic, ItalicAngle: tc.angle, FixedPitch: f.Style().FixedPitch}
		if tc.defaultIns {
			want = f.Style()
		}
		if got := in.Style(); got != want {
			t.Errorf("%s %v: %+v, want %+v", tc.tag, tc.loc, got, want)
		}
	}
}

// Axis names are read in one pass over the name table and cut short: all
// the axes of a font can name one 64 KB string, and Axes decoded it for
// each (#309).
func TestAxisNamesCapped(t *testing.T) {
	fvar := fvarTable(maxAxes) // every axis named by ID 256
	name := []byte{0, 0, 0, 1, 0, 18, 0, 3, 0, 1, 4, 9, 1, 0, 0xFF, 0xFE, 0, 0}
	for range 0x7FFF {
		name = append(name, 0, 'A')
	}
	f := variedFont(t, map[string][]byte{"fvar": fvar, "name": name, "avar": nil})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ax := f.Axes()
	runtime.ReadMemStats(&after)
	if len(ax) != maxAxes || ax[maxAxes-1].Name != strings.Repeat("A", maxAxisName) {
		t.Fatalf("%d axes, the last named %d characters", len(ax), len(ax[len(ax)-1].Name))
	}
	if b := after.TotalAlloc - before.TotalAlloc; b > 1<<20 {
		t.Errorf("Axes allocated %d KB", b>>10)
	}
}
