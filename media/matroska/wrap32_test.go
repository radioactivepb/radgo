package matroska

import (
	"bytes"
	"testing"
)

// TestUnlaceXiphWrap is issue #165 (Addendum 20, V2e): on 32-bit targets
// a Xiph lace size of 255 x 8,421,505 (over 2^31) wrapped the running
// total negative, passed the bounds check and panicked.
func TestUnlaceXiphWrap(t *testing.T) {
	p := append([]byte{1}, bytes.Repeat([]byte{0xFF}, 8421505)...)
	if _, err := unlace(append(p, 0, 'x'), 1); err == nil {
		t.Error("oversized lace accepted")
	}
	// Two laces whose sizes each fit but whose sum is over 2^31.
	p = append([]byte{2}, bytes.Repeat([]byte{0xFF}, 4210753)...)
	p = append(p, 0)
	p = append(p, bytes.Repeat([]byte{0xFF}, 4210753)...)
	if _, err := unlace(append(p, 0, 'x'), 1); err == nil {
		t.Error("oversized laces accepted")
	}
}
