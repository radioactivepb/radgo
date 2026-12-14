package mimesniff

import (
	"encoding/binary"
	"testing"
)

// TestMP4BoxSizeNear2p31 is issue #170: an ftyp box size of 2^31 and
// over becomes negative as a 32-bit int. It must never match, or panic
// in the brand scan. Run with GOARCH=386 to cover that.
func TestMP4BoxSizeNear2p31(t *testing.T) {
	for _, size := range []uint32{0x7FFFFFF0, 0x7FFFFFFC, 0x80000000, 0x80000004, 0xFFFFFFF0, 0xFFFFFFFC} {
		b := make([]byte, 32)
		binary.BigEndian.PutUint32(b, size)
		copy(b[4:], "ftypisom")
		copy(b[24:], "mp42")
		if isMP4(b) {
			t.Errorf("size %#x: matched a box larger than the data", size)
		}
	}
}
