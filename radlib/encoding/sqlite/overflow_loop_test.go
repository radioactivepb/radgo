package sqlite

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// selfLoopDB builds a two-page database whose sqlite_schema cell claims a
// payload of size bytes and whose overflow page points to itself. The header
// claims 2^31-1 pages and passes the change-counter check.
func selfLoopDB(size uint64) []byte {
	const ps = 512
	u := ps
	x := u - 35
	m := (u-12)*32/255 - 23
	k := m + int((size-uint64(m))%uint64(u-4))
	local := m
	if k <= x {
		local = k
	}
	cell := []byte{}
	cell = append(cell, sqliteVarint(size)...)
	cell = append(cell, 1)
	cell = append(cell, make([]byte, local)...)
	cell = binary.BigEndian.AppendUint32(cell, 2)
	p1 := make([]byte, ps)
	copy(p1, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(p1[16:], ps)
	p1[18], p1[19], p1[21], p1[22], p1[23] = 1, 1, 64, 32, 32
	binary.BigEndian.PutUint32(p1[24:], 7)
	binary.BigEndian.PutUint32(p1[28:], 0x7fffffff)
	binary.BigEndian.PutUint32(p1[44:], 4)
	binary.BigEndian.PutUint32(p1[56:], 1)
	binary.BigEndian.PutUint32(p1[92:], 7)
	start := ps - len(cell)
	p1[100] = 0x0D
	binary.BigEndian.PutUint16(p1[103:], 1)
	binary.BigEndian.PutUint16(p1[105:], uint16(start))
	binary.BigEndian.PutUint16(p1[108:], uint16(start))
	copy(p1[start:], cell)
	p2 := make([]byte, ps)
	binary.BigEndian.PutUint32(p2, 2)
	return append(p1, p2...)
}

func sqliteVarint(v uint64) []byte {
	if v <= 0x7f {
		return []byte{byte(v)}
	}
	var out []byte
	first := true
	for v != 0 {
		b := byte(v & 0x7f)
		v >>= 7
		if !first {
			b |= 0x80
		}
		out = append(out, b)
		first = false
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// A self-referencing overflow page in a file whose header claims a huge page
// count must be rejected, not followed until memory runs out.
func TestOverflowSelfLoop(t *testing.T) {
	for _, size := range []uint64{4_000_000_000, 100_000, 2000} {
		b := selfLoopDB(size)
		_, err := Open(bytes.NewReader(b), int64(len(b)), nil)
		if err == nil {
			t.Fatalf("size %d: Open succeeded on a looping overflow chain", size)
		}
	}
}
