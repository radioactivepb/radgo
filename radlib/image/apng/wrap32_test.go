package apng

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

// TestHostileDimensions is issue #170: canvas and frame sizes, offsets
// and counts of 2^31 and over. With a 32-bit int, int(uint32) turns them
// negative, which can pass "greater than" bounds checks. Run with
// GOARCH=386 to cover that; on 64-bit the same values must also give an
// error or a clean decode, never a panic.
//
// The fcTL cases patch the second frame as well as the first: the first
// frame is the default image, which parse requires to cover the canvas,
// so a hostile value there is rejected before the frame-bounds checks
// run. Only a later frame reaches them.
func TestHostileDimensions(t *testing.T) {
	vals := []uint32{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0x80000001, 0xFFFFFFF0, 0xFFFFFFFF}
	// field: chunk type, which one of that type (0 = first), and byte
	// offset of a uint32 in its data. fcTL: 4 width, 8 height,
	// 12 x offset, 16 y offset.
	fields := []struct {
		chunk string
		nth   int
		off   int
	}{
		{"IHDR", 0, 0}, {"IHDR", 0, 4},
		{"acTL", 0, 0}, {"acTL", 0, 4},
		{"fcTL", 0, 4}, {"fcTL", 0, 8}, {"fcTL", 0, 12}, {"fcTL", 0, 16},
		{"fcTL", 1, 4}, {"fcTL", 1, 8}, {"fcTL", 1, 12}, {"fcTL", 1, 16},
	}
	for _, f := range fields {
		for _, v := range vals {
			data := bombFile(t, 2, 8)
			cs, err := readChunks(data)
			if err != nil {
				t.Fatal(err)
			}
			seen, done := 0, false
			for _, c := range cs { // chunk data aliases data: patch in place
				if c.typ != f.chunk || done {
					continue
				}
				if seen == f.nth {
					binary.BigEndian.PutUint32(c.data[f.off:], v)
					done = true
				}
				seen++
			}
			if !done {
				t.Fatalf("no %s chunk #%d", f.chunk, f.nth)
			}
			t.Run(fmt.Sprintf("%s#%d@%d=%#x", f.chunk, f.nth, f.off, v), func(t *testing.T) {
				if _, _, err := (&Decoder{}).DecodeAll(data); err == nil && f.chunk != "acTL" {
					t.Errorf("%s #%d @%d %#x: DecodeAll accepted", f.chunk, f.nth, f.off, v)
				}
				Decode(bytes.NewReader(data)) // must not panic
			})
		}
	}
}
