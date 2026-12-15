package pdf

import "testing"

// Nested or overlapping cidranges must not hide a range that contains the
// code.
func TestCIDRangeNested(t *testing.T) {
	c := parseCMap([]byte(`1 begincodespacerange <0000> <ffff> endcodespacerange
2 begincidrange
<0064> <00c8> 1000
<0032> <012c> 2000
endcidrange`), nil)
	for _, tc := range []struct {
		code uint32
		cid  uint32
		ok   bool
	}{
		{0x3c, 2000 + 0x3c - 0x32, true},   // only in the wide range
		{0x70, 2000 + 0x70 - 0x32, true},   // in both: one of them answers
		{0x100, 2000 + 0x100 - 0x32, true}, // above the narrow range
		{0x10, 0, false},
		{0x200, 0, false},
	} {
		cid, ok := c.lookupCID(tc.code, 2)
		if ok != tc.ok || ok && tc.code != 0x70 && cid != tc.cid {
			t.Errorf("lookupCID(%#x) = %d, %v; want %d, %v", tc.code, cid, ok, tc.cid, tc.ok)
		}
	}
}
