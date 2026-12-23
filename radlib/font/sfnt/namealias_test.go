package sfnt

import (
	"encoding/binary"
	"io"
	"runtime"
	"testing"
)

type bytesReaderAt []byte

func (b bytesReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(b)) {
		return 0, io.EOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Regression test for #276: Name decoded every matching record before
// comparing scores, so 5460 records aliasing one 64 KB string cost about
// 5460 x 64 KB of decoding (and allocation) per call, 4 s per ReadInfo.
func TestNameAliasedRecordsDecodedOnce(t *testing.T) {
	const count = 5460
	const strLen = 65534
	for _, lang := range []uint16{0x409, 0x40c} { // best score; lower score, so no early stop
		var n []byte
		n = binary.BigEndian.AppendUint16(n, 0)
		n = binary.BigEndian.AppendUint16(n, count)
		n = binary.BigEndian.AppendUint16(n, uint16(6+12*count))
		for i := 0; i < count; i++ {
			n = binary.BigEndian.AppendUint16(n, 3)      // platform
			n = binary.BigEndian.AppendUint16(n, 1)      // encoding
			n = binary.BigEndian.AppendUint16(n, lang)   // language
			n = binary.BigEndian.AppendUint16(n, 1)      // name id (family)
			n = binary.BigEndian.AppendUint16(n, strLen) // length
			n = binary.BigEndian.AppendUint16(n, 0)      // offset
		}
		n = append(n, make([]byte, strLen)...)
		b := ottoCFF(cidCFFAliasedPrivate(1, 10, 0), map[string][]byte{"name": n})
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		info, _, err := ReadInfo(bytesReaderAt(b), 0)
		runtime.ReadMemStats(&m1)
		if err != nil {
			t.Fatal(err)
		}
		if len(info.Family) != strLen/2 {
			t.Fatalf("lang %#x: family of %d runes, want %d", lang, len(info.Family), strLen/2)
		}
		if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > 16<<20 {
			t.Fatalf("lang %#x: ReadInfo of a %d-byte font allocated %d MiB", lang, len(b), alloc>>20)
		}
	}
}

// The other family names Scan keeps are bounded however many records a
// name table has and however long they are (#164).
func TestOtherFamiliesBounded(t *testing.T) {
	const count = 4000
	long := make([]byte, 2*count)
	for i := range long {
		long[i] = 'a'
	}
	table := binary.BigEndian.AppendUint16(nil, 0)
	table = binary.BigEndian.AppendUint16(table, count)
	table = binary.BigEndian.AppendUint16(table, 6+12*count)
	for i := 0; i < count; i++ {
		// Each record is a different, ever longer, part of one string.
		for _, v := range []int{3, 1, 0x409, 1, 2 * (i + 1), 0} {
			table = binary.BigEndian.AppendUint16(table, uint16(v))
		}
	}
	f := &Font{tables: map[uint32]data{tag("name"): append(table, long...)}}
	names := f.otherFamilies("")
	size := 0
	for _, n := range names {
		size += len(n)
	}
	if len(names) == 0 || size > maxFamilyBytes {
		t.Errorf("%d names, %d bytes; want some, at most %d bytes", len(names), size, maxFamilyBytes)
	}
}
