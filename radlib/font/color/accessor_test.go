package color

import (
	"math"
	"testing"
)

// The bounds checks of the data accessors must not overflow: off+n
// wrapped negative for off near the int maximum (2^31 on 32-bit) and
// the read then indexed out of range.
func TestAccessorsNearMaxInt(t *testing.T) {
	d := data{1, 2, 3, 4, 5, 6, 7, 8}
	for _, off := range []int{-1, len(d), math.MaxInt - 3, math.MaxInt - 2, math.MaxInt - 1, math.MaxInt, math.MaxInt32 - 2} {
		if d.u8(off) != 0 || d.u16(off) != 0 || d.u24(off) != 0 || d.u32(off) != 0 {
			t.Errorf("read at %d not zero", off)
		}
	}
	if d.u8(7) != 8 || d.u16(6) != 0x0708 || d.u24(5) != 0x060708 || d.u32(4) != 0x05060708 {
		t.Error("reads at the end of the data are wrong")
	}
	if d.u16(7) != 0 || d.u24(6) != 0 || d.u32(5) != 0 {
		t.Error("reads past the end of the data are not zero")
	}
}
