package sfnt

import (
	"encoding/binary"
	"testing"
)

// be16 appends big-endian 16-bit values.
func be16(b []byte, v ...int) []byte {
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, uint16(x))
	}
	return b
}

// gposKernTable builds a GPOS table whose 'kern' feature has one lookup
// holding the given PairPos subtables.
func gposKernTable(subs ...[]byte) []byte {
	const featList = 10
	const lookupList = featList + 2 + 6 + 6
	b := be16(nil, 1, 0, 0, featList, lookupList)
	b = be16(b, 1)
	b = append(b, "kern"...)
	b = be16(b, 8, 0, 1, 0) // Feature at 8: params, 1 lookup, index 0
	b = be16(b, 1, 4)       // LookupList: 1 lookup at 4
	lookup := 6 + 2*len(subs)
	b = be16(b, 2, 0, len(subs))
	off := lookup
	for _, s := range subs {
		b = be16(b, off)
		off += len(s)
	}
	for _, s := range subs {
		b = append(b, s...)
	}
	return b
}

// pairFmt1 is a format 1 PairPos subtable giving the pair a, b an x
// advance adjustment of v.
func pairFmt1(a, b, v int) []byte {
	t := be16(nil, 1, 12, 4, 0, 1, 18) // format, coverage, formats, 1 set at 18
	t = be16(t, 1, 1, a)               // Coverage format 1
	return be16(t, 1, b, v)            // PairSet: 1 record
}

// pairFmt2 is a format 2 PairPos subtable with two classes on each side,
// a and b in class 1, giving class pair (1, 1) an x advance of v.
func pairFmt2(a, b, v int) []byte {
	t := be16(nil, 2, 24, 4, 0, 30, 38, 2, 2)
	t = be16(t, 0, 0, 0, v) // class pairs (0,0) (0,1) (1,0) (1,1)
	t = be16(t, 1, 1, a)    // Coverage
	t = be16(t, 1, a, 1, 1) // ClassDef1 format 1: a is class 1
	return be16(t, 1, b, 1, 1)
}

// TestGPOSKernMalformed checks that a malformed kern subtable drops GPOS
// kerning, as HarfBuzz's sanitizer drops the whole GPOS table, so Kern
// falls back to the kern table. HarfBuzz 15.0.0 (uharfbuzz 0.57.0) gives
// AV no kerning for the truncated format 1 and format 2 cases.
func TestGPOSKernMalformed(t *testing.T) {
	const a, b = 1, 2
	truncSet := pairFmt1(a, b, -80)
	copy(truncSet[18:], be16(nil, 0x7fff)) // PairSet count past the end
	truncMatrix := pairFmt2(a, b, -50)
	copy(truncMatrix[14:], be16(nil, 0xffff)) // class2Count past the end

	// A matrix of 2049 x 32768 records of 64 bytes: the offset of class
	// pair (2048, 0) is 2^32 + 16, which wraps to record 0 in 32-bit int.
	wrap := be16(nil, 2, 80, 0xffff, 0xffff, 86, 94, 2049, 32768)
	rec := make([]byte, 64)
	copy(rec[4:], be16(nil, -30)) // record 0: first glyph's x advance
	wrap = append(wrap, rec...)
	wrap = be16(wrap, 1, 1, a)
	wrap = be16(wrap, 1, a, 1, 2048)
	wrap = be16(wrap, 1, b, 1, 0)

	nullSet := pairFmt1(a, 12, -80) // glyph 12: the coverage offset
	copy(nullSet[10:], be16(nil, 0))

	tests := []struct {
		name string
		subs [][]byte
		ok   bool
		want int
	}{
		{"format 1", [][]byte{pairFmt1(a, b, -80), pairFmt2(a, b, -50)}, true, -80},
		{"format 2", [][]byte{pairFmt2(a, b, -50), pairFmt1(a, b, -80)}, true, -50},
		{"truncated pair set", [][]byte{truncSet, pairFmt2(a, b, -50)}, false, 0},
		{"truncated class matrix", [][]byte{truncMatrix, pairFmt1(a, b, -80)}, false, 0},
		{"32-bit offset wrap", [][]byte{wrap}, false, 0},
	}
	for _, tc := range tests {
		k := parseGPOSKern(gposKernTable(tc.subs...))
		if k.ok != tc.ok {
			t.Errorf("%s: ok = %v, want %v", tc.name, k.ok, tc.ok)
		}
		f := &Font{gpos: k}
		if got := f.Kern(a, b); got != tc.want {
			t.Errorf("%s: Kern = %d, want %d", tc.name, got, tc.want)
		}
	}

	// A null PairSet offset is an empty set, not the subtable itself.
	k := parseGPOSKern(gposKernTable(nullSet))
	if got := (&Font{gpos: k}).Kern(a, 12); got != 0 {
		t.Errorf("null pair set: Kern = %d, want 0", got)
	}
}
