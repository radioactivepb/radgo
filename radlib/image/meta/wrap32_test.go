package meta

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// TestPNGChunkLengthWrap is issue #165 (Addendum 20, V2c): on 32-bit
// targets a chunk length near 2^31 made p+12+n wrap negative, pass the
// bounds check and panic.
func TestPNGChunkLengthWrap(t *testing.T) {
	for _, n := range []uint32{0x7FFFFFF0, 0x7FFFFFF4, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFF} {
		b := binary.BigEndian.AppendUint32([]byte("\x89PNG\r\n\x1a\n"), n)
		b = append(b, "IHDR0000"...)
		var out bytes.Buffer
		Strip(&out, bytes.NewReader(b))
		Rewrite(&out, bytes.NewReader(b), Edit{Remove: CommentBlock})
	}
}

// TestExtendedXMPLengthMismatch: two extended-XMP segments with the same
// GUID but different full lengths. The buffer is sized by the first, so
// the second (full 1000, offset 500) copied past its end and panicked on
// every platform (review of #165, comment 5070).
func TestExtendedXMPLengthMismatch(t *testing.T) {
	seg := func(full, off uint32, data string) []byte {
		p := []byte(sigXMPExt)
		p = append(p, bytes.Repeat([]byte{'A'}, 32)...)
		p = binary.BigEndian.AppendUint32(p, full)
		p = binary.BigEndian.AppendUint32(p, off)
		p = append(p, data...)
		s := []byte{0xFF, 0xE1}
		s = binary.BigEndian.AppendUint16(s, uint16(len(p)+2))
		return append(s, p...)
	}
	b := []byte{0xFF, 0xD8}
	b = append(b, seg(10, 0, "0123456789")...)
	b = append(b, seg(1000, 500, "x")...)
	b = append(b, 0xFF, 0xD9)
	if _, err := ReadBytes(b); err != nil {
		t.Fatal(err)
	}
}
