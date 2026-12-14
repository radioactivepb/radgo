package snappy

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

// hostileLengths are declared lengths around 2^31 and 2^32 (issue #170).
// With a 32-bit int, int(uint32) turns the upper ones negative, which
// passes "greater than" bounds checks and panics in make or a slice
// expression. Run with GOARCH=386 to cover that; on 64-bit the same
// values must give the same errors.
var hostileLengths = []uint64{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0x80000001, 0xFFFFFFF0, 0xFFFFFFFF}

// TestHostileDeclaredLength feeds block headers that claim a huge decoded
// length with a tiny body: every call must return an error, never panic
// or allocate that much.
func TestHostileDeclaredLength(t *testing.T) {
	for _, v := range hostileLengths {
		src := binary.AppendUvarint(nil, v)
		src = append(src, 0x00, 'x') // one literal byte
		if n, err := DecodedLen(src); err == nil && uint64(n) != v {
			t.Errorf("DecodedLen(%#x) = %d", v, n)
		}
		if out, err := Decode(nil, src); err == nil {
			t.Errorf("Decode(%#x): no error, %d bytes", v, len(out))
		}
		if out, err := DecodeLimit(nil, src, 1<<20); err == nil {
			t.Errorf("DecodeLimit(%#x): no error, %d bytes", v, len(out))
		}
		if out, err := DecodeLimit(nil, src, int(^uint(0)>>1)); err == nil {
			t.Errorf("DecodeLimit(%#x, MaxInt): no error, %d bytes", v, len(out))
		}
	}
}

// TestHostileCopyOffset puts offsets of 2^31 and over in a 4-byte copy.
func TestHostileCopyOffset(t *testing.T) {
	for _, off := range []uint32{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFF} {
		src := []byte{9, 0x00, 'a'}      // 9 bytes, literal "a"
		src = append(src, 4<<2|tagCopy4) // 4-byte-offset copy of 5 bytes
		src = binary.LittleEndian.AppendUint32(src, off)
		if out, err := Decode(nil, src); err == nil {
			t.Errorf("offset %#x: no error, %q", off, out)
		}
	}
}

// TestHostileFrameLength gives the framed reader chunk lengths and
// stream bytes that cannot be satisfied; it must end with an error.
func TestHostileFrameLength(t *testing.T) {
	stream := []byte("\xff\x06\x00\x00sNaPpY")
	for _, v := range hostileLengths {
		body := binary.AppendUvarint(nil, v)
		body = append(body, 0, 'x')
		chunk := append([]byte{0x00, byte(len(body) + 4), 0, 0, 0, 0, 0, 0}, body...)
		in := append(append([]byte(nil), stream...), chunk...)
		if _, err := io.ReadAll(NewReader(bytes.NewReader(in))); err == nil {
			t.Errorf("declared length %#x: no error", v)
		}
	}
}
