package mimesniff

import (
	"encoding/binary"
	"testing"
)

// TestMP4BoxSizeNear2p31 is issue #170: an ftyp box size of 2^31 and
// over becomes negative as a 32-bit int. It must never match, or panic
// in the brand scan. Run with GOARCH=386 to cover that.
//
// The "mp42" major brand case reaches the early major-brand return: on
// 386 isMP4 used to accept it because a negative size passed the
// "len(b) < size" check.
func TestMP4BoxSizeNear2p31(t *testing.T) {
	for _, size := range []uint32{0x7FFFFFF0, 0x7FFFFFFC, 0x80000000, 0x80000004, 0xFFFFFFF0, 0xFFFFFFFC} {
		for _, major := range []string{"isom", "mp42"} {
			b := make([]byte, 32)
			binary.BigEndian.PutUint32(b, size)
			copy(b[4:], "ftyp"+major)
			copy(b[24:], "mp42")
			if isMP4(b) {
				t.Errorf("size %#x, major %s: matched a box larger than the data", size, major)
			}
		}
	}
	// Control: the same box with a size that fits must match.
	b := make([]byte, 32)
	binary.BigEndian.PutUint32(b, 32)
	copy(b[4:], "ftypmp42")
	if !isMP4(b) {
		t.Error("valid 32-byte mp42 box did not match")
	}
}
