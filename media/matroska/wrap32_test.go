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

// TestUnlaceEBMLWrap: 255 laces of 8,500,000 bytes each (first size, then
// 254 zero deltas) sum past 2^31; on 32-bit the running total wrapped and
// the slicing loop panicked.
func TestUnlaceEBMLWrap(t *testing.T) {
	p := []byte{255, 0x10, 0x81, 0xB3, 0x20} // 256 frames, first size 8,500,000
	p = append(p, bytes.Repeat([]byte{0xBF}, 254)...)
	p = append(p, make([]byte, 8500000)...)
	if _, err := unlace(p, 3); err == nil {
		t.Error("oversized EBML laces accepted")
	}
}
