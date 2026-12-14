package apng

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// TestHostileDimensions is issue #170: canvas and frame sizes, offsets
// and counts of 2^31 and over. With a 32-bit int, int(uint32) turns them
// negative, which can pass "greater than" bounds checks. Run with
// GOARCH=386 to cover that; on 64-bit the same values must also give an
// error or a clean decode, never a panic.
func TestHostileDimensions(t *testing.T) {
	vals := []uint32{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0x80000001, 0xFFFFFFF0, 0xFFFFFFFF}
	// field: chunk type and byte offset of a uint32 in its data.
	fields := []struct {
		chunk string
		off   int
	}{
		{"IHDR", 0}, {"IHDR", 4},
		{"acTL", 0}, {"acTL", 4},
		{"fcTL", 4}, {"fcTL", 8}, {"fcTL", 12}, {"fcTL", 16},
	}
	for _, f := range fields {
		for _, v := range vals {
			data := bombFile(t, 2, 8)
			cs, err := readChunks(data)
			if err != nil {
				t.Fatal(err)
			}
			done := false
			for _, c := range cs { // chunk data aliases data: patch in place
				if c.typ == f.chunk && !done {
					binary.BigEndian.PutUint32(c.data[f.off:], v)
					done = true
				}
			}
			if !done {
				t.Fatalf("no %s chunk", f.chunk)
			}
			name := f.chunk + "+" + string(rune('0'+f.off/4)) + "/" + string(rune('0'+v%10))
			t.Run(name, func(t *testing.T) {
				if _, _, err := (&Decoder{}).DecodeAll(data); err == nil && f.chunk != "acTL" {
					t.Errorf("%s %#x: DecodeAll accepted", f.chunk, v)
				}
				Decode(bytes.NewReader(data)) // must not panic
			})
		}
	}
}
