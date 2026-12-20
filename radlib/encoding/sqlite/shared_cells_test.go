package sqlite

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func bhRecordText(fields ...any) []byte {
	var hdr, body []byte
	for _, f := range fields {
		switch v := f.(type) {
		case string:
			hdr = append(hdr, sqliteVarint(uint64(2*len(v)+13))...)
			body = append(body, v...)
		case int:
			hdr = append(hdr, 1)
			body = append(body, byte(v))
		}
	}
	return append(append([]byte{byte(len(hdr) + 1)}, hdr...), body...)
}

// bhSharedOverflowDB builds a database whose table t has an interior root
// (page 2) with `leaves` leaf children; every leaf has ncell cell pointers all
// pointing at the same cell, and every one of those cells points at the same
// overflow chain of m pages.
func bhSharedOverflowDB(leaves, ncell, m int) []byte {
	const ps = 512
	total := 39 + 508*m // local part is then exactly m = 39 bytes
	pages := 2 + leaves + m
	db := make([]byte, ps*pages)
	p1 := db[:ps]
	copy(p1, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(p1[16:], ps)
	p1[18], p1[19], p1[21], p1[22], p1[23] = 1, 1, 64, 32, 32
	binary.BigEndian.PutUint32(p1[24:], 7)
	binary.BigEndian.PutUint32(p1[28:], uint32(pages))
	binary.BigEndian.PutUint32(p1[44:], 4)
	binary.BigEndian.PutUint32(p1[56:], 1)
	binary.BigEndian.PutUint32(p1[92:], 7)
	rec := bhRecordText("table", "t", "t", 2, "CREATE TABLE t(a)")
	cell := append(sqliteVarint(uint64(len(rec))), 1)
	cell = append(cell, rec...)
	start := ps - len(cell)
	p1[100] = 0x0D
	binary.BigEndian.PutUint16(p1[103:], 1)
	binary.BigEndian.PutUint16(p1[105:], uint16(start))
	binary.BigEndian.PutUint16(p1[108:], uint16(start))
	copy(p1[start:], cell)

	// Page 2: interior root with leaves-1 cells + right pointer.
	p2 := db[ps : 2*ps]
	p2[0] = 0x05
	binary.BigEndian.PutUint16(p2[3:], uint16(leaves-1))
	binary.BigEndian.PutUint32(p2[8:], uint32(2+leaves))
	off := ps
	for i := 0; i < leaves-1; i++ {
		c := binary.BigEndian.AppendUint32(nil, uint32(3+i))
		c = append(c, 1)
		off -= len(c)
		copy(p2[off:], c)
		binary.BigEndian.PutUint16(p2[12+2*i:], uint16(off))
	}
	binary.BigEndian.PutUint16(p2[5:], uint16(off))

	// The record: header [hsize, blob serial type], body = blob.
	firstOvf := uint32(3 + leaves)
	var payload []byte
	for hs := 2; ; hs++ {
		l := total - hs
		st := sqliteVarint(uint64(2*l + 12))
		if 1+len(st) == hs {
			payload = append([]byte{byte(hs)}, st...)
			payload = append(payload, make([]byte, l)...)
			break
		}
	}
	lc := append(sqliteVarint(uint64(total)), 1)
	lc = append(lc, payload[:39]...)
	lc = binary.BigEndian.AppendUint32(lc, firstOvf)
	for li := 0; li < leaves; li++ {
		pg := db[(2+li)*ps : (3+li)*ps]
		pg[0] = 0x0D
		binary.BigEndian.PutUint16(pg[3:], uint16(ncell))
		cs := ps - len(lc)
		binary.BigEndian.PutUint16(pg[5:], uint16(cs))
		copy(pg[cs:], lc)
		for i := 0; i < ncell; i++ {
			binary.BigEndian.PutUint16(pg[8+2*i:], uint16(cs))
		}
	}
	for i := 0; i < m; i++ {
		pg := db[(int(firstOvf)-1+i)*ps : (int(firstOvf)+i)*ps]
		if i+1 < m {
			binary.BigEndian.PutUint32(pg, firstOvf+uint32(i)+1)
		}
	}
	return db
}

// Cells and overflow pages may be used once per scan (#249): cell
// pointers that share one cell, or cells that share one overflow chain,
// made a small file return gigabytes of row data.
func TestSharedCellsAndOverflowRejected(t *testing.T) {
	for _, c := range []struct {
		name                string
		leaves, ncell, ovfl int
	}{
		{"shared cell", 2, 220, 4},
		{"shared overflow chain", 10, 1, 200},
	} {
		data := bhSharedOverflowDB(c.leaves, c.ncell, c.ovfl)
		db, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		tb, err := db.Table("t")
		if err != nil {
			t.Fatal(err)
		}
		var returned int64
		err = tb.Scan(func(r Row) bool {
			if b, ok := r.Values[0].([]byte); ok {
				returned += int64(len(b))
			}
			return true
		})
		if err == nil {
			t.Errorf("%s: scan returned %d bytes from a %d-byte file and no error", c.name, returned, len(data))
		}
		if returned > int64(len(data)) {
			t.Errorf("%s: scan returned %d bytes from a %d-byte file", c.name, returned, len(data))
		}
	}
}
