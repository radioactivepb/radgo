package mpegts

import (
	"slices"
	"testing"
)

func TestMPEGFrames(t *testing.T) {
	code := func(c byte, rest ...byte) []byte { return append([]byte{0, 0, 1, c}, rest...) }
	sequence := code(0xb3, 0x14, 0x00, 0xf0, 0x13)
	group := code(0xb8, 0, 8, 0, 0)
	picture := func(kind byte) []byte { return code(0x00, 0, kind<<3, 0xff, 0xf8) }
	structure := func(s byte) []byte { return code(0xb5, 0x8f, 0xff, 0xf0|s, 0) }
	slice := code(0x01, 1, 2, 3)

	frames := [][]byte{
		slices.Concat(sequence, group, picture(1), structure(3), slice),
		slices.Concat(picture(2), structure(3), slice),
		// Two fields: an I field and then a P field.
		slices.Concat(sequence, picture(1), structure(1), slice, picture(2), structure(2), slice),
		slices.Concat(group, picture(3), slice), // MPEG-1 has no extension
		slices.Concat(picture(3), slice),
	}
	data := slices.Concat(frames...)
	for i, want := range frames {
		n := mpegFrame(data)
		if !slices.Equal(data[:n], want) {
			t.Fatalf("frame %d: %d bytes, want %d", i, n, len(want))
		}
		data = data[n:]
	}
	if len(data) != 0 {
		t.Fatalf("%d bytes left", len(data))
	}
}
