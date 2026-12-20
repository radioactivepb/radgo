package ntlm

import (
	"encoding/binary"
	"testing"
)

// TestChallengeOffsetWrap is issue #165 (Addendum 20, V2a): on 32-bit
// targets a security buffer offset near 2^31 made offset+length wrap
// negative, pass the bounds check and panic.
func TestChallengeOffsetWrap(t *testing.T) {
	for _, off := range []uint32{0x7FFFFFF8, 0x7FFFFFFF, 0x80000000, 0xFFFFFFF8, 0xFFFFFFFF} {
		msg := make([]byte, 48)
		copy(msg, signature)
		binary.LittleEndian.PutUint32(msg[8:], 2)
		binary.LittleEndian.PutUint16(msg[12:], 16) // target name length
		binary.LittleEndian.PutUint32(msg[16:], off)
		binary.LittleEndian.PutUint16(msg[40:], 16) // target info length
		binary.LittleEndian.PutUint32(msg[44:], off)
		if c, err := ParseChallenge(msg); err == nil && (c.TargetName != nil || c.TargetInfo != nil) {
			t.Errorf("offset %#x: buffers accepted", off)
		}
	}
}
