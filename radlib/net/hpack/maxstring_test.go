package hpack

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// literalBlock is a header block holding one literal field without
// indexing, with a new name and a raw (not Huffman) value of n bytes.
func literalBlock(n int) []byte {
	b := []byte{0x00}
	b = AppendInt(b, 0, 7, 1)
	b = append(b, 'x')
	b = AppendInt(b, 0, 7, uint64(n))
	return append(b, strings.Repeat("v", n)...)
}

// TestMaxString is issue #106: zero means DefaultMaxString (16 MiB), a
// negative value means no limit (DECISIONS.md, 2026-12-09 ~10:40 AM CT),
// and a positive value is the limit in bytes.
func TestMaxString(t *testing.T) {
	const def = 16 << 20
	for _, tc := range []struct{ max, n int }{
		{0, def}, {0, def + 1}, {-1, def + 1}, {math.MinInt, def + 1},
		{10, 10}, {10, 11}, {def + 1, def + 1},
	} {
		ok := tc.n <= tc.max || tc.max < 0 || (tc.max == 0 && tc.n <= def)
		d := NewDecoder(4096)
		d.MaxString = tc.max
		d.MaxListSize = -1 // the 16 MiB values are over DefaultMaxListSize
		fs, err := d.Decode(literalBlock(tc.n))
		if ok && (err != nil || len(fs) != 1 || len(fs[0].Value) != tc.n) {
			t.Errorf("MaxString %d, %d-byte value: %d fields, %v", tc.max, tc.n, len(fs), err)
		}
		if !ok && !errors.Is(err, ErrStringTooLarge) {
			t.Errorf("MaxString %d, %d-byte value: %v, want ErrStringTooLarge", tc.max, tc.n, err)
		}
	}
}

func TestDefaultMaxString(t *testing.T) {
	if DefaultMaxString != 16<<20 {
		t.Fatalf("DefaultMaxString = %d, want 16 MiB", DefaultMaxString)
	}
}
