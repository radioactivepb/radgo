package mp4

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// wrapCounts are 32-bit counts that are negative as an int on 32-bit
// targets, or near the int limit there.
var wrapCounts = []uint32{0x7FFFFFFF, 0x80000000, 0xC0000000, 0xFFFFFFFF}

// TestStcoCountWrap is issue #165 (Addendum 20, V2d): on 32-bit targets a
// stco entry count of 2^31 or more became a negative int, passed the
// bounds check and reached make.
func TestStcoCountWrap(t *testing.T) {
	src, err := os.ReadFile("testdata/small.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range wrapCounts {
		b := append([]byte(nil), src...)
		i := bytes.Index(b, []byte("stco"))
		binary.BigEndian.PutUint32(b[i+8:], n)
		NewReader(bytes.NewReader(b))
	}
}

// TestSampleTableCountWrap covers the stz2, stco, co64 and (found in the
// #165 pattern sweep) stsc counts directly; small.mp4 has neither stz2 nor
// co64.
func TestSampleTableCountWrap(t *testing.T) {
	full := func(fields ...uint32) []byte {
		b := []byte{0, 0, 0, 0} // version and flags
		for _, f := range fields {
			b = binary.BigEndian.AppendUint32(b, f)
		}
		return append(b, make([]byte, 64)...)
	}
	for _, n := range wrapCounts {
		for _, field := range []uint32{4, 8, 16} {
			var ts trackState
			if err := ts.parseStbl([]child{{typ: "stz2", data: full(field, n)}}, 1<<20, 1<<26); err == nil {
				t.Errorf("stz2 count %#x field %d: no error", n, field)
			}
		}
		var ts trackState
		ss := []child{{typ: "stsz", data: full(1, 1)}, {typ: "stco", data: full(1, 0)}, {typ: "stsc", data: full(n)}}
		if err := ts.parseStbl(ss, 1<<20, 1<<26); err == nil {
			t.Errorf("stsc count %#x: no error", n)
		}
		for _, typ := range []string{"stco", "co64"} {
			var ts trackState
			ss := []child{{typ: "stsz", data: full(1, 1)}, {typ: typ, data: full(n)}}
			if err := ts.parseStbl(ss, 1<<20, 1<<26); err == nil {
				t.Errorf("%s count %#x: no error", typ, n)
			}
		}
	}
}

// TestStz2LargeBox: a valid stz2 box with 2^28 bytes after its header. Their bit length
// (left*8) is 2^31, which is negative as a 32-bit int, so without the
// int64 product the box was refused on 32-bit targets. The buffer is
// never written, so its pages stay untouched.
func TestStz2LargeBox(t *testing.T) {
	b := []byte{0, 0, 0, 0}
	b = binary.BigEndian.AppendUint32(b, 4) // field size
	b = binary.BigEndian.AppendUint32(b, 1) // sample count
	stz2 := make([]byte, 12+1<<28)          // 1<<28 bytes after the header
	copy(stz2, b)
	u32s := func(v ...uint32) []byte {
		b := []byte{0, 0, 0, 0}
		for _, x := range v {
			b = binary.BigEndian.AppendUint32(b, x)
		}
		return b
	}
	ss := []child{{typ: "stz2", data: stz2}, {typ: "stco", data: u32s(1, 0)}, {typ: "stsc", data: u32s(1, 1, 1, 1)}}
	var ts trackState
	if err := ts.parseStbl(ss, 1<<20, 1<<26); err != nil {
		t.Fatal(err)
	}
	if len(ts.samples) != 1 {
		t.Errorf("%d samples, want 1", len(ts.samples))
	}
}
