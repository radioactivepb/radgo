package sfnt

import (
	"math"
	"testing"
)

// TestPrivateRegionWrap is issue #165 (Addendum 20, V2f): on 32-bit
// targets a Private DICT offset and size near 2^31 made off+size wrap
// negative, pass the bounds check and panic.
func TestPrivateRegionWrap(t *testing.T) {
	d := make([]byte, 64)
	for _, tc := range [][2]int{{math.MaxInt32, math.MaxInt32}, {1, math.MaxInt32}, {math.MaxInt32, 1}, {math.MaxInt, 1}, {1, math.MaxInt}} {
		if _, err := privateRegion(d, tc[0], tc[1], false); err == nil {
			t.Errorf("size %d off %d: accepted", tc[0], tc[1])
		}
	}
}

// TestEncodingLenWrap is from the #165 pattern sweep: a CFF Encoding
// offset (a Top DICT operand, up to 2^31-1) near the int limit made off+2
// wrap negative on 32-bit targets, pass the bounds check and panic.
func TestEncodingLenWrap(t *testing.T) {
	d := make([]byte, 64)
	for _, off := range []int{math.MaxInt32 - 1, math.MaxInt32, math.MaxInt} {
		if _, err := encodingLen(d, off); err == nil {
			t.Errorf("offset %d: accepted", off)
		}
	}
}

// TestNegativeTableOffset: a negative FDSelect or charset offset (a DICT
// operand such as 29 ff ff ff ff) indexed d[-1] and panicked on every
// platform (review of #165, comment 5070).
func TestNegativeTableOffset(t *testing.T) {
	d := make([]byte, 64)
	for _, off := range []int{-1, math.MinInt32} {
		if _, err := fdSelectLen(d, off, 4); err == nil {
			t.Errorf("fdSelectLen off %d: accepted", off)
		}
		if _, err := charsetLen(d, off, 4); err == nil {
			t.Errorf("charsetLen off %d: accepted", off)
		}
	}
}
