package snappy

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// hostileLengths are declared lengths around 2^31 and 2^32 (issue #170).
// With a 32-bit int, int(uint32) turns the upper ones negative, which
// passes "greater than" bounds checks and panics in make or a slice
// expression. Run with GOARCH=386 to cover that; on 64-bit the same
// values must give the same errors.
var hostileLengths = []uint64{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0x80000001, 0xFFFFFFF0, 0xFFFFFFFF}

// tooLargeOrCorrupt reports whether err is one of the two errors a
// hostile header may give: ErrTooLarge when the length does not fit an
// int or the limit, ErrCorrupt when the body is too short for it.
func tooLargeOrCorrupt(err error) bool {
	return errors.Is(err, ErrTooLarge) || errors.Is(err, ErrCorrupt)
}

// TestHostileDeclaredLength feeds block headers that claim a huge decoded
// length with a tiny body: every call must return an error, never panic
// or allocate that much.
func TestHostileDeclaredLength(t *testing.T) {
	for _, v := range hostileLengths {
		src := binary.AppendUvarint(nil, v)
		src = append(src, 0x00, 'x') // one literal byte
		if n, err := DecodedLen(src); err == nil && uint64(n) != v {
			t.Errorf("DecodedLen(%#x) = %d", v, n)
		} else if err != nil && !errors.Is(err, ErrTooLarge) {
			t.Errorf("DecodedLen(%#x): %v, want ErrTooLarge", v, err)
		}
		if out, err := Decode(nil, src); !tooLargeOrCorrupt(err) {
			t.Errorf("Decode(%#x): %v, %d bytes; want ErrTooLarge or ErrCorrupt", v, err, len(out))
		}
		if out, err := DecodeLimit(nil, src, 1<<20); !errors.Is(err, ErrTooLarge) {
			t.Errorf("DecodeLimit(%#x): %v, %d bytes; want ErrTooLarge", v, err, len(out))
		}
		if out, err := DecodeLimit(nil, src, int(^uint(0)>>1)); !tooLargeOrCorrupt(err) {
			t.Errorf("DecodeLimit(%#x, MaxInt): %v, %d bytes; want ErrTooLarge or ErrCorrupt", v, err, len(out))
		}
	}
}

// TestHostileCopyOffset puts offsets of 2^31 and over in a 4-byte copy.
func TestHostileCopyOffset(t *testing.T) {
	for _, off := range []uint32{0x7FFFFFF0, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFF} {
		src := []byte{9, 0x00, 'a'}      // 9 bytes, literal "a"
		src = append(src, 4<<2|tagCopy4) // 4-byte-offset copy of 5 bytes
		src = binary.LittleEndian.AppendUint32(src, off)
		if out, err := Decode(nil, src); !errors.Is(err, ErrCorrupt) {
			t.Errorf("offset %#x: %v, %q; want ErrCorrupt", off, err, out)
		}
	}
}

// TestHostileLiteralLength gives a literal with a 4-byte length field
// (tag 63<<2) of 2^31 and over. That is the one decodeBody path where
// int(uint32) goes negative on 32-bit platforms: length+1 must not pass
// the bounds check and reach a slice expression.
func TestHostileLiteralLength(t *testing.T) {
	for _, x := range []uint32{0x7FFFFFFE, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFE, 0xFFFFFFFF} {
		src := []byte{8, 63<<2 | tagLiteral}
		src = binary.LittleEndian.AppendUint32(src, x)
		src = append(src, 'a', 'b', 'c')
		if out, err := Decode(nil, src); !errors.Is(err, ErrCorrupt) {
			t.Errorf("literal length %#x: %v, %q; want ErrCorrupt", x, err, out)
		}
	}
}

// TestHostileFrameLength gives the framed reader chunk lengths and
// stream bytes that cannot be satisfied; it must end with an error.
// DecodeLimit runs before the checksum, so the zero CRC is not what
// fails here.
func TestHostileFrameLength(t *testing.T) {
	stream := []byte("\xff\x06\x00\x00sNaPpY")
	for _, v := range hostileLengths {
		body := binary.AppendUvarint(nil, v)
		body = append(body, 0, 'x')
		chunk := append([]byte{0x00, byte(len(body) + 4), 0, 0, 0, 0, 0, 0}, body...)
		in := append(append([]byte(nil), stream...), chunk...)
		if _, err := io.ReadAll(NewReader(bytes.NewReader(in))); !errors.Is(err, ErrTooLarge) {
			t.Errorf("declared length %#x: %v, want ErrTooLarge", v, err)
		}
	}
}
