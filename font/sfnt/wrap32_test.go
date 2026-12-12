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
