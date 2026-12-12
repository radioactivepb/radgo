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
