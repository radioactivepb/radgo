package woff

import (
	"encoding/binary"
	"errors"
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means DefaultMaxSize and a
// negative value means no limit, for Options.MaxSize and Decode's maxSize.
func TestNegativeMaxSizeUnlimited(t *testing.T) {
	// A WOFF header declaring a 512 MiB font: refused by the size check
	// under a limit; with no limit it gets as far as the table directory,
	// which does not add up to it.
	b := make([]byte, 64)
	copy(b, "wOFF")
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	binary.BigEndian.PutUint16(b[12:], 1)
	binary.BigEndian.PutUint32(b[16:], 1<<29)
	for _, max := range []int{0, 1 << 28} {
		if _, err := Decode(b, max); !errors.Is(err, ErrTooLarge) {
			t.Errorf("maxSize %d: %v, want ErrTooLarge", max, err)
		}
	}
	if _, err := Decode(b, -1); !errors.Is(err, ErrCorrupt) {
		t.Errorf("maxSize -1: %v, want ErrCorrupt", err)
	}
	if _, _, err := DecodeOptions(b, &Options{MaxSize: -1}); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Options.MaxSize -1: %v, want ErrCorrupt", err)
	}
}
