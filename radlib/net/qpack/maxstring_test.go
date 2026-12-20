package qpack

import (
	"errors"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/hpack"
)

// TestMaxStringDefault: maxString zero means hpack.DefaultMaxString
// (16 MiB), a negative value means no limit (DECISIONS.md, 2026-12-09
// ~10:40 AM CT). Before v1.0.0 zero meant no limit.
func TestMaxStringDefault(t *testing.T) {
	// 20 MiB of 'v' Huffman-codes to 17.5 MiB, over the 16 MiB default.
	big := AppendFieldSection(nil, []HeaderField{{Name: "x", Value: strings.Repeat("v", 20<<20)}})
	small := AppendFieldSection(nil, []HeaderField{{Name: "x", Value: strings.Repeat("v", 1<<20)}})
	for _, tc := range []struct {
		p   []byte
		max int
		ok  bool
	}{
		{small, 0, true}, {big, 0, false}, {big, -1, true}, {big, math.MinInt, true},
		{big, 18 << 20, true}, {small, 100, false},
	} {
		fs, err := DecodeFieldSection(tc.p, tc.max)
		if tc.ok && (err != nil || len(fs) != 1) {
			t.Errorf("maxString %d, %d-byte section: %d fields, %v", tc.max, len(tc.p), len(fs), err)
		}
		if !tc.ok && !errors.Is(err, hpack.ErrStringTooLarge) {
			t.Errorf("maxString %d, %d-byte section: %v, want hpack.ErrStringTooLarge", tc.max, len(tc.p), err)
		}
	}
}
