package ogg

import (
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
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

// TestXiphUnlaceWrap is issue #165: on 32-bit targets lace sizes whose
// sum passes 2^31 wrapped the int total negative, passed the bounds
// check and panicked in the slicing loop.
func TestXiphUnlaceWrap(t *testing.T) {
	const run = 4210753 // 4210753*255 > 2^30, two of them > 2^31
	b := make([]byte, 0, 2+2*(run+1))
	b = append(b, 2)
	for range 2 {
		for range run {
			b = append(b, 0xFF)
		}
		b = append(b, 0)
	}
	b = append(b, 'x')
	if _, err := XiphUnlace(b); err == nil {
		t.Fatal("oversized lace sizes accepted")
	}
}
