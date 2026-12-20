package sfnt

import (
	"encoding/binary"
	"testing"
)

// Counts read as 32-bit values must not go negative in a 32-bit int,
// which read no cmap groups and no Apple kern subtables under GOARCH=386
// where 64-bit builds clamp the count to the table.
func TestCountsPast2G(t *testing.T) {
	be := binary.BigEndian
	c := be.AppendUint16(nil, 12)
	c = be.AppendUint16(c, 0)
	c = be.AppendUint32(c, 28)
	c = be.AppendUint32(c, 0)
	c = be.AppendUint32(c, 0x80000000) // nGroups
	c = be.AppendUint32(c, 'A')
	c = be.AppendUint32(c, 'A')
	c = be.AppendUint32(c, 5)
	if g := (cmapTable{sub: c, format: 12}).lookup('A'); g != 5 {
		t.Errorf("cmap 12: A = glyph %d, want 5", g)
	}

	k := be.AppendUint32(nil, 0x00010000)
	k = be.AppendUint32(k, 0x80000000) // nTables
	k = be.AppendUint32(k, 8+8+6)      // one format 0 subtable, one pair
	k = be.AppendUint16(k, 0)          // coverage: horizontal, format 0
	k = be.AppendUint16(k, 0)
	k = be.AppendUint16(k, 1) // nPairs
	k = append(k, 0, 0, 0, 0, 0, 0)
	k = be.AppendUint16(k, 1)
	k = be.AppendUint16(k, 2)
	k = be.AppendUint16(k, uint16(0x10000-40))
	if v := kernTable(k, 1, 2); v != -40 {
		t.Errorf("Apple kern = %d, want -40", v)
	}
}
