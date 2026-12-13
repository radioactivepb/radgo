package sfnt

import (
	"encoding/binary"
	"errors"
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
	if g := f.Instance(map[string]float64{"wght": 900}); g.cffScalars != nil || g.hvar != nil {
		t.Error("Instance of a 65,535-axis font is not the default instance")
	}

	f = variedFont(t, map[string][]byte{"fvar": fvarTable(maxAxes), "avar": nil})
	if ax := f.Axes(); len(ax) != maxAxes || ax[0].Tag != "wght" || ax[maxAxes-1].Max != 900 {
		t.Errorf("Axes of a %d-axis font = %d axes", maxAxes, len(f.Axes()))
	}
	if g := f.Instance(map[string]float64{"wght": 900}); g.cffScalars == nil {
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
		if _, err := parseVarStore(varStoreBytes(tc.axes, tc.regions, tc.n, false, 1)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%d axes, %d regions over %d bytes: err %v, want ErrMalformed", tc.axes, tc.regions, tc.n, err)
		}
	}
	for _, tc := range []struct{ axes, regions, n int }{{1, 2, 12}, {0, 0, 0}, {3, 0, 0}} {
		if _, err := parseVarStore(varStoreBytes(tc.axes, tc.regions, tc.n, false, 1)); err != nil {
			t.Errorf("%d axes, %d regions over %d bytes: %v", tc.axes, tc.regions, tc.n, err)
		}
	}
}

// hvarTable wraps an ItemVariationStore in an HVAR table without index
// maps (glyph g is item g of the first ItemVariationData).
func hvarTable(store []byte) []byte {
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
		f := variedFont(t, map[string][]byte{"HVAR": hvarTable(store)})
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
