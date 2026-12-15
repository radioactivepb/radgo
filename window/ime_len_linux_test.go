package window

import "testing"

// Radui-go issue #176: a delete_surrounding_text length of 2^31 or more
// became a negative int on 32-bit targets.
func TestIMELenNeverNegative(t *testing.T) {
	for _, n := range []uint32{0, 5, 0x7fffffff, 0x80000000, 0xffffffff} {
		if got := imeLen(n); got < 0 || uint64(got) > uint64(n) {
			t.Errorf("imeLen(%#x) = %d", n, got)
		}
	}
}
