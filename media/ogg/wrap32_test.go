package ogg

import (
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

// TestVorbisCommentsWrap is issue #165 (Addendum 20, V2b): on 32-bit
// targets a vendor or comment length near 2^31 made 4+length wrap
// negative, pass the bounds check and panic.
func TestVorbisCommentsWrap(t *testing.T) {
	for _, l := range []uint32{0x7FFFFFF8, 0x7FFFFFFC, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFC, 0xFFFFFFFF} {
		// vendor length l
		p := binary.LittleEndian.AppendUint32([]byte("OpusTags"), l)
		p = append(p, 0, 0, 0, 0, 0, 0, 0, 0)
		Comments(media.Track{Codec: media.CodecOpus}, p)
		// one comment of length l
		p = binary.LittleEndian.AppendUint32([]byte("OpusTags"), 0)
		p = binary.LittleEndian.AppendUint32(p, 1)
		p = binary.LittleEndian.AppendUint32(p, l)
		p = append(p, "abcdefgh"...)
		if got := Comments(media.Track{Codec: media.CodecOpus}, p); len(got) != 0 {
			t.Errorf("length %#x: comments %q", l, got)
		}
	}
}
