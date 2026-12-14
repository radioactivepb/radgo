package sfnt

import (
	"encoding/binary"
	"testing"
)

// Long gvar offsets of 2^31 and up must not wrap on GOARCH=386 into bytes
// inside the table: the glyph has no data on every platform.
func TestGvarLongOffsetsNoWrap(t *testing.T) {
	build := func(dataStart, start, end uint32) *gvarTable {
		var h []byte
		h = app16(h, 1)
		h = app16(h, 0)
		h = app16(h, 0) // axisCount
		h = app16(h, 0) // sharedTupleCount
		h = app32(h, 0) // sharedTuplesOffset
		h = app16(h, 1) // glyphCount
		h = app16(h, 1) // flags: long offsets
		h = binary.BigEndian.AppendUint32(h, dataStart)
		h = binary.BigEndian.AppendUint32(h, start)
		h = binary.BigEndian.AppendUint32(h, end)
		h = append(h, make([]byte, 64)...)
		g := parseGvar(data(h), 0)
		if g == nil {
			t.Fatal("parseGvar failed")
		}
		return g
	}
	// dataStart+start wraps to 0 in an int32; end-start is 16.
	if got := build(0x80000000, 0x80000000, 0x80000010).glyph(0); got != nil {
		t.Errorf("glyph data out of the table resolved to %d bytes", len(got))
	}
	// An in-range glyph still resolves (the data starts at byte 28).
	if got := build(28, 4, 20).glyph(0); len(got) != 16 {
		t.Errorf("in-range glyph: %d bytes, want 16", len(got))
	}
}

// OS/2 v2 with sxHeight and sCapHeight 0 still has the values that MVAR's
// xhgt and cpht vary, as in HarfBuzz.
func TestMetricsMVARFromZeroXHeight(t *testing.T) {
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	os2 := append([]byte(nil), tables["OS/2"]...)
	if len(os2) < 90 {
		t.Skip("test font's OS/2 is shorter than v2")
	}
	os2[0], os2[1] = 0, 2
	copy(os2[86:90], []byte{0, 0, 0, 0})
	tables["OS/2"] = os2
	var mvar []byte
	mvar = app16(mvar, 1)
	mvar = app16(mvar, 0)
	mvar = app16(mvar, 0)
	mvar = app16(mvar, 8) // record size
	mvar = app16(mvar, 2) // two records, sorted by tag
	mvar = app16(mvar, 28)
	mvar = append(mvar, "cpht"...)
	mvar = app32(mvar, 0)
	mvar = append(mvar, "xhgt"...)
	mvar = app32(mvar, 0)
	tables["MVAR"] = append(mvar, wghtStore(true, 100)...)
	f, err := Parse(assemble(tables, false))
	if err != nil {
		t.Fatal(err)
	}
	if m := f.Metrics(); m.XHeight != 0 || m.CapHeight != 0 {
		t.Fatalf("default metrics x/cap = %d/%d, want 0/0", m.XHeight, m.CapHeight)
	}
	m := f.Instance(map[string]float64{"wght": 900}).Metrics()
	if m.XHeight <= 0 || m.CapHeight <= 0 {
		t.Errorf("varied x/cap height = %d/%d, want the MVAR deltas", m.XHeight, m.CapHeight)
	}
}
