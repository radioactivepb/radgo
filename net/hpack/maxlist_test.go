package hpack

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// TestMaxListSizeDefault: zero MaxListSize means DefaultMaxListSize
// (1 MiB, counted as in RFC 7541 4.1), a negative value means no limit
// (DECISIONS.md, 2026-12-09 ~10:40 AM CT), and a positive value is the
// limit in bytes. Before v1.0.0 zero meant no limit.
func TestMaxListSizeDefault(t *testing.T) {
	const def = 1 << 20
	// literalBlock(n) decodes to one field of size 1 + n + 32.
	fits, over := def-33, def-32
	for _, tc := range []struct {
		max, n int
		ok     bool
	}{
		{0, fits, true}, {0, over, false},
		{-1, over, true}, {math.MinInt, 4 << 20, true},
		{100, 67, true}, {100, 68, false},
		{def + 1, over, true},
	} {
		d := NewDecoder(4096)
		d.MaxListSize = tc.max
		fs, err := d.Decode(literalBlock(tc.n))
		if tc.ok && (err != nil || len(fs) != 1) {
			t.Errorf("MaxListSize %d, %d-byte value: %d fields, %v", tc.max, tc.n, len(fs), err)
		}
		if !tc.ok && !errors.Is(err, ErrListTooLarge) {
			t.Errorf("MaxListSize %d, %d-byte value: %d fields, %v; want ErrListTooLarge", tc.max, tc.n, len(fs), err)
		}
	}
}

func TestDefaultMaxListSize(t *testing.T) {
	if DefaultMaxListSize != 1<<20 {
		t.Fatalf("DefaultMaxListSize = %d, want 1 MiB", DefaultMaxListSize)
	}
}

func TestReadStringTooLarge(t *testing.T) {
	b := literalBlock(11)[3:] // the value literal: length 11, raw
	if _, _, err := ReadString(b, 0x80, 7, 10); !errors.Is(err, ErrStringTooLarge) {
		t.Fatalf("got %v, want ErrStringTooLarge", err)
	}
	if s, _, err := ReadString(b, 0x80, 7, 11); err != nil || len(s) != 11 {
		t.Fatalf("got %q, %v", s, err)
	}
}

// TestErrTooLarge: ErrStringTooLarge and ErrListTooLarge both match
// ErrTooLarge, so one errors.Is check covers every hpack limit (lead
// decision, #97 comment 4237); Decode still returns ErrListTooLarge
// itself, so == keeps working, and the texts are unchanged.
func TestErrTooLarge(t *testing.T) {
	d := NewDecoder(4096)
	d.MaxListSize = 100
	_, err := d.Decode(literalBlock(68))
	if err != ErrListTooLarge || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("list: %v, want ErrListTooLarge matching ErrTooLarge", err)
	}
	b := literalBlock(11)[3:]
	_, _, err = ReadString(b, 0x80, 7, 10)
	if !errors.Is(err, ErrStringTooLarge) || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("string: %v, want ErrStringTooLarge matching ErrTooLarge", err)
	}
	d = NewDecoder(4096)
	d.MaxString = 10
	if _, err := d.Decode(literalBlock(11)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Decode string: %v, want ErrTooLarge", err)
	}
	if ErrListTooLarge.Error() != "hpack: header list too large" || ErrStringTooLarge.Error() != "hpack: string too large" {
		t.Fatal("error text changed")
	}
	if errors.Is(ErrTooLarge, ErrListTooLarge) || errors.Is(ErrStringTooLarge, ErrListTooLarge) || errors.Is(ErrListTooLarge, ErrStringTooLarge) {
		t.Fatal("sentinels match the wrong way")
	}
	if !strings.HasPrefix(ErrTooLarge.Error(), "hpack: ") {
		t.Fatalf("ErrTooLarge text %q", ErrTooLarge)
	}
}
