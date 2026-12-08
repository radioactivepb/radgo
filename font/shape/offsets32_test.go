package shape

import (
	"encoding/binary"
	"testing"
)

// Offsets read as 32-bit values must not go negative in a 32-bit int:
// a long loca entry of 0x80000000 and an Apple kern subtable length that
// wraps the end offset both sliced out of range under GOARCH=386.
func TestOffsetsPast2GB(t *testing.T) {
	be := binary.BigEndian
	f := loadTestFont(t)
	g, _ := f.nominalGlyph('a')
	f.locaLong = true
	f.loca = make(data, 4*f.numGlyphs()+4)
	be.PutUint32(f.loca[4*g:], 0x80000000)
	be.PutUint32(f.loca[4*g+4:], 10)
	if ext, ok := f.extents(g); !ok || ext != (extents{}) {
		t.Errorf("extents = %+v, %v; want empty", ext, ok)
	}

	k := be.AppendUint32(nil, 0x00010000)
	k = be.AppendUint32(k, 1)
	k = be.AppendUint32(k, 0x7ffffff8) // length: 8 + length wraps
	k = append(k, 0, 0, 0, 0, 0, 0, 0, 0)
	if subs := kernSubtables(data(k)); len(subs) != 0 {
		t.Errorf("%d subtables from a subtable longer than the table", len(subs))
	}

	// A table count of 2^31 was negative, so no subtable was read.
	k = be.AppendUint32(nil, 0x00010000)
	k = be.AppendUint32(k, 0x80000000)
	k = be.AppendUint32(k, 16) // one format 0 subtable with no pairs
	k = append(k, make([]byte, 12)...)
	if subs := kernSubtables(data(k)); len(subs) != 1 {
		t.Errorf("%d subtables, want 1", len(subs))
	}
}

// A cmap 14 record count of 390451570 made the binary search read at
// 10+11*m = 0x7ffffffd, where off+3 wrapped negative on 32-bit and u24
// panicked. Counts are now bounded by the table's length.
func TestCmap14HugeCount(t *testing.T) {
	be := binary.BigEndian
	f := loadTestFont(t)
	ga, _ := f.nominalGlyph('a')
	// The record count, the default UVS count, the non-default count.
	for _, at := range []int{6, 21, 29} {
		c := cmap14Seed(uint16(ga))
		be.PutUint32(c[at:], 390451570)
		f.cmap14 = data(c)
		f.variationGlyph('a', 0xfe00)
		f.variationGlyph('e', 0xfe00)
	}
}
